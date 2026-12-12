// Package camera reads the printer's camera: one frame, or the stream as it
// is. Shell: it decides nothing about the printer.
package camera

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	// FrameMaximumBytes is the largest frame Snapshot accepts.
	FrameMaximumBytes = 8 << 20
	// SnapshotTimeout is how long one frame may take, from asking the
	// printer to open the stream to the frame's last byte.
	SnapshotTimeout = 10 * time.Second
	mediaTypeJPEG   = "image/jpeg"
	mediaTypeStream = "multipart/x-mixed-replace"
)

// ErrNoFrame says the camera answered and sent no picture.
var ErrNoFrame = errors.New("camera: the printer's camera sent no frame")

// Requester sends a command to the printer: the service.
type Requester interface {
	Send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error)
}

type Camera struct {
	Requester Requester
	// HTTP fetches the stream. It must have no overall timeout: Open's
	// stream stays open as long as its reader wants it.
	HTTP          *http.Client
	MeterProvider metric.MeterProvider
	Now           func() time.Time
}

// Open asks the printer to enable its video stream and opens it. The
// camera's address serves nothing until the stream has been enabled, which
// is why reading the address alone failed most of the time. The caller
// closes the stream.
func (camera Camera) Open(ctx context.Context) (stream io.ReadCloser, contentType string, err error) {
	response, err := camera.Requester.Send(ctx, sdcp.CommandVideoStream, sdcp.VideoStream{Enable: true})
	if err != nil {
		return nil, "", err
	}
	address, err := response.VideoURL()
	if err != nil {
		return nil, "", err
	}
	if address == "" {
		return nil, "", errors.New("camera: the printer named no address for its video stream")
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", err
	}
	client := camera.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	answer, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	if answer.StatusCode != http.StatusOK {
		answer.Body.Close()
		return nil, "", fmt.Errorf("camera: the video stream answered %s", answer.Status)
	}
	return answer.Body, answer.Header.Get("Content-Type"), nil
}

// Snapshot is one JPEG frame from the camera.
func (camera Camera) Snapshot(ctx context.Context) (frame []byte, err error) {
	now := camera.Now
	if now == nil {
		now = time.Now
	}
	started := now()
	defer func() { camera.count(ctx, err, now().Sub(started)) }()
	ctx, cancel := context.WithTimeout(ctx, SnapshotTimeout)
	defer cancel()
	stream, contentType, err := camera.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	return FirstFrame(stream, contentType)
}

// FirstFrame reads the first JPEG out of an MJPEG stream.
func FirstFrame(stream io.Reader, contentType string) ([]byte, error) {
	mediaType, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != mediaTypeStream || parameters["boundary"] == "" {
		return nil, fmt.Errorf("camera: the video stream is %q, not an MJPEG stream", contentType)
	}
	// The printer puts the delimiter's leading dashes inside the boundary
	// parameter; the delimiter on the wire has them once.
	boundary := strings.TrimPrefix(parameters["boundary"], "--")
	part, err := multipart.NewReader(stream, boundary).NextPart()
	if errors.Is(err, io.EOF) {
		return nil, ErrNoFrame
	}
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	defer part.Close()
	if partType := part.Header.Get("Content-Type"); partType != mediaTypeJPEG {
		return nil, fmt.Errorf("camera: the frame is %q, not a JPEG", partType)
	}
	frame, err := io.ReadAll(io.LimitReader(part, FrameMaximumBytes+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("camera: %w", err)
	case len(frame) > FrameMaximumBytes:
		return nil, fmt.Errorf("camera: the frame is over %d bytes", FrameMaximumBytes)
	case !isJPEG(frame):
		return nil, ErrNoFrame
	}
	return frame, nil
}

func isJPEG(frame []byte) bool {
	return len(frame) >= 4 &&
		frame[0] == 0xff && frame[1] == 0xd8 &&
		frame[len(frame)-2] == 0xff && frame[len(frame)-1] == 0xd9
}

func (camera Camera) count(ctx context.Context, err error, took time.Duration) {
	provider := camera.MeterProvider
	if provider == nil {
		provider = noop.NewMeterProvider()
	}
	meter := provider.Meter("git.kuhree.com/kuhree.com/carbonctl/camera")
	outcome := "captured"
	switch {
	case errors.Is(err, ErrNoFrame):
		outcome = "no-frame"
	case err != nil:
		outcome = "failed"
	}
	labels := metric.WithAttributes(attribute.String("outcome", outcome))
	if snapshots, err := meter.Int64Counter("carbonctl.camera.snapshots", metric.WithDescription("Snapshots asked of the camera, by outcome.")); err == nil {
		snapshots.Add(ctx, 1, labels)
	}
	if duration, err := meter.Float64Histogram("carbonctl.camera.snapshot.duration", metric.WithUnit("s"), metric.WithDescription("How long a snapshot took.")); err == nil {
		duration.Record(ctx, took.Seconds(), labels)
	}
}
