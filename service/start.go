package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// StartRefused is the printer saying no to a start.
type StartRefused struct {
	Acknowledgement sdcp.Acknowledgement
	Attempts        int
	IdleConfirmed   bool
}

func (refused StartRefused) Error() string {
	if refused.IdleConfirmed && refused.Acknowledgement == 2 {
		return "The printer refused the start: file not found (Ack 2), which can happen after a finished print. Nothing started; confirmed idle, safe to request the start once more."
	}
	return fmt.Sprintf("the printer refused the start: %s. Check its screen and the file list before acting.", sdcp.Refusal(sdcp.CommandStartPrint, refused.Acknowledgement))
}

// ErrStartNotConfirmed says the printer accepted a start and showed no job
// at work in time. The print may or may not be running: read the status before
// sending anything else.
var ErrStartNotConfirmed = errors.New("hung: the printer accepted the start but showed no job in time; check its screen, do not retry")

// StartPrint starts a file and returns the state once it shows the job at
// work (printer.HasStarted). An accepted command is not taken as a started
// print: the printer has accepted a start and never loaded it. The state's
// job can still be empty: the printer names the task some time after it
// begins. A refusal is final.
func (service *Service) StartPrint(ctx context.Context, parameters sdcp.StartPrint) (started printer.State, err error) {
	attempts := 0
	defer func() { service.instruments.countStart(ctx, err, attempts) }()
	updates, cancel := service.Subscribe()
	defer func() { cancel() }()
	before := service.State()
	attempts++
	response, err := service.Send(ctx, sdcp.CommandStartPrint, parameters)
	if err != nil {
		return printer.State{}, err
	}
	if response.Acknowledgement != sdcp.Accepted {
		refusal := StartRefused{Acknowledgement: response.Acknowledgement, Attempts: attempts}
		if response.Acknowledgement == 2 {
			refusal.IdleConfirmed = service.confirmIdle(ctx)
		}
		return printer.State{}, refusal
	}
	service.mutex.Lock()
	if !service.state.Job.Active() || service.state.Job.Filename == "" {
		service.state.StartingFilename = path.Base(parameters.Path)
	}
	service.mutex.Unlock()
	timeout := time.NewTimer(service.config.StartConfirmationTimeout)
	defer timeout.Stop()
	for {
		state := service.State()
		if state.Phase == printer.PhaseFailed {
			return state, printer.Refusal{Command: sdcp.CommandStartPrint, Reason: fmt.Sprintf("printer error %d after acceptance; check the screen", state.Status.Print.ErrorNumber)}
		}
		if state.Phase == printer.PhaseStopping || state.Phase == printer.PhaseStopped && before.Phase != printer.PhaseStopped {
			return state, printer.Refusal{Command: sdcp.CommandStartPrint, Reason: "stopped after acceptance; check the printer screen"}
		}
		if printer.HasStarted(before, state) {
			return state, nil
		}
		select {
		case <-ctx.Done():
			return printer.State{}, ctx.Err()
		case <-timeout.C:
			service.config.Logger.ErrorContext(ctx, "an accepted start showed no job", "file", parameters.Path, "phase", service.State().Phase)
			state = service.State()
			return state, fmt.Errorf("%w (phase %s, print status %d, nozzle target %.0f, bed target %.0f)", ErrStartNotConfirmed, state.Phase, state.Status.Print.Status, state.Status.NozzleTarget, state.Status.BedTarget)
		case _, subscribed := <-updates:
			if !subscribed {
				updates, cancel = service.Subscribe()
			}
		}
	}
}

// An old idle observation does not justify inviting another start. Ask for
// status after the refusal and require a fresh report, never a second start.
func (service *Service) confirmIdle(ctx context.Context) bool {
	const confirmationTimeout = 3 * time.Second
	ctx, cancel := context.WithTimeout(ctx, confirmationTimeout)
	defer cancel()
	updates, unsubscribe := service.Subscribe()
	defer unsubscribe()
	response, err := service.Send(ctx, sdcp.CommandStatus, nil)
	if err != nil || response.Acknowledgement != sdcp.Accepted {
		return false
	}
	select {
	case update, ok := <-updates:
		state := service.State()
		return ok && update.State.Phase == printer.PhaseIdle && state.Phase == printer.PhaseIdle && printer.Permit(state, service.config.Now(), sdcp.CommandStartPrint) == nil
	case <-ctx.Done():
		return false
	}
}
