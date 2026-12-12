package simulation

import (
	"net/http"
	"net/http/httptest"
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
	host.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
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
	}))
	return host
}

// URL is the host's websocket address.
func (host *Host) URL() string { return "ws" + strings.TrimPrefix(host.server.URL, "http") }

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
