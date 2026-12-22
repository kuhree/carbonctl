package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"image/png"
	"io"
	"net/http"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/gcode"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
	"github.com/danielgtaylor/huma/v2"
)

const (
	thumbnailsMaximum      = 128
	projectionMaximumBytes = 64 << 20
	mediaTypePNG           = "image/png"
)

type thumbnailInput struct {
	Path      string    `query:"path" required:"true"`
	At        time.Time `query:"at" doc:"A job's started_at. Only a saved copy is used."`
	CreatedAt time.Time `query:"created_at" doc:"Together with size_bytes, the version in list_files."`
	Bytes     int64     `query:"size_bytes" minimum:"0"`
}

func (api *API) registerThumbnail() {
	cache := map[string][]byte{}
	var order []string
	drawing := make(chan struct{}, 1)
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_thumbnail", Method: http.MethodGet, Path: "/files/thumbnail", Tags: []string{"files"},
		Summary: "See a part from its G-code", Description: "The slicer's PNG or a projection of the planned layers. Missing files are read one at a time only while idle.", Responses: binary("The part.", mediaTypePNG),
	}, func(ctx context.Context, input *thumbnailInput) (*snapshotOutput, error) {
		if api.config.GCode == nil {
			return nil, huma.Error501NotImplemented("this server keeps no G-code")
		}
		listed := gcode.Listed{Bytes: input.Bytes, CreatedAt: input.CreatedAt}
		content, err := api.config.GCode.Preview(ctx, input.Path, listed, input.At)
		if err != nil {
			return nil, gcodeProblem(err)
		}
		defer content.Close()
		select {
		case drawing <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-drawing }()
		key := content.Copy.MD5
		picture, ok := cache[key]
		if !ok {
			picture, err = thumbnail(content)
			if err != nil {
				return nil, huma.Error500InternalServerError("could not read the saved copy", err)
			}
			if len(order) == thumbnailsMaximum {
				delete(cache, order[0])
				order = order[1:]
			}
			order = append(order, key)
			cache[key] = picture
		}
		if len(picture) == 0 {
			return nil, huma.Error404NotFound("No preview available")
		}
		return &snapshotOutput{ContentType: mediaTypePNG, Body: picture}, nil
	})
}

func thumbnail(content gcode.Content) ([]byte, error) {
	source, err := gzip.NewReader(content.Compressed)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	header, err := io.ReadAll(io.LimitReader(source, toolpath.HeaderMaximumBytes))
	if err != nil {
		return nil, err
	}
	picture := toolpath.Embedded(header)
	if picture == nil && content.Copy.Bytes <= projectionMaximumBytes {
		data := bytes.NewBuffer(header)
		data.Grow(max(0, int(content.Copy.Bytes)-len(header)))
		if _, err := io.Copy(data, io.LimitReader(source, projectionMaximumBytes-int64(len(header)))); err != nil {
			return nil, err
		}
		picture = toolpath.Project(toolpath.Slice(data.Bytes()))
	}
	if picture == nil {
		return nil, nil
	}
	var output bytes.Buffer
	err = png.Encode(&output, picture)
	return output.Bytes(), err
}
