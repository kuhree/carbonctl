package api

import (
	"context"
	"net/http"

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
		Slots           []slotInput `json:"slots,omitempty" doc:"Which tray of the feeder prints each colour of the file. Leave out to print with the loaded filament."`
	}
}

type slotInput struct {
	ColorIndex int `json:"color_index" minimum:"0" doc:"The colour's place in the file, from 0."`
	TrayID     int `json:"tray_id" minimum:"0" doc:"The feeder's tray, as get_materials numbers them."`
}

type startOutput struct {
	Body struct {
		Phase printer.Phase `json:"phase"`
		Job   *printer.Job  `json:"job,omitempty" doc:"The job, once the printer has named it. The printer names it when preparation ends, minutes after the start when the bed is leveled first."`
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
		Description: "Answers once the printer shows the start at work (checking the file, homing, leveling, heating or printing), which can take a minute: the printer's acceptance alone is not a started print. A start the printer refuses as \"file not found\" is sent once more, as the printer needs after a finished print. A gateway timeout means the printer accepted the start and showed nothing at work: read the status before starting again. Refused while another job is underway.",
	}, func(ctx context.Context, input *startInput) (*startOutput, error) {
		started, err := api.config.Source.StartPrint(ctx, startParameters(input))
		if err != nil {
			return nil, problem(err, "the printer did not answer the start in time")
		}
		output := &startOutput{}
		output.Body.Phase = started.Phase
		if started.Job.Exists() {
			output.Body.Job = &started.Job
		}
		return output, nil
	})
	simple := func(id, path, summary, description string, command sdcp.Command) {
		huma.Register(api.huma, huma.Operation{
			OperationID: id, Method: http.MethodPost, Path: path, Tags: []string{"print"},
			Summary: summary, Description: description,
		}, func(ctx context.Context, _ *struct{}) (*commandOutput, error) {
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
