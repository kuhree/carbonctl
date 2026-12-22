package simulation

import (
	"encoding/json"
	"sort"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	MainboardID    = "0123456789abcdef0000000000000000"
	Heartbeat      = "ping"
	HeartbeatReply = "pong"
)

const (
	// FaultStrayByte answers with a control byte after the request identity,
	// as the firmware does for a dashed UUID.
	FaultStrayByte Fault = iota + 100
	// FaultNoReply swallows requests: no response is sent.
	FaultNoReply
)

// Handle answers one frame from a client with the frames the printer would
// send back, in order.
func (printer *Printer) Handle(frame []byte) [][]byte {
	if string(frame) == Heartbeat {
		return [][]byte{[]byte(HeartbeatReply)}
	}
	request, err := sdcp.DecodeRequest(frame)
	// A request for another mainboard is ignored; one that names none is
	// answered, as the real printer answers its own page (seen 2026-12-12).
	isForThisPrinter := request.MainboardID == "" || request.MainboardID == MainboardID
	if err != nil || !isForThisPrinter || printer.faults[FaultNoReply] {
		return nil
	}
	response := sdcp.Response{MainboardID: MainboardID, RequestID: request.RequestID, Command: request.Command}
	if printer.faults[FaultStrayByte] {
		response.RequestID += "\u0001"
	}
	var fields map[string]any
	var pushed [][]byte
	switch request.Command {
	case sdcp.CommandStatus:
		pushed = append(pushed, printer.StatusFrame())
	case sdcp.CommandAttributes:
		pushed = append(pushed, must(sdcp.EncodeAttributesReport(sdcp.AttributesReport{
			MainboardID: MainboardID,
			Attributes:  sdcp.Attributes{Name: "Simulated", MainboardID: MainboardID, FirmwareVersion: "V0.0.0"},
		})))
	case sdcp.CommandListFiles:
		fields = map[string]any{"FileList": printer.fileList()}
	case sdcp.CommandStartPrint, sdcp.CommandPausePrint, sdcp.CommandResumePrint, sdcp.CommandStopPrint:
		var parameters struct {
			Filename string `json:"Filename"`
		}
		_ = json.Unmarshal(request.Parameters.(json.RawMessage), &parameters)
		response.Acknowledgement = printer.Send(request.Command, strings.TrimPrefix(parameters.Filename, "/local/"))
		pushed = append(pushed, printer.StatusFrame())
	default:
		var pushes bool
		raw, _ := request.Parameters.(json.RawMessage)
		fields, response.Acknowledgement, pushes = printer.surface(request.Command, raw)
		if pushes {
			pushed = append(pushed, printer.StatusFrame())
		}
	}
	return append([][]byte{must(sdcp.EncodeResponse(response, fields))}, pushed...)
}

// StatusFrame is the status as the printer pushes it.
func (printer *Printer) StatusFrame() []byte {
	return must(sdcp.EncodeStatusReport(sdcp.StatusReport{MainboardID: MainboardID, Status: printer.Status()}))
}

func (printer *Printer) fileList() []sdcp.File {
	files := make([]sdcp.File, 0, len(printer.files))
	for name, stored := range printer.files {
		files = append(files, sdcp.File{
			Path: "/local/" + name, Kind: sdcp.KindFile, TotalLayers: stored.layers,
			Bytes: int64(len(stored.content)), CreatedAt: stored.createdAt.Unix(),
		})
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	return files
}

func must(frame []byte, err error) []byte {
	if err != nil {
		panic("simulation: a frame did not encode: " + err.Error())
	}
	return frame
}
