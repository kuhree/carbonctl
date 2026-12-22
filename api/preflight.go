package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/gcode"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

func (api *API) preflight(ctx context.Context, name string, start *sdcp.StartPrint) error {
	if !upload.ValidName(name) || !gcode.IsGCode(name) || name != strings.TrimSpace(name) {
		return errors.New("invalid filename; choose a .gcode file from the printer file list")
	}
	listed, err := api.listedFile(ctx, start.Path)
	if err != nil {
		return err
	}
	if api.config.GCode == nil {
		return errors.New("no kept G-code library; restore the library before starting")
	}
	if listed.Bytes <= 0 {
		return errors.New("the printer lists the file as empty; wait for its upload to finish")
	}
	kept, err := api.keptOrRead(ctx, name, start.Path, listed)
	if err != nil {
		return err
	}
	defer kept.Close()
	types, err := checkCopy(kept, listed)
	var unload gcode.FinalUnload
	if !errors.As(err, &unload) {
		if err != nil {
			return err
		}
		return api.checkFilament(ctx, types, start.Slots)
	}
	if _, err := kept.Compressed.Seek(0, io.SeekStart); err != nil {
		return errors.New("cannot reopen kept G-code; upload a fresh copy")
	}
	content, err := readCopy(kept, listed.Bytes)
	if err != nil {
		return err
	}
	corrected := unload.WithoutUnload(content)
	types, err = gcode.Check(bytes.NewReader(corrected))
	if err != nil {
		return fmt.Errorf("cannot check copy without final unload: %w", err)
	}
	if err := api.checkFilament(ctx, types, start.Slots); err != nil {
		return err
	}
	name = strings.TrimSuffix(name, path.Ext(name)) + "-no-unload.gcode"
	if err := api.ensureCopy(ctx, name, corrected); err != nil {
		return fmt.Errorf("cannot use %s: %w", name, err)
	}
	start.Path = sdcp.LocalPath(name)
	return api.checkFilament(ctx, types, start.Slots)
}

// keptOrRead is the kept copy of the listed file, or else one read from the
// printer, as for a file from USB or the slicer's own upload.
func (api *API) keptOrRead(ctx context.Context, name, filePath string, listed sdcp.File) (gcode.Content, error) {
	kept, err := api.config.GCode.KeptCopy(filePath, time.Time{})
	if err == nil && kept.Copy.Bytes == listed.Bytes {
		return kept, nil
	}
	if err == nil {
		kept.Close()
	}
	kept, err = api.config.GCode.Fresh(ctx, name, gcode.Listed{Bytes: listed.Bytes, CreatedAt: time.Unix(listed.CreatedAt, 0).UTC()})
	if err != nil {
		return kept, fmt.Errorf("cannot read the file from the printer (%w); upload it through carbonctl", err)
	}
	return kept, nil
}

func (api *API) checkFilament(ctx context.Context, types []string, slots []sdcp.Slot) error {
	response, err := api.ask(ctx, sdcp.CommandMaterials, nil)
	if err != nil {
		return fmt.Errorf("filament check failed (%w); check the feeder connection", err)
	}
	materials, err := response.Materials()
	if err != nil {
		return fmt.Errorf("unreadable filament report (%w); check the active tray", err)
	}
	return printer.CheckMaterials(types, slots, materials)
}

func checkCopy(kept gcode.Content, listed sdcp.File) ([]string, error) {
	reader, err := gzip.NewReader(kept.Compressed)
	if err != nil {
		return nil, errors.New("unreadable kept G-code; upload a fresh copy")
	}
	defer reader.Close()
	digest := md5.New()
	limited := &io.LimitedReader{R: reader, N: upload.FileMaximumBytes + 1}
	types, err := gcode.Check(io.TeeReader(limited, digest))
	var unload gcode.FinalUnload
	if err != nil && !errors.As(err, &unload) {
		return nil, err
	}
	if limited.N == 0 || upload.FileMaximumBytes+1-limited.N != listed.Bytes {
		return nil, errors.New("kept content has the wrong length; upload a fresh copy")
	}
	sum := fmt.Sprintf("%x", digest.Sum(nil))
	if !strings.EqualFold(sum, kept.Copy.MD5) || listed.MD5 != "" && !strings.EqualFold(sum, listed.MD5) {
		return nil, errors.New("MD5 mismatch; upload the correct slice and wait for it to finish")
	}
	return types, err
}

var errNotListed = errors.New("file not found on printer; finish the upload and check the printer file list")

func (api *API) listedFile(ctx context.Context, path string) (sdcp.File, error) {
	response, err := api.ask(ctx, sdcp.CommandListFiles, sdcp.InDirectory{Path: sdcp.LocalDirectory})
	if err != nil {
		return sdcp.File{}, fmt.Errorf("printer file list unavailable (%w); check the connection", err)
	}
	files, err := response.Files()
	if err != nil {
		return sdcp.File{}, errors.New("unreadable printer file list; check it on the screen")
	}
	for _, file := range files {
		if strings.EqualFold(file.Path, path) && (file.Path != path || file.Kind != sdcp.KindFile) {
			return file, errors.New("name already taken; choose a different name")
		}
		if file.Path != path {
			continue
		}
		details, err := api.ask(ctx, sdcp.CommandFileDetails, sdcp.InDirectory{Path: path})
		if err != nil {
			return file, fmt.Errorf("cannot confirm file details (%w); check the upload and printer connection", err)
		}
		var data struct {
			FileInfo sdcp.File
			MD5      string
		}
		if err := json.Unmarshal(details.Data, &data); err != nil {
			return file, errors.New("unreadable file details; check the file on the printer")
		}
		if data.FileInfo.Path != "" && data.FileInfo.Path != path || data.FileInfo.Bytes > 0 && data.FileInfo.Bytes != file.Bytes {
			return file, errors.New("file details changed; wait for upload to finish")
		}
		for _, digest := range []string{data.MD5, data.FileInfo.MD5} {
			if digest == "" {
				continue
			}
			if file.MD5 != "" && !strings.EqualFold(digest, file.MD5) {
				return file, errors.New("MD5 changed; wait for upload to finish")
			}
			file.MD5 = digest
		}
		return file, nil
	}
	return sdcp.File{}, errNotListed
}

func readCopy(copy gcode.Content, size int64) ([]byte, error) {
	if size <= 0 || size > upload.FileMaximumBytes {
		return nil, errors.New("invalid file size; check the upload")
	}
	reader, err := gzip.NewReader(copy.Compressed)
	if err != nil {
		return nil, errors.New("unreadable G-code; check the upload")
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, size+1))
	if err != nil || int64(len(data)) != size {
		return nil, errors.New("incomplete G-code; check the upload")
	}
	return data, nil
}

func (api *API) ensureCopy(ctx context.Context, name string, corrected []byte) error {
	target := sdcp.LocalPath(name)
	listed, err := api.listedFile(ctx, target)
	switch {
	case errors.Is(err, errNotListed):
		if api.config.Uploader == nil {
			return errors.New("uploader unavailable; restore the upload service")
		}
		if err := printer.Permit(api.config.Source.State(), api.config.Now(), sdcp.CommandStartPrint); err != nil {
			return err
		}
		result, err := api.config.Uploader.Upload(ctx, name, bytes.NewReader(corrected))
		if err != nil {
			return fmt.Errorf("upload failed (%w); check printer storage", err)
		}
		if result.Bytes != int64(len(corrected)) || !strings.EqualFold(result.MD5, fmt.Sprintf("%x", md5.Sum(corrected))) {
			return errors.New("upload does not match; check printer storage")
		}
		listed, err = api.listedFile(ctx, target)
		if err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if listed.Bytes != int64(len(corrected)) {
			return errDifferentCopy
		}
		// Firmware without a file digest requires a fresh, paced comparison.
		if listed.MD5 == "" {
			existing, err := api.config.GCode.Fresh(ctx, name, gcode.Listed{Bytes: listed.Bytes, CreatedAt: time.Unix(listed.CreatedAt, 0)})
			if err != nil {
				return fmt.Errorf("cannot verify existing file (%w); check the printer file list", err)
			}
			defer existing.Close()
			data, err := readCopy(existing, listed.Bytes)
			if err != nil {
				return err
			}
			if !bytes.Equal(data, corrected) {
				return errDifferentCopy
			}
			return nil
		}
	}
	if listed.Bytes != int64(len(corrected)) || listed.MD5 != "" && !strings.EqualFold(listed.MD5, fmt.Sprintf("%x", md5.Sum(corrected))) {
		return errDifferentCopy
	}
	if err := api.config.GCode.Keep(ctx, name, bytes.NewReader(corrected)); err != nil {
		return errors.New("cannot keep the checked copy; check server storage")
	}
	return nil
}

var errDifferentCopy = errors.New("the name holds different content; choose a different original name and upload again")
