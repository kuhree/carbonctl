package simulation

import (
	"context"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// Link stands in for the session in tests: a request goes straight to the
// simulated printer, and every frame it answers with is delivered as a
// message, as the session would deliver it.
type Link struct {
	Printer *Printer
	Now     func() time.Time
	Deliver func(at time.Time, message sdcp.Message)
	Sent    []sdcp.Command
}

func (link *Link) Request(_ context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	link.Sent = append(link.Sent, command)
	frame, err := sdcp.Request{Command: command, Parameters: parameters, RequestID: "r", MainboardID: MainboardID, SentAt: link.Now()}.Encode()
	if err != nil {
		return sdcp.Response{}, err
	}
	var response sdcp.Response
	for _, answer := range link.Printer.Handle(frame) {
		message, err := sdcp.Decode(answer)
		if err != nil {
			return sdcp.Response{}, err
		}
		if reply, ok := message.(sdcp.Response); ok {
			response = reply
		}
		link.Deliver(link.Now(), message)
	}
	return response, nil
}

// Tick moves the printer one step and delivers the status it pushes.
func (link *Link) Tick() {
	link.Printer.Tick()
	message, err := sdcp.Decode(link.Printer.StatusFrame())
	if err != nil {
		panic(err)
	}
	link.Deliver(link.Now(), message)
}
