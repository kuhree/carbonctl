package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

const (
	// demonstrationAddressEnvironment names the loopback address the
	// demonstration listens on. Without it the test is skipped.
	demonstrationAddressEnvironment = "CARBONCTL_DEMONSTRATION_ADDRESS"
	demonstrationTickInterval       = 500 * time.Millisecond
	demonstrationLayers             = 400
	demonstrationFilename           = "bracket.gcode"
)

// TestDemonstration is the whole server with a print underway on the
// simulated printer, for a person or a browser test to open the pages
// against. It runs until it is interrupted:
//
//	CARBONCTL_DEMONSTRATION_ADDRESS=127.0.0.1:9186 go test -run TestDemonstration -timeout 0 ./cmd/carbonctl
func TestDemonstration(t *testing.T) {
	address := os.Getenv(demonstrationAddressEnvironment)
	if address == "" {
		t.Skip(demonstrationAddressEnvironment + " is not set")
	}
	host := simulation.NewHost(simulation.New(map[string]int{demonstrationFilename: demonstrationLayers}))
	defer host.Close()
	listener, err := listenOnLoopback(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveOn(ctx, listener, serveConfig{websocketURL: host.URL(), stateDirectory: t.TempDir()})
	}()

	server := "http://" + listener.Addr().String()
	started := false
	ticker := time.NewTicker(demonstrationTickInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-stopped:
			if err != nil {
				t.Fatal(err)
			}
			return
		case <-ticker.C:
			if !started {
				started = run(ctx, []string{"send-command", "--command", "128", "--parameters", `{"Filename":"` + demonstrationFilename + `"}`, "--server", server}, io.Discard, io.Discard) == nil
				continue
			}
			host.Tick()
		}
	}
}
