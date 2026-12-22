package api

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

type startInput struct {
	Body struct {
		Filename        string      `json:"filename" minLength:"1" doc:"The file's name on the printer, as list_files gives it."`
		IsBedLevelingOn bool        `json:"is_bed_leveling_on,omitempty" doc:"Level the bed before the print."`
		IsTimeLapseOn   bool        `json:"is_time_lapse_on,omitempty" doc:"Record a time-lapse video."`
		PlateType       int         `json:"plate_type,omitempty" minimum:"0" doc:"The printer's code for the build plate (PrintPlatformType); 0 unless the print needs another."`
		Slots           []slotInput `json:"slots,omitempty" doc:"Multi-colour is unproven here: explicitly map every colour. Single-colour starts refuse a slot map."`
	}
}

type slotInput struct {
	ColorIndex int `json:"color_index" minimum:"0" doc:"The colour's place in the file, from 0."`
	TrayID     int `json:"tray_id" minimum:"0" doc:"The feeder's tray, as get_materials numbers them."`
}

type startOutput struct {
	Body struct {
		Outcome  string        `json:"outcome"`
		Evidence string        `json:"evidence"`
		Phase    printer.Phase `json:"phase"`
		Job      *printer.Job  `json:"job,omitempty" doc:"The job, once the printer has named it. The printer names it when preparation ends, minutes after the start when the bed is leveled first."`
	}
}

func startParameters(input *startInput) sdcp.StartPrint {
	parameters := sdcp.StartPrint{
		Path: sdcp.LocalPath(input.Body.Filename), PlatformType: input.Body.PlateType,
		BedLeveling: sdcp.Flag(input.Body.IsBedLevelingOn), TimeLapse: sdcp.Flag(input.Body.IsTimeLapseOn),
	}
	for _, slot := range input.Body.Slots {
		parameters.Slots = append(parameters.Slots, sdcp.Slot{ColorIndex: slot.ColorIndex, TrayID: slot.TrayID})
	}
	return parameters
}

func (api *API) registerPrint() {
	huma.Register(api.huma, huma.Operation{
		OperationID: "start", Method: http.MethodPost, Path: "/print/start", Tags: []string{"print"},
		Summary:     "Start a print of a file on the printer",
		Description: "Checks idle status, kept toolpath, file size and available MD5, and loaded material. As a precaution since December 14, a final M749 runs from a verified -no-unload.gcode copy. A file with no kept copy is first read from the printer. A stuck Home is finished first, by heating to 140 C again, which takes about a minute. A file-not-found refusal is sent again, three times at most. Answers working with evidence, refused with a reason, or hung after 60 seconds without work: a stalled printer needs a restart.",
	}, func(ctx context.Context, input *startInput) (*startOutput, error) {
		generation := api.interrupts.Load()
		if !api.files.TryLock() {
			return nil, huma.Error409Conflict("refused: wait for the upload or file operation to finish")
		}
		defer api.files.Unlock()
		if !api.controls.TryLock() {
			return nil, huma.Error409Conflict("refused: another print command is pending; wait for its result")
		}
		defer api.controls.Unlock()
		if err := printer.Permit(api.config.Source.State(), api.config.Now(), sdcp.CommandStartPrint); err != nil {
			return nil, problem(err, "")
		}
		parameters := startParameters(input)
		if err := api.preflight(ctx, input.Body.Filename, &parameters); err != nil {
			return nil, huma.Error409Conflict("refused: " + err.Error())
		}
		if generation != api.interrupts.Load() {
			return nil, huma.Error409Conflict("refused: pause or stop requested during checks; check the screen before acting")
		}
		earlierHome := api.config.Source.State().HomePending
		started, err := api.config.Source.StartPrint(ctx, parameters)
		if err != nil {
			return nil, problem(err, "no reply to the start, so it may or may not have begun; read the status before starting again")
		}
		output := &startOutput{}
		output.Body.Outcome = "working"
		output.Body.Evidence = fmt.Sprintf("print status %d, nozzle target %.0f C, bed target %.0f C; watch the first five layers", started.Status.Print.Status, started.Status.NozzleTarget, started.Status.BedTarget)
		if path.Base(parameters.Path) != input.Body.Filename {
			output.Body.Evidence = path.Base(parameters.Path) + " without the final M749 unload as a precaution since December 14; " + output.Body.Evidence
		}
		if earlierHome {
			output.Body.Evidence = "finished an earlier home first; " + output.Body.Evidence
		}
		if len(parameters.Slots) > 0 {
			output.Body.Evidence += "; multi-colour is unproven here"
		}
		output.Body.Phase = started.Phase
		if started.Job.Active() {
			output.Body.Job = &started.Job
		}
		return output, nil
	})
	simple := func(id, path, summary, description string, command sdcp.Command) {
		huma.Register(api.huma, huma.Operation{
			OperationID: id, Method: http.MethodPost, Path: path, Tags: []string{"print"},
			Summary: summary, Description: description,
		}, func(ctx context.Context, _ *struct{}) (*commandOutput, error) {
			if printer.PrintCommand(command) {
				return api.control(ctx, command)
			}
			result, err := api.sendAccepted(ctx, command, nil)
			return &commandOutput{Body: result}, err
		})
	}
	simple("pause", "/print/pause", "Pause the print",
		"The printer finishes its move, parks and keeps its temperatures. The phase goes pausing, then paused.", sdcp.CommandPausePrint)
	simple("resume", "/print/resume", "Resume the paused print",
		"The phase goes resuming, then printing.", sdcp.CommandResumePrint)
	simple("stop", "/print/stop", "Stop the print for good",
		"The job ends as stopped and cannot be resumed.", sdcp.CommandStopPrint)
	simple("stop_feeding", "/print/stop-feeding", "Stop the filament the feeder is loading or unloading",
		"", sdcp.CommandStopFeeding)
	simple("skip_preheating", "/print/skip-preheating", "Skip the wait for the chamber to preheat",
		"", sdcp.CommandSkipPreheating)
}

// Confirm the transition, not its completion: the head can still be parking.
func (api *API) control(ctx context.Context, command sdcp.Command) (*commandOutput, error) {
	if command == sdcp.CommandResumePrint {
		if !api.controls.TryLock() {
			return nil, huma.Error409Conflict("refused: another print command is pending; wait for its result")
		}
		defer api.controls.Unlock()
	} else {
		api.interrupts.Add(1)
	}
	source := api.config.Source
	// Nothing runs yet while a start waits for a Home: cancelling it is the
	// whole of the stop or pause.
	if command != sdcp.CommandResumePrint && source.CancelWaiting() && !source.State().Phase.Underway() {
		return &commandOutput{Body: CommandResult{Command: int(command), Name: command.Name(), IsAccepted: true, Note: "cancelled the request waiting for an earlier home; the nozzle goes off when that home ends"}}, nil
	}
	updates, cancel := source.Subscribe()
	defer cancel()
	before := source.State().Phase
	response, err := api.send(ctx, command, nil)
	if err != nil {
		return nil, err
	}
	if response.Acknowledgement != sdcp.Accepted {
		return nil, huma.Error409Conflict(fmt.Sprintf("the printer refused %s while %s: %s. Read the status before acting.", command.Name(), before, sdcp.Refusal(command, response.Acknowledgement)))
	}
	result := resultOf(response)
	result.Before = before
	// The printer acts on a stop only when leveling ends, 7 min 40 s on
	// 2026-12-22, so there is no change to wait for.
	if command == sdcp.CommandStopPrint && before == printer.PhasePreparing {
		result.Phase, result.IsPending = before, true
		return &commandOutput{Body: result}, nil
	}
	timeout := time.NewTimer(api.confirmationTimeout)
	defer timeout.Stop()
	for {
		state := source.State()
		if state.Phase != before && printer.Changed(command, state) {
			result.Phase = state.Phase
			return &commandOutput{Body: result}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			return nil, huma.Error504GatewayTimeout(fmt.Sprintf("%s accepted but no change confirmed (before %s, now %s); check the printer screen", command.Name(), before, state.Phase))
		case _, ok := <-updates:
			if !ok {
				return nil, huma.Error503ServiceUnavailable("status lost after acceptance; check the printer screen")
			}
		}
	}
}
