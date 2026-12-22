package api

import (
	"bytes"
	"context"
	"net/http"
	"path"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

// File is one file or folder on the printer.
type File struct {
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	IsFolder    bool      `json:"is_folder"`
	Bytes       int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	TotalLayers int       `json:"total_layers"`
}

func filesOf(files []sdcp.File) []File {
	views := make([]File, 0, len(files))
	for _, file := range files {
		views = append(views, File{
			Name: path.Base(file.Path), Path: file.Path, IsFolder: file.Kind == sdcp.KindFolder,
			Bytes: file.Bytes, CreatedAt: time.Unix(file.CreatedAt, 0).UTC(), TotalLayers: file.TotalLayers,
		})
	}
	return views
}

type listFilesInput struct {
	Directory string `query:"directory" default:"/local" doc:"The directory on the printer; /local is its own storage."`
}

type listFilesOutput struct {
	Body struct {
		Files []File `json:"files"`
	}
}

type fileDetailsInput struct {
	Path string `query:"path" required:"true" doc:"The file's path, as list_files gives it."`
}

type detailsOutput struct {
	Body struct {
		Details any `json:"details" doc:"As the printer sent it."`
	}
}

type uploadInput struct {
	Name    string `path:"name" doc:"The name the file gets on the printer, such as part.gcode."`
	RawBody []byte `contentType:"application/octet-stream"`
}

type uploadOutput struct {
	Body upload.Result
}

type deleteFilesInput struct {
	Body struct {
		Paths []string `json:"paths" minItems:"1" doc:"The files' paths, as list_files gives them."`
	}
}

type renameFileInput struct {
	Body struct {
		From string `json:"from" minLength:"1" doc:"The file's path now."`
		To   string `json:"to" minLength:"1" doc:"The path it gets."`
	}
}

func (api *API) registerFiles() {
	tags := []string{"files"}
	huma.Register(api.huma, huma.Operation{
		OperationID: "list_files", Method: http.MethodGet, Path: "/files", Tags: tags,
		Summary: "List the files on the printer",
	}, func(ctx context.Context, input *listFilesInput) (*listFilesOutput, error) {
		response, err := api.ask(ctx, sdcp.CommandListFiles, sdcp.InDirectory{Path: input.Directory})
		if err != nil {
			return nil, err
		}
		files, err := response.Files()
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		output := &listFilesOutput{}
		output.Body.Files = filesOf(files)
		return output, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_file", Method: http.MethodGet, Path: "/files/details", Tags: tags,
		Summary:     "Read what the printer knows of one file",
		Description: "The slicer's figures the printer read from the file: layers, time, filament, the colours it needs.",
	}, func(ctx context.Context, input *fileDetailsInput) (*detailsOutput, error) {
		response, err := api.ask(ctx, sdcp.CommandFileDetails, sdcp.InDirectory{Path: input.Path})
		output := &detailsOutput{}
		output.Body.Details = resultOf(response).Data
		return output, err
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "upload_file", Method: http.MethodPut, Path: "/files/{name}", Tags: tags,
		Summary:      "Send a file to the printer",
		Description:  "The request's body is the file. When this answers, start will verify the file against the kept copy.",
		MaxBodyBytes: upload.FileMaximumBytes, BodyReadTimeout: -1,
	}, func(ctx context.Context, input *uploadInput) (*uploadOutput, error) {
		if !api.files.TryLock() {
			return nil, huma.Error409Conflict("file operation underway")
		}
		defer api.files.Unlock()
		if !upload.ValidName(input.Name) {
			return nil, huma.Error422UnprocessableEntity("the name is a file name, not a path")
		}
		if api.config.Uploader == nil {
			return nil, huma.Error501NotImplemented("this server has no uploader")
		}
		result, err := api.config.Uploader.Upload(ctx, input.Name, bytes.NewReader(input.RawBody))
		if err == nil {
			api.keep(ctx, input.Name, input.RawBody)
		}
		return &uploadOutput{Body: result}, problem(err, "the printer did not take the file in time")
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "delete_files", Method: http.MethodPost, Path: "/files/delete", Tags: tags,
		Summary: "Delete files from the printer",
	}, func(ctx context.Context, input *deleteFilesInput) (*commandOutput, error) {
		if !api.files.TryLock() {
			return nil, huma.Error409Conflict("file operation underway")
		}
		defer api.files.Unlock()
		result, err := api.sendAccepted(ctx, sdcp.CommandDeleteFiles, sdcp.DeleteFiles{Paths: input.Body.Paths})
		return &commandOutput{Body: result}, err
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "rename_file", Method: http.MethodPost, Path: "/files/rename", Tags: tags,
		Summary: "Rename a file on the printer",
	}, func(ctx context.Context, input *renameFileInput) (*commandOutput, error) {
		if !api.files.TryLock() {
			return nil, huma.Error409Conflict("file operation underway")
		}
		defer api.files.Unlock()
		result, err := api.sendAccepted(ctx, sdcp.CommandRenameFile, sdcp.RenameFile{From: input.Body.From, To: input.Body.To})
		return &commandOutput{Body: result}, err
	})
}
