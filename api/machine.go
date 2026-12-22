package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

type moveAxisInput struct {
	Body struct {
		Axis     string  `json:"axis" enum:"X,Y,Z"`
		Distance float64 `json:"distance_millimetres" doc:"How far to move; negative is toward the axis's origin."`
	}
}

type homeAxesInput struct {
	Body struct {
		Axes string `json:"axes" enum:"X,Y,Z,XY,XYZ" doc:"The axes to home."`
	}
}

type settingsInput struct {
	Body struct {
		NozzleTarget *float64 `json:"nozzle_target_celsius,omitempty" minimum:"0"`
		BedTarget    *float64 `json:"bed_target_celsius,omitempty" minimum:"0"`
		ModelFan     *int     `json:"model_fan_percent,omitempty" minimum:"0" maximum:"100"`
		AuxiliaryFan *int     `json:"auxiliary_fan_percent,omitempty" minimum:"0" maximum:"100"`
		ChamberFan   *int     `json:"chamber_fan_percent,omitempty" minimum:"0" maximum:"100"`
		IsLightOn    *bool    `json:"is_light_on,omitempty"`
		SpeedPercent *int     `json:"speed_percent,omitempty" minimum:"1" doc:"The print speed, as a percentage of the sliced speed."`
	}
}

// settingsOf is the printer's command for the settings asked for. The
// printer takes its three fan speeds together and its light as a whole, so
// what was not asked for is sent as it is now. Nothing asked for gives
// false.
func settingsOf(input *settingsInput, current sdcp.Status) (sdcp.SetStatus, bool) {
	body := input.Body
	parameters := sdcp.SetStatus{NozzleTarget: body.NozzleTarget, BedTarget: body.BedTarget, SpeedPercent: body.SpeedPercent}
	if body.ModelFan != nil || body.AuxiliaryFan != nil || body.ChamberFan != nil {
		fans := current.Fans
		for _, change := range []struct {
			asked  *int
			target *int
		}{{body.ModelFan, &fans.Model}, {body.AuxiliaryFan, &fans.Auxiliary}, {body.ChamberFan, &fans.Chamber}} {
			if change.asked != nil {
				*change.target = *change.asked
			}
		}
		parameters.Fans = &fans
	}
	if body.IsLightOn != nil {
		light := current.Light
		light.On = sdcp.Flag(*body.IsLightOn)
		parameters.Light = &light
	}
	isAnyAsked := parameters.NozzleTarget != nil || parameters.BedTarget != nil || parameters.SpeedPercent != nil ||
		parameters.Fans != nil || parameters.Light != nil
	return parameters, isAnyAsked
}

type materialsOutput struct {
	Body Materials
}

type powerLossInput struct {
	Body struct {
		Action string `json:"action" enum:"resume,cancel" doc:"Resume the print the power loss interrupted, or drop it."`
	}
}

func (api *API) registerMachine() {
	tags := []string{"machine"}
	huma.Register(api.huma, huma.Operation{
		OperationID: "move_axis", Method: http.MethodPost, Path: "/machine/move", Tags: tags,
		Summary:     "Move one axis",
		Description: "Refused while a job is underway: a move then would ruin the print.",
	}, func(ctx context.Context, input *moveAxisInput) (*commandOutput, error) {
		result, err := api.sendAccepted(ctx, sdcp.CommandMoveAxis, sdcp.MoveAxis{Axis: input.Body.Axis, Step: input.Body.Distance})
		return &commandOutput{Body: result}, err
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "home_axes", Method: http.MethodPost, Path: "/machine/home", Tags: tags,
		Summary:     "Home axes",
		Description: "Refused while a job is underway.",
	}, func(ctx context.Context, input *homeAxesInput) (*commandOutput, error) {
		result, err := api.sendAccepted(ctx, sdcp.CommandHomeAxis, sdcp.HomeAxis{Axes: input.Body.Axes})
		return &commandOutput{Body: result}, err
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "set_machine_settings", Method: http.MethodPost, Path: "/machine/settings", Tags: tags,
		Summary:     "Set temperature targets, fan speeds, the light or the print speed",
		Description: "Changes what is given and leaves the rest. Works during a print.",
	}, func(ctx context.Context, input *settingsInput) (*commandOutput, error) {
		parameters, isAnyAsked := settingsOf(input, api.config.Source.State().Status)
		if !isAnyAsked {
			return nil, huma.Error422UnprocessableEntity("name at least one setting to change")
		}
		result, err := api.sendAccepted(ctx, sdcp.CommandSetStatus, parameters)
		if err == nil && parameters.NozzleTarget != nil {
			result.Note = api.config.Source.State().HeldNote
		}
		return &commandOutput{Body: result}, err
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_materials", Method: http.MethodGet, Path: "/materials", Tags: tags,
		Summary:     "Read the filament in the feeder's trays",
		Description: "Each tray's filament, its state and its nozzle temperatures, and which tray feeds the nozzle. A tray keeps the filament it was last set to when it holds none: read its state.",
	}, func(ctx context.Context, _ *struct{}) (*materialsOutput, error) {
		response, err := api.ask(ctx, sdcp.CommandMaterials, nil)
		if err != nil {
			return nil, err
		}
		materials, err := response.Materials()
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		return &materialsOutput{Body: materialsOf(materials)}, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "answer_power_loss", Method: http.MethodPost, Path: "/machine/power-loss", Tags: tags,
		Summary:     "Resume or drop the print a power loss interrupted",
		Description: "After a power loss the printer waits for this answer before it does anything else.",
	}, func(ctx context.Context, input *powerLossInput) (*commandOutput, error) {
		result, err := api.sendAccepted(ctx, sdcp.CommandPowerLossAction, sdcp.PowerLossAction{Resume: input.Body.Action == "resume"})
		return &commandOutput{Body: result}, err
	})
}
