package simulation

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"path"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// Frame is the JPEG the simulated camera shows: a small grey picture with a
// lighter bed across its lower half, so a browser can draw it and a
// screenshot shows something where the camera goes.
var Frame = drawFrame()

const (
	frameWidth  = 160
	frameHeight = 120
)

func drawFrame() []byte {
	picture := image.NewGray(image.Rect(0, 0, frameWidth, frameHeight))
	for y := range frameHeight {
		shade := color.Gray{Y: 0x30}
		if y >= frameHeight/2 {
			shade = color.Gray{Y: 0x90}
		}
		for x := range frameWidth {
			picture.SetGray(x, y, shade)
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, picture, nil); err != nil {
		panic(err) // a fixed picture into memory cannot fail to encode
	}
	return encoded.Bytes()
}

// FaultCorruptUpload makes the printer refuse an upload's last piece, as it
// does when the file's MD5 does not match.
const FaultCorruptUpload Fault = 200

// surface answers the commands beyond the print job: files, history, the
// machine's settings, the feeder and the camera. It returns the response's
// fields, the acknowledgement, and whether the status is pushed after.
func (printer *Printer) surface(command sdcp.Command, raw json.RawMessage) (fields map[string]any, acknowledgement sdcp.Acknowledgement, pushes bool) {
	decode := func(target any) { _ = json.Unmarshal(raw, target) }
	switch command {
	case sdcp.CommandDeleteFiles:
		var parameters sdcp.DeleteFiles
		decode(&parameters)
		missing := []string{}
		for _, filePath := range parameters.Paths {
			if _, found := printer.files[path.Base(filePath)]; !found {
				missing = append(missing, filePath)
			}
			delete(printer.files, path.Base(filePath))
		}
		return map[string]any{"ErrData": missing}, sdcp.Accepted, false
	case sdcp.CommandRenameFile:
		var parameters sdcp.RenameFile
		decode(&parameters)
		stored, found := printer.files[path.Base(parameters.From)]
		if !found {
			return nil, 1, false
		}
		delete(printer.files, path.Base(parameters.From))
		printer.files[path.Base(parameters.To)] = stored
	case sdcp.CommandFileDetails:
		var parameters sdcp.InDirectory
		decode(&parameters)
		stored, found := printer.files[path.Base(parameters.Path)]
		if !found {
			return nil, 1, false
		}
		info := map[string]any{"name": parameters.Path, "TotalLayers": stored.layers, "ColorMapping": []any{}}
		if !printer.faults[FaultMissingDigest] {
			info["MD5"] = fmt.Sprintf("%x", md5.Sum(stored.content))
		}
		return map[string]any{"FileInfo": info}, sdcp.Accepted, false
	case sdcp.CommandListHistory:
		ids := []string{}
		for index := len(printer.history) - 1; index >= 0; index-- {
			ids = append(ids, printer.history[index].ID)
		}
		return map[string]any{"HistoryData": ids}, sdcp.Accepted, false
	case sdcp.CommandTaskDetails, sdcp.CommandDeleteHistory:
		var parameters sdcp.TaskIDs
		decode(&parameters)
		return printer.tasks(command, parameters.IDs), sdcp.Accepted, false
	case sdcp.CommandVideoStream:
		var parameters sdcp.VideoStream
		decode(&parameters)
		printer.videoEnabled = bool(parameters.Enable)
		return map[string]any{"VideoUrl": printer.VideoAddress}, sdcp.Accepted, false
	case sdcp.CommandMaterials:
		if printer.faults[FaultEmptyFeeder] {
			return map[string]any{"active_tray_id": sdcp.NoActiveTray}, sdcp.Accepted, false
		}
		return map[string]any{"active_canvas_id": 0, "active_tray_id": 0, "auto_refill": 1, "canvas_list": []any{map[string]any{"canvas_id": 0, "connected": 1, "tray_list": []any{
			map[string]any{"tray_id": 0, "status": 2, "brand": "Generic", "filament_name": "PLA Basic", "filament_type": "PLA", "filament_color": "#FFFFFF", "min_nozzle_temp": 190, "max_nozzle_temp": 230},
			map[string]any{"tray_id": 1, "status": 0, "brand": "— — — —", "filament_name": "— — —", "filament_type": "?", "filament_color": "#FF2F30", "min_nozzle_temp": 0, "max_nozzle_temp": 0},
		}}}}, sdcp.Accepted, false
	case sdcp.CommandSetStatus:
		var parameters sdcp.SetStatus
		decode(&parameters)
		printer.set(parameters)
		return nil, sdcp.Accepted, true
	case sdcp.CommandMoveAxis, sdcp.CommandHomeAxis:
		if printer.jobUnderway() {
			return nil, 1, false
		}
		return nil, sdcp.Accepted, true
	}
	return nil, sdcp.Accepted, false
}

func (printer *Printer) tasks(command sdcp.Command, ids []string) map[string]any {
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	matching, rest := []sdcp.Task{}, []sdcp.Task{}
	for _, task := range printer.history {
		if wanted[task.ID] {
			matching = append(matching, task)
		} else {
			rest = append(rest, task)
		}
	}
	if command == sdcp.CommandDeleteHistory {
		printer.history = rest
		return nil
	}
	return map[string]any{"HistoryDetailList": matching}
}

func (printer *Printer) set(parameters sdcp.SetStatus) {
	if parameters.NozzleTarget != nil {
		printer.status.NozzleTarget = *parameters.NozzleTarget
	}
	if parameters.BedTarget != nil {
		printer.status.BedTarget = *parameters.BedTarget
	}
	if parameters.Fans != nil {
		printer.status.Fans = *parameters.Fans
	}
	if parameters.Light != nil {
		printer.status.Light = *parameters.Light
	}
	if parameters.SpeedPercent != nil {
		printer.status.Print.SpeedPercent = *parameters.SpeedPercent
	}
}

// record adds the job that just ended to the printer's own history.
func (printer *Printer) record(status sdcp.PrintStatus) {
	taskStatus := sdcp.TaskCompleted
	if status == sdcp.PrintStopped {
		taskStatus = sdcp.TaskStopped
	}
	print := printer.status.Print
	task := sdcp.Task{ID: print.TaskID, FilePath: sdcp.LocalPath(print.Filename), Status: taskStatus, PrintedLayers: print.CurrentLayer}
	task.BeganAt = int64(1797100000 + len(printer.history))
	task.Slice.TotalLayers = print.TotalLayers
	printer.history = append(printer.history, task)
}

// VideoFrame is what the camera's address serves: nothing until the video
// stream has been enabled, as the real printer does (seen 2026-12-12).
func (printer *Printer) VideoFrame() []byte {
	if !printer.videoEnabled {
		return nil
	}
	return Frame
}

// Piece is one part of a file being uploaded.
type Piece struct {
	Name       string
	MD5        string
	Offset     int64
	TotalBytes int64
	Content    []byte
}

// Upload takes one piece of a file. The file appears among the printer's
// files once every byte has arrived and its MD5 matches.
func (printer *Printer) Upload(piece Piece) error {
	if strings.ContainsAny(piece.Name, "/\\") || piece.Name == "" {
		return fmt.Errorf("the name %q is not a file name", piece.Name)
	}
	if printer.uploads == nil {
		printer.uploads = map[string]*bytes.Buffer{}
	}
	received, underway := printer.uploads[piece.Name]
	if !underway || piece.Offset == 0 {
		received = &bytes.Buffer{}
		printer.uploads[piece.Name] = received
	}
	if int64(received.Len()) != piece.Offset {
		return fmt.Errorf("the piece is at %d and %d bytes have arrived", piece.Offset, received.Len())
	}
	received.Write(piece.Content)
	if int64(received.Len()) < piece.TotalBytes {
		return nil
	}
	delete(printer.uploads, piece.Name)
	sum := md5.Sum(received.Bytes())
	if hex.EncodeToString(sum[:]) != piece.MD5 || printer.faults[FaultCorruptUpload] {
		return fmt.Errorf("the file's MD5 does not match")
	}
	printer.AddFile(piece.Name, received.Bytes(), printer.now())
	return nil
}
