package simulation

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gorilla/websocket"
)

// Host puts the simulated printer behind a real websocket, for tests of
// what talks to the printer over the network.
type Host struct {
	Heartbeats atomic.Int64

	server     *httptest.Server
	mutex      sync.Mutex
	printer    *Printer
	connection *websocket.Conn
}

func NewHost(printer *Printer) *Host {
	host := &Host{printer: printer}
	upgrader := websocket.Upgrader{}
	routes := http.NewServeMux()
	routes.HandleFunc("POST /uploadFile/upload", host.upload)
	routes.HandleFunc("GET /video", host.video)
	routes.HandleFunc("GET /local/{name...}", host.download)
	routes.HandleFunc("/websocket", func(writer http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		host.mutex.Lock()
		host.connection = connection
		host.mutex.Unlock()
		for {
			_, frame, err := connection.ReadMessage()
			if err != nil {
				return
			}
			if string(frame) == Heartbeat {
				host.Heartbeats.Add(1)
			}
			host.mutex.Lock()
			for _, answer := range host.printer.Handle(frame) {
				_ = connection.WriteMessage(websocket.TextMessage, answer)
			}
			host.mutex.Unlock()
		}
	})
	host.server = httptest.NewServer(routes)
	printer.VideoAddress = strings.TrimPrefix(host.server.URL, "http://") + "/video"
	return host
}

// Address is the host and port the printer's HTTP side answers on.
func (host *Host) Address() string { return strings.TrimPrefix(host.server.URL, "http://") }

// upload is the printer's upload endpoint: one piece of a file per request.
func (host *Host) upload(writer http.ResponseWriter, request *http.Request) {
	answer := func(isSuccess bool, reason string) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": isSuccess, "messages": reason})
	}
	file, header, err := request.FormFile("File")
	if err != nil {
		answer(false, err.Error())
		return
	}
	defer file.Close()
	content, _ := io.ReadAll(file)
	offset, _ := strconv.ParseInt(request.FormValue("Offset"), 10, 64)
	total, _ := strconv.ParseInt(request.FormValue("TotalSize"), 10, 64)
	host.mutex.Lock()
	err = host.printer.Upload(Piece{Name: header.Filename, MD5: request.FormValue("S-File-MD5"), Offset: offset, TotalBytes: total, Content: content})
	host.mutex.Unlock()
	if err != nil {
		answer(false, err.Error())
		return
	}
	answer(true, "")
}

// download is the printer's web server giving a file of its storage.
func (host *Host) download(writer http.ResponseWriter, request *http.Request) {
	host.mutex.Lock()
	content, contentType, found := host.printer.Download(request.PathValue("name"))
	host.mutex.Unlock()
	if !found {
		http.NotFound(writer, request)
		return
	}
	writer.Header().Set("Content-Type", contentType)
	_, _ = writer.Write(content)
}

// video is the camera: an MJPEG stream whose boundary parameter carries the
// delimiter's dashes, as the real printer's does. It sends one frame,
// or nothing at all while the stream is not enabled.
func (host *Host) video(writer http.ResponseWriter, request *http.Request) {
	host.mutex.Lock()
	frame := host.printer.VideoFrame()
	host.mutex.Unlock()
	writer.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=--foo")
	writer.WriteHeader(http.StatusOK)
	if frame == nil {
		return
	}
	fmt.Fprintf(writer, "--foo\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame))
	_, _ = writer.Write(frame)
	_, _ = writer.Write([]byte("\r\n--foo\r\n"))
	if flusher, ok := writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

// URL is the host's websocket address.
func (host *Host) URL() string {
	return "ws" + strings.TrimPrefix(host.server.URL, "http") + "/websocket"
}

func (host *Host) Close() { host.server.Close() }

// With changes the printer while no frame is being handled.
func (host *Host) With(change func(*Printer)) {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	change(host.printer)
}

// Push sends a frame to the connected client, as the printer pushes its
// status.
func (host *Host) Push(frame []byte) {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	if host.connection != nil {
		_ = host.connection.WriteMessage(websocket.TextMessage, frame)
	}
}

// Tick moves the printer one step and pushes its status.
func (host *Host) Tick() {
	var frame []byte
	host.With(func(printer *Printer) { printer.Tick(); frame = printer.StatusFrame() })
	host.Push(frame)
}

// Drop closes the connection from the printer's side.
func (host *Host) Drop() {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	if host.connection != nil {
		_ = host.connection.Close()
	}
}
