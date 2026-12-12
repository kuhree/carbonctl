package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// ResponseMaximumBytes is the largest answer Call reads into memory.
const ResponseMaximumBytes = 64 << 20

// Client calls operations on one carbonctl server.
type Client struct {
	// BaseURL is the server, such as http://127.0.0.1:9086.
	BaseURL string
	HTTP    *http.Client
}

// Result is the server's answer to one call.
type Result struct {
	StatusCode int
	MediaType  string
	Body       []byte
}

func (result Result) IsError() bool { return result.StatusCode >= 400 }

func (result Result) IsJSON() bool {
	return result.MediaType == mediaTypeJSON || strings.HasSuffix(result.MediaType, "+json")
}

// Problem is the reason a failed call gives: the detail of its problem
// document, or the body as it is.
func (result Result) Problem() string {
	var problem struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Errors []struct {
			Message  string `json:"message"`
			Location string `json:"location"`
		} `json:"errors"`
	}
	if !result.IsJSON() || json.Unmarshal(result.Body, &problem) != nil || problem.Title == "" && problem.Detail == "" {
		return strings.TrimSpace(string(result.Body))
	}
	reason := problem.Detail
	if reason == "" {
		reason = problem.Title
	}
	for _, issue := range problem.Errors {
		reason += fmt.Sprintf("; %s: %s", issue.Location, issue.Message)
	}
	return reason
}

// NewRequest builds the HTTP request for an operation. Each argument goes
// where the document puts it: the path, the query, or the JSON body. An
// argument the operation does not have is an error, and so is a missing
// required one. For an operation that takes a file, the file is the body.
func (operation Operation) NewRequest(ctx context.Context, baseURL string, arguments map[string]any, file io.Reader) (*http.Request, error) {
	remaining := make(map[string]any, len(arguments))
	for name, value := range arguments {
		remaining[name] = value
	}
	path := operation.Path
	query := url.Values{}
	for _, parameter := range operation.Parameters {
		value, given := remaining[parameter.Name]
		delete(remaining, parameter.Name)
		switch {
		case parameter.In == "header":
		case !given && parameter.IsRequired:
			return nil, fmt.Errorf("%s needs %s", operation.ID, parameter.Name)
		case !given:
		case parameter.In == "path":
			path = strings.ReplaceAll(path, "{"+parameter.Name+"}", url.PathEscape(text(value)))
		case parameter.In == "query":
			query.Set(parameter.Name, text(value))
		}
	}
	var body io.Reader
	var mediaType string
	switch {
	case operation.TakesFile():
		if file == nil {
			return nil, fmt.Errorf("%s needs a file", operation.ID)
		}
		body, mediaType = file, operation.Body.MediaType
	case operation.Body != nil:
		properties, _ := operation.Body.Schema["properties"].(map[string]any)
		fields := map[string]any{}
		for name := range properties {
			if value, given := remaining[name]; given {
				fields[name] = value
				delete(remaining, name)
			}
		}
		for _, name := range list(operation.Body.Schema["required"]) {
			if _, given := fields[name]; !given {
				return nil, fmt.Errorf("%s needs %s", operation.ID, name)
			}
		}
		encoded, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		body, mediaType = bytes.NewReader(encoded), mediaTypeJSON
	}
	for name := range remaining {
		return nil, fmt.Errorf("%s takes no %s", operation.ID, name)
	}
	target := strings.TrimSuffix(baseURL, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, operation.Method, target, body)
	if err != nil {
		return nil, err
	}
	if mediaType != "" {
		request.Header.Set("Content-Type", mediaType)
	}
	return request, nil
}

func text(value any) string {
	if value, ok := value.(string); ok {
		return value
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

// Open calls an operation and returns the response with its body unread,
// for an answer that is a stream. The caller closes the body.
func (client Client) Open(ctx context.Context, operation Operation, arguments map[string]any, file io.Reader) (*http.Response, error) {
	request, err := operation.NewRequest(ctx, client.BaseURL, arguments, file)
	if err != nil {
		return nil, err
	}
	transport := client.HTTP
	if transport == nil {
		transport = http.DefaultClient
	}
	return transport.Do(request)
}

// Call calls an operation and reads its whole answer.
func (client Client) Call(ctx context.Context, operation Operation, arguments map[string]any, file io.Reader) (Result, error) {
	response, err := client.Open(ctx, operation, arguments, file)
	if err != nil {
		return Result{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, ResponseMaximumBytes+1))
	if err != nil {
		return Result{}, err
	}
	if len(body) > ResponseMaximumBytes {
		return Result{}, fmt.Errorf("client: the answer to %s is over %d bytes", operation.ID, ResponseMaximumBytes)
	}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	return Result{StatusCode: response.StatusCode, MediaType: mediaType, Body: body}, nil
}

// Through is an HTTP client whose requests are served by the handler in
// this process, with no socket between. It lets a client of the API live in
// the server's own process and still go through the API.
func Through(handler http.Handler) *http.Client {
	return &http.Client{Transport: direct{handler}}
}

type direct struct{ handler http.Handler }

func (direct direct) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := &recorder{header: http.Header{}}
	direct.handler.ServeHTTP(recorder, request)
	if recorder.statusCode == 0 {
		recorder.statusCode = http.StatusOK
	}
	return &http.Response{
		StatusCode: recorder.statusCode, Status: http.StatusText(recorder.statusCode),
		Header: recorder.header, Body: io.NopCloser(&recorder.body), Request: request,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
	}, nil
}

type recorder struct {
	header     http.Header
	statusCode int
	body       bytes.Buffer
}

func (recorder *recorder) Header() http.Header { return recorder.header }

func (recorder *recorder) WriteHeader(statusCode int) {
	if recorder.statusCode == 0 {
		recorder.statusCode = statusCode
	}
}

func (recorder *recorder) Write(payload []byte) (int, error) {
	recorder.WriteHeader(http.StatusOK)
	return recorder.body.Write(payload)
}
