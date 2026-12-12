package sdcp

import (
	"encoding/json"
	"errors"
	"time"
)

var ErrMissingRequestID = errors.New("sdcp: request has no request identity")

// fromWebClient is the source the printer's own page names itself as.
const fromWebClient = 1

// Request is one command for the printer. The caller supplies the identities
// and the time, so encoding the same request twice gives the same bytes.
//
// RequestID is 32 hexadecimal characters: the firmware echoes a dashed UUID
// with a stray trailing byte. MainboardID may be empty: the printer answers
// a request that names no mainboard, which is how its own page sends them,
// and every answer names the mainboard.
type Request struct {
	Command     Command
	Parameters  any
	MessageID   string
	RequestID   string
	MainboardID string
	SentAt      time.Time
}

func (request Request) Encode() ([]byte, error) {
	if request.RequestID == "" {
		return nil, ErrMissingRequestID
	}
	parameters := request.Parameters
	if parameters == nil {
		parameters = struct{}{}
	}
	return json.Marshal(requestEnvelope{
		ID: request.MessageID,
		Data: requestData{
			Command:     request.Command,
			Parameters:  parameters,
			RequestID:   request.RequestID,
			MainboardID: request.MainboardID,
			Timestamp:   request.SentAt.UnixMilli(),
			From:        fromWebClient,
		},
		Topic: "sdcp/request/" + request.MainboardID,
	})
}

type requestEnvelope struct {
	ID    string      `json:"Id"`
	Data  requestData `json:"Data"`
	Topic string      `json:"Topic"`
}

type requestData struct {
	Command     Command `json:"Cmd"`
	Parameters  any     `json:"Data"`
	RequestID   string  `json:"RequestID"`
	MainboardID string  `json:"MainboardID"`
	// Timestamp is in milliseconds in a request, as the printer's own page
	// sends it; the printer's messages carry seconds.
	Timestamp int64 `json:"TimeStamp"`
	From      int   `json:"From"`
}

// DecodeRequest reads a request as the printer does. The simulated printer
// uses it; Parameters holds the request's body as sent.
func DecodeRequest(frame []byte) (Request, error) {
	var envelope struct {
		ID   string `json:"Id"`
		Data struct {
			Command     Command         `json:"Cmd"`
			Parameters  json.RawMessage `json:"Data"`
			RequestID   string          `json:"RequestID"`
			MainboardID string          `json:"MainboardID"`
			Timestamp   int64           `json:"TimeStamp"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return Request{}, err
	}
	if envelope.Data.RequestID == "" {
		return Request{}, ErrMissingRequestID
	}
	return Request{
		Command:     envelope.Data.Command,
		Parameters:  envelope.Data.Parameters,
		MessageID:   envelope.ID,
		RequestID:   envelope.Data.RequestID,
		MainboardID: envelope.Data.MainboardID,
		SentAt:      time.UnixMilli(envelope.Data.Timestamp),
	}, nil
}
