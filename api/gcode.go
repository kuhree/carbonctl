package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/gcode"
)

const mediaTypeGCode = "text/x-gcode"

// GCode is the kept G-code of what is printed.
type GCode interface {
	Fresh(context.Context, string, gcode.Listed) (gcode.Content, error)
	Preview(context.Context, string, gcode.Listed, time.Time) (gcode.Content, error)
	KeptCopy(filePath string, at time.Time) (gcode.Content, error)
	Get(ctx context.Context, filePath string, at time.Time) (gcode.Content, error)
	Keep(ctx context.Context, name string, content io.Reader) error
}

type gcodeInput struct {
	Path           string    `query:"path" required:"true" doc:"The file's path, as list_files gives it, such as /local/part.gcode; a bare file name means /local/<name>."`
	CreatedAt      time.Time `query:"created_at" doc:"Together with size_bytes, require the version in list_files."`
	Bytes          int64     `query:"size_bytes" minimum:"0"`
	At             time.Time `query:"at" doc:"The file as it stood then, such as a job's started_at. Left out: now."`
	IfNoneMatch    string    `header:"If-None-Match"`
	AcceptEncoding string    `header:"Accept-Encoding"`
}

// keep keeps what was uploaded. The printer has the file whatever happens
// here, so the upload does not fail for it; the library logs and counts.
func (api *API) keep(ctx context.Context, name string, content []byte) {
	if api.config.GCode != nil && gcode.IsGCode(name) {
		_ = api.config.GCode.Keep(context.WithoutCancel(ctx), name, bytes.NewReader(content))
	}
}

func (api *API) registerGCode() {
	api.registerThumbnail()
	responses := binary("The G-code.", mediaTypeGCode)
	responses["304"] = &huma.Response{Description: "The file is the one the If-None-Match header names."}
	api.registerFile(huma.Operation{
		OperationID: "get_kept_gcode", Method: http.MethodGet, Path: "/files/gcode/kept", Tags: []string{"files"},
		Summary: "Read saved G-code without contacting the printer", Responses: responses,
	}, func(_ context.Context, path string, at time.Time) (gcode.Content, error) {
		return api.config.GCode.KeptCopy(path, at)
	})
	api.registerFile(huma.Operation{
		OperationID: "get_gcode", Method: http.MethodGet, Path: "/files/gcode", Tags: []string{"files"},
		Summary:     "Read a file's G-code",
		Description: "The text of a file, from the server's kept copy or read from the printer and then kept. New reads require an idle printer. The read is slow on purpose, so a large file that is not yet kept can take minutes. When the printer is unreachable, a kept copy serves.",
		Responses:   responses,
	}, func(ctx context.Context, path string, at time.Time) (gcode.Content, error) {
		return api.config.GCode.Get(ctx, path, at)
	})
}

func (api *API) registerFile(operation huma.Operation, get func(context.Context, string, time.Time) (gcode.Content, error)) {
	huma.Register(api.huma, operation, func(ctx context.Context, input *gcodeInput) (*huma.StreamResponse, error) {
		if api.config.GCode == nil {
			return nil, huma.Error501NotImplemented("this server keeps no G-code")
		}
		var content gcode.Content
		var err error
		if operation.OperationID == "get_gcode" && !input.CreatedAt.IsZero() {
			content, err = api.config.GCode.Preview(ctx, input.Path, gcode.Listed{Bytes: input.Bytes, CreatedAt: input.CreatedAt}, input.At)
		} else {
			content, err = get(ctx, input.Path, input.At)
		}
		if err != nil {
			return nil, gcodeProblem(err)
		}
		return &huma.StreamResponse{Body: func(response huma.Context) {
			defer content.Close()
			writeGCode(response, content, input.IfNoneMatch, takesGzip(input.AcceptEncoding))
		}}, nil
	})
}

func gcodeProblem(err error) error {
	switch {
	case errors.Is(err, gcode.ErrBusy):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, gcode.ErrPath):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, gcode.ErrNotKept):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, gcode.ErrUnreachable):
		return huma.Error503ServiceUnavailable(err.Error())
	default:
		return problem(err, "the printer did not give the file in time")
	}
}

// writeGCode streams the copy, as stored or unzipped. A failure part way
// ends the answer short of its Content-Length, which the client sees.
func writeGCode(response huma.Context, content gcode.Content, ifNoneMatch string, isGzip bool) {
	tag := `"` + content.Copy.MD5 + `"`
	// The tag is weak: the zipped and the unzipped answer share it.
	response.SetHeader("ETag", "W/"+tag)
	response.SetHeader("Cache-Control", "private, no-cache")
	response.SetHeader("Vary", "Accept-Encoding")
	if matchesTag(ifNoneMatch, tag) {
		response.SetStatus(http.StatusNotModified)
		return
	}
	response.SetHeader("Content-Type", mediaTypeGCode+"; charset=utf-8")
	var body io.Reader = content.Compressed
	length := content.Copy.StoredBytes
	if isGzip {
		response.SetHeader("Content-Encoding", "gzip")
	} else {
		unzipped, err := gzip.NewReader(content.Compressed)
		if err != nil {
			response.SetStatus(http.StatusInternalServerError)
			return
		}
		body, length = unzipped, content.Copy.Bytes
	}
	response.SetHeader("Content-Length", strconv.FormatInt(length, 10))
	_, _ = io.Copy(response.BodyWriter(), body)
}

// matchesTag says whether an If-None-Match header names the tag.
func matchesTag(header, tag string) bool {
	for candidate := range strings.SplitSeq(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == tag || candidate == "*" {
			return true
		}
	}
	return false
}

// takesGzip says whether an Accept-Encoding header takes gzip.
func takesGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		coding, parameters, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		weight, isWeighted := strings.CutPrefix(strings.TrimSpace(parameters), "q=")
		value, err := strconv.ParseFloat(weight, 64)
		return !isWeighted || (err == nil && value > 0)
	}
	return false
}
