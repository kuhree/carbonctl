package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/camera"
)

const (
	mediaTypeJPEG  = "image/jpeg"
	mediaTypeMJPEG = "multipart/x-mixed-replace"
)

type snapshotOutput struct {
	ContentType string `header:"Content-Type"`
	Body        []byte
}

func binary(description, mediaType string) map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: description,
		Content:     map[string]*huma.MediaType{mediaType: {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
	}}
}

func (api *API) registerCamera() {
	tags := []string{"camera"}
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_snapshot", Method: http.MethodGet, Path: "/camera/snapshot", Tags: tags,
		Summary:     "Take one picture with the printer's camera",
		Description: "A JPEG of the chamber as it is now.",
		Responses:   binary("The picture.", mediaTypeJPEG),
	}, func(ctx context.Context, _ *struct{}) (*snapshotOutput, error) {
		if api.config.Camera == nil {
			return nil, huma.Error501NotImplemented("this server has no camera")
		}
		frame, err := api.config.Camera.Snapshot(ctx)
		if errors.Is(err, camera.ErrNoFrame) {
			return nil, huma.Error502BadGateway(err.Error())
		}
		if err != nil {
			return nil, problem(err, "the camera sent no picture in time")
		}
		return &snapshotOutput{ContentType: mediaTypeJPEG, Body: frame}, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "stream_camera", Method: http.MethodGet, Path: "/camera/stream", Tags: tags,
		Summary:     "Watch the printer's camera (MJPEG)",
		Description: "The camera's video as the printer sends it, for an image element or a video player. The printer allows a few viewers at once.",
		Responses:   binary("The video, until the client leaves.", mediaTypeMJPEG),
	}, func(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
		if api.config.Camera == nil {
			return nil, huma.Error501NotImplemented("this server has no camera")
		}
		stream, contentType, err := api.config.Camera.Open(ctx)
		if err != nil {
			return nil, problem(err, "the camera did not open in time")
		}
		return &huma.StreamResponse{Body: func(response huma.Context) {
			defer stream.Close()
			response.SetHeader("Content-Type", contentType)
			response.SetHeader("Cache-Control", "no-store")
			writer := response.BodyWriter()
			flusher, _ := writer.(http.Flusher)
			buffer := make([]byte, 32<<10)
			for {
				count, err := stream.Read(buffer)
				if count > 0 {
					if _, writeErr := writer.Write(buffer[:count]); writeErr != nil {
						return
					}
					if flusher != nil {
						flusher.Flush()
					}
				}
				if err != nil || ctx.Err() != nil {
					return
				}
			}
		}}, nil
	})
}
