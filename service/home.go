package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// homing is what must outlast a restart of carbonctl.
type homing struct {
	Home          *printer.Home `json:"home,omitempty"`
	RestartNeeded bool          `json:"restart_needed,omitempty"`
}

func (service *Service) loadHoming() error {
	if service.config.HomePath == "" {
		return nil
	}
	data, err := os.ReadFile(service.config.HomePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &service.homing)
}

// saveHoming is called with the mutex held. A failure is logged: the request
// stays held in memory.
func (service *Service) saveHoming() {
	if service.config.HomePath == "" {
		return
	}
	data, err := json.Marshal(service.homing)
	if err == nil {
		temporary := service.config.HomePath + ".new"
		if err = os.WriteFile(temporary, data, 0o600); err == nil {
			err = os.Rename(temporary, service.config.HomePath)
		}
	}
	if err != nil {
		service.config.Logger.Error("the Home's state was not saved", "error", err)
	}
}

// observe is called with the mutex held, for each status.
func (service *Service) observe(at time.Time) {
	state := service.state
	if printer.Restarted(service.offlineSince, at) && (service.homing.Home != nil || service.homing.RestartNeeded) {
		// A restarted printer has its heaters off and an empty queue.
		service.restarts++
		service.homing = homing{}
		service.saveHoming()
	}
	service.offlineSince = time.Time{}
	if state.Phase != printer.PhasePreparing {
		service.stopPending = false
	}
	if home := service.homing.Home; home != nil {
		next := home.Observe(at, state.Status)
		if next != *home {
			service.homing.Home = &next
			service.saveHoming()
		}
	}
}

// current is the state with what carbonctl itself knows, the mutex held.
func (service *Service) current() printer.State {
	state := service.state
	if home := service.homing.Home; home != nil && home.Held != nil {
		state.HeldNote = printer.HeldNote(*home.Held)
	}
	state.RestartNeeded = service.homing.RestartNeeded
	if home := service.homing.Home; home != nil {
		state.HomePending = true
		switch {
		case service.waiting > 0 || !home.ReleasedAt.IsZero():
			state.HomeNote = printer.FinishingNote
		case home.Stalled:
			state.HomeNote = printer.StalledNote
		}
	}
	if service.stopPending && !state.PreparationStalled() {
		state.StopNote = printer.StopNote(service.startedAt, service.config.Now())
	}
	return state
}

// hold takes a lower nozzle target out of the settings while a Home runs. It
// reports whether anything is left to send.
func (service *Service) hold(parameters any) (any, bool) {
	data, err := json.Marshal(parameters)
	var fields map[string]any
	if err != nil || json.Unmarshal(data, &fields) != nil {
		return parameters, true
	}
	target, asked := fields["TempTargetNozzle"].(float64)
	service.mutex.Lock()
	defer service.mutex.Unlock()
	home := service.homing.Home
	// A stalled Home nobody has released holds nothing back.
	if home == nil || !asked || home.Stalled && home.ReleasedAt.IsZero() {
		return parameters, true
	}
	next := *home
	next.Held = nil
	if target < printer.HomeNozzleTarget {
		next.Held = &target
		delete(fields, "TempTargetNozzle")
		parameters = fields
	}
	service.homing.Home = &next
	service.saveHoming()
	return parameters, len(fields) > 0
}

// beginHome records a Home before it is sent, so nothing slips in between.
// The undo is for a printer that refuses it.
func (service *Service) beginHome() (undo func()) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	previous := service.homing.Home
	now := service.config.Now()
	home := printer.Home{StartedAt: now, Position: service.state.Status.Position}
	if previous != nil {
		home.Held = previous.Held
	}
	service.homing.Home = &home
	service.saveHoming()
	return func() {
		service.mutex.Lock()
		defer service.mutex.Unlock()
		service.homing.Home = previous
		service.saveHoming()
	}
}

// Advance does what is due for a Home: ends it and sends what was held, marks
// it stalled, or gives up on a release. It never heats. A send that fails is
// tried again at the next call.
func (service *Service) Advance(ctx context.Context) {
	service.advancing.Lock()
	defer service.advancing.Unlock()
	service.mutex.Lock()
	home, connected := service.homing.Home, service.state.Connected
	service.mutex.Unlock()
	if home == nil || !connected {
		return
	}
	step := home.Next(service.config.Now())
	target := home.Held
	off := 0.0
	switch step {
	case printer.HomeWait:
		return
	case printer.HomeStalled:
	case printer.HomeDone:
		// A release whose end the printer did not signal may leave its heat on.
		if target == nil && !home.ReleasedAt.IsZero() && !home.Finished && home.NozzleTarget == printer.HomeNozzleTarget {
			target = &off
		}
	case printer.HomeReleaseFailed:
		target = &off
	}
	if target != nil && !service.setNozzle(ctx, *target) {
		return
	}
	service.mutex.Lock()
	defer service.mutex.Unlock()
	current := service.homing.Home
	// A newer Home or nozzle request is judged at the next call.
	if current == nil || current.StartedAt != home.StartedAt || current.Held != home.Held {
		return
	}
	switch step {
	case printer.HomeStalled:
		next := *current
		next.Stalled, next.Held = true, nil
		service.homing.Home = &next
	case printer.HomeDone:
		// A Home that finishes shows the queue works again.
		service.homing = homing{RestartNeeded: service.homing.RestartNeeded && !home.PassedHeat}
	case printer.HomeReleaseFailed:
		service.homing = homing{RestartNeeded: true}
	}
	service.saveHoming()
}

// setNozzle sends a target past the hold.
func (service *Service) setNozzle(ctx context.Context, target float64) bool {
	service.mutex.Lock()
	requester := service.config.Requester
	service.mutex.Unlock()
	response, err := requester.Request(ctx, sdcp.CommandSetStatus, sdcp.SetStatus{NozzleTarget: &target})
	if err != nil || response.Acknowledgement != sdcp.Accepted {
		service.config.Logger.WarnContext(ctx, "the nozzle target was not set", "target", target, "error", err)
		return false
	}
	return true
}

var (
	// ErrHomeCancelled says a stop or pause ended the wait: nothing was sent.
	ErrHomeCancelled = errors.New("cancelled by a stop or pause while an earlier home was finishing; nothing was sent")
	ErrHomeAbandoned = errors.New("given up while an earlier home was finishing; nothing was sent")
)

// finishHome lets a request wait for an earlier Home to end, releasing it
// first when it is stuck. Only a start or a Home someone sent comes here, so
// nothing heats or moves unasked.
func (service *Service) finishHome(ctx context.Context, command sdcp.Command) error {
	service.mutex.Lock()
	if service.homing.Home == nil {
		service.mutex.Unlock()
		return nil
	}
	service.waiting++
	interrupts, restarts := service.interrupts.Load(), service.restarts
	service.mutex.Unlock()
	defer func() {
		service.mutex.Lock()
		defer service.mutex.Unlock()
		service.waiting--
	}()
	// Longer than a healthy Home and a release after it.
	deadline := service.config.Now().Add(2*printer.HomeTimeLimit + time.Minute)
	for {
		service.Advance(ctx)
		service.mutex.Lock()
		home, failed, restarted := service.homing.Home, service.homing.RestartNeeded, service.restarts != restarts
		service.mutex.Unlock()
		switch {
		case interrupts != service.interrupts.Load():
			return ErrHomeCancelled
		case restarted || service.config.Now().After(deadline):
			return ErrHomeAbandoned
		case home == nil && failed && command == sdcp.CommandStartPrint:
			return printer.Refusal{Command: command, Reason: printer.RestartReason}
		case home == nil:
			return nil
		// A second Home need not wait for a healthy one: the printer queues it.
		case command == sdcp.CommandHomeAxis && home.ReleasedAt.IsZero() && !home.NeedsRelease(service.config.Now()):
			return nil
		case home.NeedsRelease(service.config.Now()):
			if err := service.release(ctx); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ErrHomeAbandoned
		case <-time.After(service.config.HomePollInterval):
		}
	}
}

// release gives a stuck Home its 140 °C again and starts its clock.
func (service *Service) release(ctx context.Context) error {
	service.advancing.Lock()
	defer service.advancing.Unlock()
	service.mutex.Lock()
	home, state := service.homing.Home, service.state
	service.mutex.Unlock()
	if home == nil || !home.NeedsRelease(service.config.Now()) {
		return nil
	}
	// The same guard as for a Home: never under a job.
	if err := printer.Permit(state, service.config.Now(), sdcp.CommandHomeAxis); err != nil {
		return err
	}
	if !service.setNozzle(ctx, printer.HomeNozzleTarget) {
		return fmt.Errorf("the earlier home could not be released: %w", ErrHomeAbandoned)
	}
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if current := service.homing.Home; current != nil && current.StartedAt == home.StartedAt {
		next := *current
		next.ReleasedAt = service.config.Now()
		service.homing.Home = &next
		service.saveHoming()
	}
	return nil
}

// CancelWaiting drops the requests waiting for an earlier Home, and says
// whether there were any. The nozzle goes off when that Home has ended.
func (service *Service) CancelWaiting() bool {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if service.waiting == 0 {
		return false
	}
	service.interrupts.Add(1)
	if home := service.homing.Home; home != nil {
		next, off := *home, 0.0
		next.Held = &off
		service.homing.Home = &next
		service.saveHoming()
	}
	return true
}
