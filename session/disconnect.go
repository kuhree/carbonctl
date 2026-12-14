package session

import (
	"context"
	"errors"
	"net"
	"syscall"
)

// DisconnectReason is why the session has no connection to the printer,
// read from the error the last connection ended with or could not be made
// with.
type DisconnectReason string

const (
	// DisconnectProgramNotListening is a refused connection: the printer is
	// on the network and its program is not serving (seen from 2026-12-12 to
	// 2026-12-14, while the program crashed on every start).
	DisconnectProgramNotListening DisconnectReason = "program-not-listening"
	// DisconnectUnreachable is no answer at all: the printer is off, or off
	// the network.
	DisconnectUnreachable DisconnectReason = "unreachable"
	// DisconnectDropped is a connection that was up and ended. The next
	// attempt, a moment later, replaces it with what that attempt found.
	DisconnectDropped DisconnectReason = "dropped"
	DisconnectOther   DisconnectReason = "other"
)

var DisconnectReasons = []DisconnectReason{
	DisconnectProgramNotListening, DisconnectUnreachable, DisconnectDropped, DisconnectOther,
}

// ErrDropped marks the error of a connection that was up and ended.
var ErrDropped = errors.New("session: the connection to the printer ended")

// ReasonOf reads the reason from the session's last error. It asks what the
// error is, never what its text says.
func ReasonOf(err error) DisconnectReason {
	var networkError net.Error
	switch {
	case errors.Is(err, ErrDropped):
		return DisconnectDropped
	case errors.Is(err, syscall.ECONNREFUSED):
		return DisconnectProgramNotListening
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, context.DeadlineExceeded):
		return DisconnectUnreachable
	case errors.As(err, &networkError) && networkError.Timeout():
		return DisconnectUnreachable
	default:
		return DisconnectOther
	}
}
