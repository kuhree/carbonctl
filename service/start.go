package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// StartRefused is the printer saying no to a start.
type StartRefused struct {
	Acknowledgement sdcp.Acknowledgement
	Sends           int
}

func (refused StartRefused) Error() string {
	reason := sdcp.Refusal(sdcp.CommandStartPrint, refused.Acknowledgement)
	return fmt.Sprintf("the printer refused the start: %s (sent %d of at most %d). Nothing started; check that the file is listed and the printer is idle, then start again.", reason, refused.Sends, printer.StartSendsMaximum)
}

// ErrStartNotConfirmed says the printer accepted a start and showed no job
// at work in time. The print may or may not be running: read the status before
// sending anything else.
var ErrStartNotConfirmed = errors.New("hung: the printer accepted the start but showed no work in time; it needs a restart if it stays preparing with no heat")

// StartPrint starts a file and returns the state once it shows the job at
// work (printer.HasStarted). An accepted command is not taken as a started
// print: the printer has accepted a start and never loaded it. The state's
// job can still be empty: the printer names the task some time after it
// begins. Only a "file not found" refusal is sent again.
func (service *Service) StartPrint(ctx context.Context, parameters sdcp.StartPrint) (started printer.State, err error) {
	if !service.starting.TryLock() {
		return printer.State{}, printer.Refusal{Command: sdcp.CommandStartPrint, Reason: "another start is underway; wait for its result"}
	}
	defer service.starting.Unlock()
	if err := service.finishHome(ctx, sdcp.CommandStartPrint); err != nil {
		return printer.State{}, err
	}
	sends := 0
	defer func() { service.instruments.countStart(ctx, err, sends) }()
	updates, cancel := service.Subscribe()
	defer func() { cancel() }()
	before := service.State()
	interrupts := service.interrupts.Load()
	for {
		sends++
		response, err := service.Send(ctx, sdcp.CommandStartPrint, parameters)
		if err != nil {
			return printer.State{}, err
		}
		if response.Acknowledgement == sdcp.Accepted {
			break
		}
		refusal := StartRefused{Acknowledgement: response.Acknowledgement, Sends: sends}
		if !printer.ShouldResendStart(response.Acknowledgement, sends) {
			return printer.State{}, refusal
		}
		service.config.Logger.WarnContext(ctx, "the start was refused as file not found; sending it again", "file", parameters.Path, "sends", sends)
		select {
		case <-ctx.Done():
			return printer.State{}, ctx.Err()
		case <-time.After(service.config.StartResendDelay):
		}
		if !service.canResend(ctx, parameters.Path) || interrupts != service.interrupts.Load() {
			return printer.State{}, refusal
		}
	}
	service.mutex.Lock()
	service.startedAt, service.stopPending = service.config.Now(), false
	if !service.state.Job.Active() || service.state.Job.Filename == "" {
		service.state.StartingFilename = path.Base(parameters.Path)
	}
	service.mutex.Unlock()
	timeout := time.NewTimer(service.config.StartConfirmationTimeout)
	defer timeout.Stop()
	for {
		state := service.State()
		if state.Phase == printer.PhaseFailed && (before.Phase != printer.PhaseFailed || state.Status.Print.ErrorNumber != 0) {
			return state, printer.Refusal{Command: sdcp.CommandStartPrint, Reason: fmt.Sprintf("printer error %d after acceptance; check the screen", state.Status.Print.ErrorNumber)}
		}
		if state.Phase == printer.PhaseStopping || state.Phase == printer.PhaseStopped && before.Phase != printer.PhaseStopped {
			return state, printer.Refusal{Command: sdcp.CommandStartPrint, Reason: "stopped after acceptance"}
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

// canResend asks the printer afresh: a start is sent again only when a new
// status permits it and the file is still listed.
func (service *Service) canResend(ctx context.Context, filePath string) bool {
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
	case _, ok := <-updates:
		if !ok || printer.Permit(service.State(), service.config.Now(), sdcp.CommandStartPrint) != nil {
			return false
		}
	case <-ctx.Done():
		return false
	}
	response, err = service.Send(ctx, sdcp.CommandListFiles, sdcp.InDirectory{Path: sdcp.LocalDirectory})
	if err != nil || response.Acknowledgement != sdcp.Accepted {
		return false
	}
	files, err := response.Files()
	return err == nil && slices.ContainsFunc(files, func(file sdcp.File) bool { return file.Path == filePath })
}
