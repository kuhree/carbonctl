package client

import (
	"bufio"
	"io"
	"strings"
)

// StreamLineMaximumBytes is the longest line of a stream ReadStream takes.
const StreamLineMaximumBytes = 1 << 20

// StreamEvent is one server-sent event.
type StreamEvent struct {
	Name string
	ID   string
	Data string
}

// ReadStream reads server-sent events until the stream ends or handle
// returns false. Comments and fields it does not know are skipped.
func ReadStream(stream io.Reader, handle func(StreamEvent) bool) error {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 0, 64<<10), StreamLineMaximumBytes)
	var event StreamEvent
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) > 0 {
				event.Data = strings.Join(data, "\n")
				if !handle(event) {
					return nil
				}
			}
			event, data = StreamEvent{}, nil
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event.Name = value
		case "id":
			event.ID = value
		case "data":
			data = append(data, value)
		}
	}
	return scanner.Err()
}
