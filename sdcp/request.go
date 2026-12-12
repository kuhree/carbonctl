package sdcp

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrMissingMainboardID = errors.New("sdcp: request has no mainboard identity")
	ErrMissingRequestID   = errors.New("sdcp: request has no request identity")
)

// fromWebClient is the source the printer's own page names itself as.
const fromWebClient = 1

// Request is one command for the printer. The caller supplies the identities
// and the time, so encoding the same request twice gives the same bytes.
//
// RequestID is 32 hexadecimal characters: the firmware echoes a dashed UUID
// with a stray trailing byte.
type Request struct {
	Command     Command
	Parameters  any
	MessageID   string
	RequestID   string
	MainboardID string
	SentAt      time.Time
}

func (request Request) Encode() ([]byte, error) {
	if request.MainboardID == "" {
		return nil, ErrMissingMainboardID
	}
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
			Timestamp:   request.SentAt.Unix(),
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
	Timestamp   int64   `json:"TimeStamp"`
	From        int     `json:"From"`
}
