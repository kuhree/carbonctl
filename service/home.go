package service

import (
	"context"
	"encoding/json"
	"errors"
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
	if home == nil || !asked {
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

// Advance ends a Home that is over and sends what was held for it. A send
// that fails is tried again at the next call.
func (service *Service) Advance(ctx context.Context) {
	service.mutex.Lock()
	home, connected, requester := service.homing.Home, service.state.Connected, service.config.Requester
	service.mutex.Unlock()
	if home == nil || !connected {
		return
	}
	ended, stalled := home.Ended(service.config.Now())
	if !ended {
		return
	}
	if home.Held != nil {
		response, err := requester.Request(ctx, sdcp.CommandSetStatus, sdcp.SetStatus{NozzleTarget: home.Held})
		if err != nil || response.Acknowledgement != sdcp.Accepted {
			service.config.Logger.WarnContext(ctx, "the held nozzle target was not applied; trying again", "error", err)
			return
		}
	}
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if service.homing.Home != home {
		return
	}
	// A Home that finishes shows the queue works again.
	service.homing = homing{RestartNeeded: stalled || service.homing.RestartNeeded && !home.PassedHeat}
	service.saveHoming()
}
