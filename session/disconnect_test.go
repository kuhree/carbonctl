package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestReasonOf(t *testing.T) {
	dial := func(cause error) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: cause}
	}
	cases := []struct {
		name string
		err  error
		want DisconnectReason
	}{
		{"a refused connection, as from 2026-12-12 to 2026-12-14", dial(os.NewSyscallError("connect", syscall.ECONNREFUSED)), DisconnectProgramNotListening},
		{"no route to the printer", dial(os.NewSyscallError("connect", syscall.EHOSTUNREACH)), DisconnectUnreachable},
		{"no route to its network", dial(os.NewSyscallError("connect", syscall.ENETUNREACH)), DisconnectUnreachable},
		{"a dial that ran out of time", dial(os.ErrDeadlineExceeded), DisconnectUnreachable},
		{"a dial the context ended", fmt.Errorf("dial: %w", context.DeadlineExceeded), DisconnectUnreachable},
		{"a connection that was up and ended", fmt.Errorf("%w: %w", ErrDropped, io.ErrUnexpectedEOF), DisconnectDropped},
		{"a connection that was up and went silent", fmt.Errorf("%w: %w", ErrDropped, dial(os.ErrDeadlineExceeded)), DisconnectDropped},
		{"anything else", errors.New("websocket: bad handshake"), DisconnectOther},
	}
	for _, test := range cases {
		if got := ReasonOf(test.err); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
}

func TestAPrinterWhoseProgramIsDownIsToldFromOneThatIsGone(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	session, err := New(Config{
		URL: "ws://" + address + "/websocket", Limits: testLimits,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if session.LastError() != nil {
		t.Fatalf("a session that has not tried has %v", session.LastError())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { session.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "the refused connection is the last error", func() bool {
		return session.LastError() != nil
	})
	if got := ReasonOf(session.LastError()); got != DisconnectProgramNotListening || session.Connected() {
		t.Fatalf("got %s from %v", got, session.LastError())
	}
}
