package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// homePrinter accepts everything and notes what was sent.
type homePrinter struct {
	mutex sync.Mutex
	sent  []string
	now   time.Time
	// onSend lets a test play the printer's answer in its status.
	onSend func(sent string)
}

func (p *homePrinter) clock() time.Time {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return p.now
}

func (p *homePrinter) advance(d time.Duration) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.now = p.now.Add(d)
}

func (p *homePrinter) Request(_ context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	name := command.Name()
	if set, ok := parameters.(sdcp.SetStatus); ok && set.NozzleTarget != nil {
		name = map[float64]string{0: "off", 140: "heat"}[*set.NozzleTarget]
	}
	p.mutex.Lock()
	p.sent = append(p.sent, name)
	p.mutex.Unlock()
	if p.onSend != nil {
		p.onSend(name)
	}
	return sdcp.Response{Acknowledgement: sdcp.Accepted}, nil
}

func (p *homePrinter) count(name string) (n int) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	for _, sent := range p.sent {
		if sent == name {
			n++
		}
	}
	return n
}

func (p *homePrinter) report(s *Service, target, nozzle float64) {
	s.HandleMessage(p.clock(), sdcp.StatusReport{Status: sdcp.Status{
		MachineStates: []sdcp.MachineState{sdcp.MachineIdle}, NozzleTarget: target, NozzleTemperature: nozzle,
	}})
}

// stalled is a service whose Home never got past its heating.
func stalled(t *testing.T) (*Service, *homePrinter) {
	t.Helper()
	p := &homePrinter{now: time.Date(2026, 12, 22, 20, 0, 31, 0, time.UTC)}
	s, err := New(ctx, Config{Store: store.NewMemory(), Requester: p, Now: p.clock, HomePollInterval: time.Millisecond, StartConfirmationTimeout: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	p.report(s, 0, 30)
	if _, err := s.Send(ctx, sdcp.CommandHomeAxis, sdcp.HomeAxis{Axes: "XYZ"}); err != nil {
		t.Fatal(err)
	}
	p.advance(printer.HomeTimeLimit)
	p.report(s, 0, 30)
	s.Advance(ctx)
	if p.count("heat") != 0 || s.State().HomeNote != printer.StalledNote {
		t.Fatalf("heated unasked or not stalled: %v", p.sent)
	}
	return s, p
}

func startStalled(t *testing.T, s *Service) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := s.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"})
		done <- err
	}()
	return done
}

func eventually(t *testing.T, is func() bool) {
	t.Helper()
	for range 2000 {
		if is() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("it never happened")
}

func TestAStartReleasesAStuckHomeFirst(t *testing.T) {
	s, p := stalled(t)
	done := startStalled(t, s)
	eventually(t, func() bool { return p.count("heat") == 1 })
	if s.State().HomeNote != printer.FinishingNote || p.count("start-print") != 0 {
		t.Fatalf("%q %v", s.State().HomeNote, p.sent)
	}
	p.report(s, 140, 139)
	p.report(s, 0, 140)
	<-done
	if p.count("start-print") != 1 {
		t.Fatal(p.sent)
	}
}

func TestAStopCancelsTheStartWaitingForAHome(t *testing.T) {
	s, p := stalled(t)
	done := startStalled(t, s)
	eventually(t, func() bool { return p.count("heat") == 1 })
	offs := p.count("off")
	if !s.CancelWaiting() {
		t.Fatal("nothing waited")
	}
	if err := <-done; !errors.Is(err, ErrHomeCancelled) || p.count("off") != offs {
		t.Fatal(err, p.sent)
	}
	p.report(s, 140, 139)
	p.report(s, 0, 140)
	s.Advance(ctx)
	if p.count("off") != offs+1 || p.count("start-print") != 0 {
		t.Fatal(p.sent)
	}
}

func TestAReleaseThatDoesNotEndNeedsARestart(t *testing.T) {
	s, p := stalled(t)
	done := startStalled(t, s)
	eventually(t, func() bool { return p.count("heat") == 1 })
	offs := p.count("off")
	p.advance(printer.HomeTimeLimit)
	p.report(s, 140, 60)
	var refusal printer.Refusal
	if err := <-done; !errors.As(err, &refusal) || refusal.Reason != printer.RestartReason {
		t.Fatal(err)
	}
	if p.count("off") != offs+1 || p.count("start-print") != 0 || !s.State().RestartNeeded {
		t.Fatal(p.sent)
	}
}

func TestOfTwoStartsDuringAReleaseOneGoesThrough(t *testing.T) {
	s, p := stalled(t)
	first := startStalled(t, s)
	eventually(t, func() bool { return p.count("heat") == 1 })
	var refusal printer.Refusal
	if err := <-startStalled(t, s); !errors.As(err, &refusal) {
		t.Fatal(err)
	}
	p.report(s, 140, 139)
	p.report(s, 0, 140)
	<-first
	if p.count("start-print") != 1 || p.count("heat") != 1 {
		t.Fatal(p.sent)
	}
}
