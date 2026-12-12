package sdcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

var ErrUnknownTopic = errors.New("sdcp: message has an unknown topic")

// Message is one of StatusReport, AttributesReport, Response, ErrorReport or
// Notice: everything the printer sends on its websocket.
type Message interface {
	message()
}

type StatusReport struct {
	MainboardID string
	Status      Status
}

type AttributesReport struct {
	MainboardID string
	Attributes  Attributes
}

// Response answers the request with the same RequestID. Data is the reply's
// body as sent; the methods in reply.go read it for one command each.
type Response struct {
	MainboardID     string
	RequestID       string
	Command         Command
	Acknowledgement Acknowledgement
	Data            json.RawMessage
}

type ErrorReport struct {
	MainboardID string
	Code        string
}

type Notice struct {
	MainboardID string
	Kind        int
	Text        string
}

func (StatusReport) message()     {}
func (AttributesReport) message() {}
func (Response) message()         {}
func (ErrorReport) message()      {}
func (Notice) message()           {}

func Decode(frame []byte) (Message, error) {
	var envelope struct {
		Topic       string          `json:"Topic"`
		MainboardID string          `json:"MainboardID"`
		Status      json.RawMessage `json:"Status"`
		Attributes  json.RawMessage `json:"Attributes"`
		Data        struct {
			Command     Command         `json:"Cmd"`
			RequestID   string          `json:"RequestID"`
			MainboardID string          `json:"MainboardID"`
			Data        json.RawMessage `json:"Data"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return nil, fmt.Errorf("sdcp: message is not JSON: %w", err)
	}
	kind, topicMainboardID, _ := strings.Cut(strings.TrimPrefix(envelope.Topic, "sdcp/"), "/")
	mainboardID := firstNonEmpty(envelope.MainboardID, envelope.Data.MainboardID, topicMainboardID)

	switch kind {
	case "status":
		var status Status
		if err := json.Unmarshal(envelope.Status, &status); err != nil {
			return nil, fmt.Errorf("sdcp: status: %w", err)
		}
		if len(status.MachineStates) == 0 {
			return nil, errors.New("sdcp: status has no machine state")
		}
		return StatusReport{MainboardID: mainboardID, Status: status}, nil
	case "attributes":
		var attributes Attributes
		if err := json.Unmarshal(envelope.Attributes, &attributes); err != nil {
			return nil, fmt.Errorf("sdcp: attributes: %w", err)
		}
		return AttributesReport{MainboardID: mainboardID, Attributes: attributes}, nil
	case "response":
		var body struct {
			Acknowledgement *Acknowledgement `json:"Ack"`
		}
		if err := json.Unmarshal(envelope.Data.Data, &body); err != nil || body.Acknowledgement == nil {
			return nil, errors.New("sdcp: response has no acknowledgement")
		}
		return Response{
			MainboardID:     mainboardID,
			RequestID:       strings.TrimFunc(envelope.Data.RequestID, unicode.IsControl),
			Command:         envelope.Data.Command,
			Acknowledgement: *body.Acknowledgement,
			Data:            envelope.Data.Data,
		}, nil
	case "error":
		var body struct {
			Code json.RawMessage `json:"ErrorCode"`
		}
		if err := json.Unmarshal(envelope.Data.Data, &body); err != nil {
			return nil, fmt.Errorf("sdcp: error: %w", err)
		}
		return ErrorReport{MainboardID: mainboardID, Code: strings.Trim(string(body.Code), `"`)}, nil
	case "notice":
		var body struct {
			Kind int    `json:"Type"`
			Text string `json:"Message"`
		}
		if err := json.Unmarshal(envelope.Data.Data, &body); err != nil {
			return nil, fmt.Errorf("sdcp: notice: %w", err)
		}
		return Notice{MainboardID: mainboardID, Kind: body.Kind, Text: body.Text}, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownTopic, envelope.Topic)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// EncodeStatusReport writes a status as the printer sends it. The simulated
// printer and the tests use it; carbonctl never sends one.
func EncodeStatusReport(report StatusReport) ([]byte, error) {
	return json.Marshal(struct {
		Status      Status `json:"Status"`
		MainboardID string `json:"MainboardID"`
		Topic       string `json:"Topic"`
	}{report.Status, report.MainboardID, "sdcp/status/" + report.MainboardID})
}

func EncodeAttributesReport(report AttributesReport) ([]byte, error) {
	return json.Marshal(struct {
		Attributes  Attributes `json:"Attributes"`
		MainboardID string     `json:"MainboardID"`
		Topic       string     `json:"Topic"`
	}{report.Attributes, report.MainboardID, "sdcp/attributes/" + report.MainboardID})
}

// EncodeResponse writes a response as the printer sends it. Fields is the
// reply's body beside its acknowledgement and may be nil.
func EncodeResponse(response Response, fields map[string]any) ([]byte, error) {
	body := map[string]any{}
	for name, value := range fields {
		body[name] = value
	}
	body["Ack"] = response.Acknowledgement
	type data struct {
		Command     Command        `json:"Cmd"`
		Data        map[string]any `json:"Data"`
		RequestID   string         `json:"RequestID"`
		MainboardID string         `json:"MainboardID"`
	}
	return json.Marshal(struct {
		Data  data   `json:"Data"`
		Topic string `json:"Topic"`
	}{data{response.Command, body, response.RequestID, response.MainboardID}, "sdcp/response/" + response.MainboardID})
}
