// Package upload sends a file to the printer over its HTTP upload endpoint,
// in pieces, as the printer's own page does. Shell, but for Pieces.
package upload

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

const (
	// PieceBytes is the size of each piece but the last.
	PieceBytes = 1 << 20
	// FileMaximumBytes is the largest file Upload takes. The whole file is
	// held in memory: its MD5 goes with the first piece.
	FileMaximumBytes = 256 << 20
	// PieceTimeout is how long the printer may take to accept one piece.
	PieceTimeout = 30 * time.Second
	// CloseDelay is how long the printer needs after the last piece before
	// the file can be started: it is still closing the file.
	CloseDelay = 1500 * time.Millisecond
	path       = "/uploadFile/upload"
)

// ErrTooLarge says the file is over FileMaximumBytes.
var ErrTooLarge = fmt.Errorf("upload: the file is over %d bytes", FileMaximumBytes)

// Refused is the printer saying no to a piece.
type Refused struct {
	Offset int64
	Reason string
}

func (refused Refused) Error() string {
	return fmt.Sprintf("the printer refused the piece at byte %d: %s", refused.Offset, refused.Reason)
}

// Piece is one part of a file: where it starts and how long it is.
type Piece struct {
	Offset int64
	Bytes  int64
}

// Pieces cuts a file of the given size into the pieces it is sent in. An
// empty file is one empty piece.
func Pieces(totalBytes, pieceBytes int64) []Piece {
	if totalBytes < 0 || pieceBytes <= 0 {
		panic("upload: a file's size is not negative and a piece's size is positive")
	}
	pieces := []Piece{}
	for offset := int64(0); offset < totalBytes; offset += pieceBytes {
		pieces = append(pieces, Piece{Offset: offset, Bytes: min(pieceBytes, totalBytes-offset)})
	}
	if len(pieces) == 0 {
		pieces = append(pieces, Piece{})
	}
	return pieces
}

// ValidName says whether a name can be a file on the printer: a bare file
// name, not a path.
func ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// Result is what was sent.
type Result struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"size_bytes"`
	MD5   string `json:"md5"`
}

type Uploader struct {
	// BaseURL is the printer's HTTP side, such as http://192.0.2.10.
	BaseURL string
	HTTP    *http.Client
	// NewID and Sleep are the randomness and the clock; a test passes its
	// own.
	NewID         func() string
	Sleep         func(ctx context.Context, duration time.Duration)
	MeterProvider metric.MeterProvider
}

// Upload sends the content to the printer as the named file. When it
// returns without an error the file is on the printer and can be started.
func (uploader Uploader) Upload(ctx context.Context, name string, content io.Reader) (result Result, err error) {
	defer func() { uploader.count(ctx, err, result.Bytes) }()
	if !ValidName(name) {
		return Result{}, fmt.Errorf("upload: %q is not a file name", name)
	}
	file, err := io.ReadAll(io.LimitReader(content, FileMaximumBytes+1))
	if err != nil {
		return Result{}, err
	}
	if len(file) > FileMaximumBytes {
		return Result{}, ErrTooLarge
	}
	sum := md5.Sum(file)
	result = Result{Name: name, Path: "/local/" + name, Bytes: int64(len(file)), MD5: hex.EncodeToString(sum[:])}
	transferID := randomID()
	if uploader.NewID != nil {
		transferID = uploader.NewID()
	}
	for _, piece := range Pieces(result.Bytes, PieceBytes) {
		if err := uploader.send(ctx, result, transferID, piece, file[piece.Offset:piece.Offset+piece.Bytes]); err != nil {
			return result, err
		}
	}
	if uploader.Sleep != nil {
		uploader.Sleep(ctx, CloseDelay)
		return result, ctx.Err()
	}
	select {
	case <-ctx.Done():
	case <-time.After(CloseDelay):
	}
	return result, ctx.Err()
}

func randomID() string {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		panic("upload: the system has no randomness: " + err.Error())
	}
	return hex.EncodeToString(value)
}

func (uploader Uploader) send(ctx context.Context, file Result, transferID string, piece Piece, content []byte) error {
	ctx, cancel := context.WithTimeout(ctx, PieceTimeout)
	defer cancel()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := [][2]string{
		{"S-File-MD5", file.MD5}, {"Check", "1"}, {"Offset", strconv.FormatInt(piece.Offset, 10)},
		{"Uuid", transferID}, {"TotalSize", strconv.FormatInt(file.Bytes, 10)},
	}
	for _, field := range fields {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return err
		}
	}
	part, err := form.CreateFormFile("File", file.Name)
	if err != nil {
		return err
	}
	if _, err := part.Write(content); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(uploader.BaseURL, "/")+path, &body)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
	client := uploader.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<16))
	if err != nil {
		return err
	}
	var answer struct {
		IsSuccess bool            `json:"success"`
		Messages  json.RawMessage `json:"messages"`
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal(raw, &answer) != nil {
		return Refused{Offset: piece.Offset, Reason: fmt.Sprintf("HTTP %s %s", response.Status, strings.TrimSpace(string(raw)))}
	}
	if !answer.IsSuccess {
		return Refused{Offset: piece.Offset, Reason: strings.Trim(string(answer.Messages), `"`)}
	}
	return nil
}

func (uploader Uploader) count(ctx context.Context, err error, sentBytes int64) {
	provider := uploader.MeterProvider
	if provider == nil {
		provider = noop.NewMeterProvider()
	}
	meter := provider.Meter("git.kuhree.com/kuhree.com/carbonctl/upload")
	var refused Refused
	outcome := "uploaded"
	switch {
	case errors.As(err, &refused):
		outcome = "refused"
	case err != nil:
		outcome = "failed"
	}
	if uploads, err := meter.Int64Counter("carbonctl.uploads", metric.WithDescription("Files sent to the printer, by outcome.")); err == nil {
		uploads.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
	}
	if sent, err := meter.Int64Counter("carbonctl.upload.bytes", metric.WithUnit("By"), metric.WithDescription("Bytes of files that reached the printer.")); err == nil && outcome == "uploaded" {
		sent.Add(ctx, sentBytes)
	}
}
