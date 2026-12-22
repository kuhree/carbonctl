package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

const (
	// demonstrationAddressEnvironment names the loopback address the
	// demonstration listens on. Without it the test is skipped.
	demonstrationAddressEnvironment = "CARBONCTL_DEMONSTRATION_ADDRESS"
	demonstrationTickInterval       = 500 * time.Millisecond
	demonstrationLayers             = 400
	demonstrationFilename           = "bracket.gcode"
	// demonstrationGCodeEnvironment names a G-code file to print in place of
	// the made-up one, and demonstrationSpeedEnvironment how many times
	// faster than its feed rates.
	demonstrationGCodeEnvironment = "CARBONCTL_DEMONSTRATION_GCODE"
	demonstrationSpeedEnvironment = "CARBONCTL_DEMONSTRATION_SPEED"
	demonstrationSpeed            = 20
	demonstrationStatusInterval   = time.Second
)

// demonstrationModel is the printer with the file to print. With a G-code
// file the toolpath is returned too.
func demonstrationModel(t *testing.T) (*simulation.Printer, string, *simulation.Toolpath) {
	t.Helper()
	filePath := os.Getenv(demonstrationGCodeEnvironment)
	if filePath == "" {
		model := simulation.New(nil)
		model.AddFile(demonstrationFilename, []byte("; filament_type = PLA\n"+strings.Repeat(";LAYER_CHANGE\nG1 X100 Y100 E1\n", demonstrationLayers)), time.Now())
		return model, demonstrationFilename, nil
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	model := simulation.New(nil)
	model.Now = time.Now
	name := filepath.Base(filePath)
	model.AddFile(name, content, time.Now())
	toolpath := simulation.PlanToolpath(content)
	return model, name, &toolpath
}

func speedFromEnvironment(t *testing.T) float64 {
	t.Helper()
	text := os.Getenv(demonstrationSpeedEnvironment)
	if text == "" {
		return demonstrationSpeed
	}
	speed, err := strconv.ParseFloat(text, 64)
	if err != nil || speed <= 0 {
		t.Fatalf("%s is %q, not a positive number", demonstrationSpeedEnvironment, text)
	}
	return speed
}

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
	model, filename, toolpath := demonstrationModel(t)
	speed := speedFromEnvironment(t)
	host := simulation.NewHost(model)
	defer host.Close()
	listener, err := listenOnLoopback(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveOn(ctx, listener, serveConfig{websocketURL: host.URL(), uploadURL: "http://" + host.Address(), stateDirectory: t.TempDir()})
	}()

	server := "http://" + listener.Addr().String()
	started := false
	var printingSince time.Time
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
				if err := run(ctx, []string{"get-gcode", "--path", filename, "--server", server}, io.Discard, io.Discard); err != nil {
					continue
				}
				if err := run(ctx, []string{"start", "--filename", filename, "--server", server}, io.Discard, io.Discard); err != nil {
					t.Fatal(err)
				}
				started = true
				continue
			}
			isPrinting := false
			host.With(func(printer *simulation.Printer) { isPrinting = printer.Status().Print.Status == sdcp.PrintPrinting })
			if toolpath == nil || !isPrinting {
				host.Tick()
				continue
			}
			if printingSince.IsZero() {
				printingSince = time.Now()
				ticker.Reset(demonstrationStatusInterval)
			}
			var frame []byte
			host.With(func(printer *simulation.Printer) {
				printer.Show(toolpath.At(time.Since(printingSince).Seconds() * speed))
				frame = printer.StatusFrame()
			})
			host.Push(frame)
		}
	}
}
