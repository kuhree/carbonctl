package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// StartRefused is the printer saying no to a start.
type StartRefused struct {
	Acknowledgement sdcp.Acknowledgement
	Attempts        int
}

func (refused StartRefused) Error() string {
	return fmt.Sprintf("the printer refused the start: %s", sdcp.Refusal(sdcp.CommandStartPrint, refused.Acknowledgement))
}

// ErrStartNotConfirmed says the printer accepted a start and showed no job
// at work in time. The print may or may not be running: read the status before
// sending anything else.
var ErrStartNotConfirmed = errors.New("the printer accepted the start but showed no job in time; read the status before starting again")

// StartPrint starts a file and returns the state once it shows the job at
// work (printer.HasStarted). An accepted command is not taken as a started
// print: the printer has accepted a start and never loaded it. The state's
// job can still be empty: the printer names the task some time after it
// begins. A start refused as "file not found"
// is sent once more, which is what the printer needs after a finished print
// (printer.StartAttemptsMaximum).
func (service *Service) StartPrint(ctx context.Context, parameters sdcp.StartPrint) (started printer.State, err error) {
	attempts := 0
	defer func() { service.instruments.countStart(ctx, err, attempts) }()
	updates, cancel := service.Subscribe()
	defer func() { cancel() }()
	before := service.State()
	for {
		attempts++
		response, err := service.Send(ctx, sdcp.CommandStartPrint, parameters)
		if err != nil {
			return printer.State{}, err
		}
		if response.Acknowledgement == sdcp.Accepted {
			break
		}
		if !printer.ShouldRetryStart(response.Acknowledgement, attempts) {
			return printer.State{}, StartRefused{Acknowledgement: response.Acknowledgement, Attempts: attempts}
		}
		service.config.Logger.WarnContext(ctx, "the start was refused as file not found; sending it once more", "file", parameters.Path)
	}
	timeout := time.NewTimer(service.config.StartConfirmationTimeout)
	defer timeout.Stop()
	for {
		if state := service.State(); printer.HasStarted(before, state) {
			return state, nil
		}
		select {
		case <-ctx.Done():
			return printer.State{}, ctx.Err()
		case <-timeout.C:
			service.config.Logger.ErrorContext(ctx, "an accepted start showed no job", "file", parameters.Path, "phase", service.State().Phase)
			return printer.State{}, ErrStartNotConfirmed
		case _, subscribed := <-updates:
			if !subscribed {
				updates, cancel = service.Subscribe()
			}
		}
	}
}
