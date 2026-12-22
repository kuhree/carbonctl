package api

import (
	"encoding/json"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/session"
)

// Status is the printer's state in the API's own words: every number has
// its unit in its name, and the phase is carbonctl's reading of the
// printer's codes.
type Status struct {
	IsConnected        bool                     `json:"is_connected" doc:"Whether carbonctl's connection to the printer is up."`
	DisconnectReason   session.DisconnectReason `json:"disconnect_reason,omitempty" enum:"program-not-listening,unreachable,dropped,other" doc:"Why the connection is down. program-not-listening: the printer is on the network and refuses the connection, so its own program is not running. unreachable: no answer, so the printer is off or off the network. dropped: the connection just ended and the next attempt has not finished. other: read disconnect_error."`
	DisconnectError    string                   `json:"disconnect_error,omitempty" doc:"The last connection error's own text."`
	ObservedAt         time.Time                `json:"observed_at" doc:"When the printer last sent its status."`
	AgeSeconds         float64                  `json:"age_seconds" doc:"How old that status is."`
	Phase              printer.Phase            `json:"phase" doc:"What the printer is doing: unknown, idle, busy, preparing, printing, feeding, pausing, paused, resuming, stopping, stopped, complete or failed."`
	StartingFilename   string                   `json:"starting_filename,omitempty" doc:"The accepted start requested this file. The printer has not named its job yet."`
	PreparationStalled bool                     `json:"preparation_stalled,omitempty" doc:"Preparing with no print status, heater target or reported movement for at least a minute. Even a stop on the screen can leave the printer in this state."`
	HeldNote           string                   `json:"held_note,omitempty" doc:"A nozzle request waiting for a Home to finish."`
	HomeNote           string                   `json:"home_note,omitempty" doc:"An earlier Home is being finished first, or is stuck until the next start or Home."`
	RestartReason      string                   `json:"restart_reason,omitempty" doc:"Why the printer needs a restart before the next start."`
	StopNote           string                   `json:"stop_note,omitempty" doc:"An accepted stop the printer has not acted on yet."`
	Job                *printer.Job             `json:"job,omitempty" doc:"The job underway, or the last one carbonctl saw."`
	MachineStates      []int                    `json:"machine_states" doc:"The printer's own machine state codes (SDCP CurrentStatus)."`
	PrintStatus        int                      `json:"print_status" doc:"The printer's own print status code (SDCP PrintInfo.Status)."`
	ErrorNumber        int                      `json:"error_number" doc:"The printer's error code for the print, 0 when it has none."`
	ElapsedSeconds     int                      `json:"elapsed_seconds"`
	TotalSeconds       int                      `json:"total_seconds" doc:"The printer's estimate for the whole print."`
	RemainingSeconds   int                      `json:"remaining_seconds"`
	SpeedPercent       int                      `json:"speed_percent"`
	Temperatures       Temperatures             `json:"temperatures"`
	FansPercent        Fans                     `json:"fans_percent"`
	Position           Position                 `json:"position_millimetres"`
	ZOffset            float64                  `json:"z_offset_millimetres"`
	IsLightOn          bool                     `json:"is_light_on"`
	HasFeeder          bool                     `json:"has_feeder" doc:"Whether the filament feeder (CANVAS) is connected."`
	IsTimeLapseOn      bool                     `json:"is_time_lapse_on"`
}

type Temperatures struct {
	Nozzle  Temperature `json:"nozzle"`
	Bed     Temperature `json:"bed"`
	Chamber Temperature `json:"chamber"`
}

type Temperature struct {
	Current float64 `json:"current_celsius"`
	Target  float64 `json:"target_celsius"`
}

type Fans struct {
	Model     int `json:"model"`
	Auxiliary int `json:"auxiliary"`
	Chamber   int `json:"chamber"`
}

type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

func statusOf(state printer.State, now time.Time) Status {
	status := state.Status
	view := Status{
		IsConnected:        state.Connected,
		ObservedAt:         state.ObservedAt,
		Phase:              state.Phase,
		PreparationStalled: state.PreparationStalled(),
		MachineStates:      []int{},
		PrintStatus:        int(status.Print.Status),
		ErrorNumber:        status.Print.ErrorNumber,
		ElapsedSeconds:     int(status.Print.ElapsedSeconds),
		TotalSeconds:       int(status.Print.TotalSeconds),
		SpeedPercent:       status.Print.SpeedPercent,
		Temperatures: Temperatures{
			Nozzle:  Temperature{Current: status.NozzleTemperature, Target: status.NozzleTarget},
			Bed:     Temperature{Current: status.BedTemperature, Target: status.BedTarget},
			Chamber: Temperature{Current: status.ChamberTemperature, Target: status.ChamberTarget},
		},
		FansPercent:   Fans{Model: status.Fans.Model, Auxiliary: status.Fans.Auxiliary, Chamber: status.Fans.Chamber},
		Position:      Position{X: status.Position.X, Y: status.Position.Y, Z: status.Position.Z},
		ZOffset:       status.ZOffset,
		IsLightOn:     bool(status.Light.On),
		HasFeeder:     bool(status.FeederConnected),
		IsTimeLapseOn: bool(status.TimeLapse),
		HeldNote:      state.HeldNote,
		HomeNote:      state.HomeNote,
		StopNote:      state.StopNote,
	}
	if state.RestartNeeded {
		view.RestartReason = printer.RestartReason
	}
	if view.Phase == "" {
		view.Phase = printer.PhaseUnknown
	}
	if !state.ObservedAt.IsZero() {
		view.AgeSeconds = now.Sub(state.ObservedAt).Seconds()
	}
	if remaining := int(status.Print.TotalSeconds - status.Print.ElapsedSeconds); remaining > 0 {
		view.RemainingSeconds = remaining
	}
	for _, machineState := range status.MachineStates {
		view.MachineStates = append(view.MachineStates, int(machineState))
	}
	if state.Phase.Underway() && (!state.Job.Active() || state.Job.Filename == "") {
		view.StartingFilename = state.StartingFilename
	}
	if state.Job.Exists() && (!state.Phase.Underway() || state.Job.Active()) {
		job := state.Job
		view.Job = &job
	}
	return view
}

// withDisconnection adds why the connection is down, from the session's last
// error. A connected status and a nil error are left as they are.
func withDisconnection(status Status, lastError error) Status {
	if status.IsConnected || lastError == nil {
		return status
	}
	status.DisconnectReason = session.ReasonOf(lastError)
	status.DisconnectError = lastError.Error()
	return status
}

// Printer is what the printer says of itself.
type Printer struct {
	Name                string   `json:"name"`
	MachineName         string   `json:"machine_name"`
	BrandName           string   `json:"brand_name"`
	FirmwareVersion     string   `json:"firmware_version"`
	ProtocolVersion     string   `json:"protocol_version"`
	MainboardID         string   `json:"mainboard_id"`
	Address             string   `json:"address"`
	Capabilities        []string `json:"capabilities"`
	FileTypes           []string `json:"file_types"`
	RemainingBytes      int64    `json:"remaining_bytes" doc:"Free storage on the printer."`
	IsCameraConnected   bool     `json:"is_camera_connected"`
	IsUSBDiskConnected  bool     `json:"is_usb_disk_connected"`
	VideoStreams        int      `json:"video_streams" doc:"Video streams open now."`
	MaximumVideoStreams int      `json:"maximum_video_streams"`
}

func printerOf(attributes sdcp.Attributes) Printer {
	list := func(values []string) []string {
		if values == nil {
			return []string{}
		}
		return values
	}
	return Printer{
		Name: attributes.Name, MachineName: attributes.MachineName, BrandName: attributes.BrandName,
		FirmwareVersion: attributes.FirmwareVersion, ProtocolVersion: attributes.ProtocolVersion,
		MainboardID: attributes.MainboardID, Address: attributes.MainboardAddress,
		Capabilities: list(attributes.Capabilities), FileTypes: list(attributes.FileTypes),
		RemainingBytes:    attributes.RemainingBytes,
		IsCameraConnected: bool(attributes.CameraConnected), IsUSBDiskConnected: bool(attributes.USBDiskConnected),
		VideoStreams: attributes.VideoStreams, MaximumVideoStreams: attributes.MaximumVideoStreams,
	}
}

// CommandResult is the printer's answer to one command.
type CommandResult struct {
	Before          printer.Phase `json:"before,omitempty"`
	Phase           printer.Phase `json:"phase,omitempty" doc:"Confirmed transition, not necessarily finished."`
	Note            string        `json:"note,omitempty" doc:"What carbonctl holds back for now."`
	IsPending       bool          `json:"is_pending,omitempty" doc:"Accepted and not yet acted on: a stop during preparation waits for leveling to end."`
	Command         int           `json:"command" doc:"The SDCP command number."`
	Name            string        `json:"name"`
	Acknowledgement int           `json:"acknowledgement" doc:"The printer's verdict; 0 is success."`
	IsAccepted      bool          `json:"is_accepted"`
	Refusal         string        `json:"refusal,omitempty" doc:"Why the printer refused, where the protocol says."`
	Data            any           `json:"data,omitempty" doc:"The answer's data as the printer sent it."`
}

func resultOf(response sdcp.Response) CommandResult {
	result := CommandResult{
		Command: int(response.Command), Name: response.Command.Name(),
		Acknowledgement: int(response.Acknowledgement), IsAccepted: response.Acknowledgement == sdcp.Accepted,
	}
	if !result.IsAccepted {
		result.Refusal = sdcp.Refusal(response.Command, response.Acknowledgement)
	}
	if len(response.Data) > 0 {
		_ = json.Unmarshal(response.Data, &result.Data)
	}
	return result
}

// Materials is the filament in the feeders, in the API's own words.
type Materials struct {
	IsAutoRefillOn bool     `json:"is_auto_refill_on" doc:"Whether the feeder carries on from another tray of the same filament when one runs out."`
	Feeders        []Feeder `json:"feeders"`
}

type Feeder struct {
	FeederID    int    `json:"feeder_id"`
	IsConnected bool   `json:"is_connected"`
	Trays       []Tray `json:"trays"`
}

type Tray struct {
	TrayID               int     `json:"tray_id" doc:"The tray's number, which start's slots take."`
	State                string  `json:"state" enum:"not-loaded,loaded,in-use,unknown" doc:"not-loaded: no filament is fed from the tray. loaded: its filament is ready. in-use: its filament is in the nozzle. unknown: a code carbonctl has not seen."`
	StateCode            int     `json:"state_code" doc:"The printer's own code for the state."`
	IsActive             bool    `json:"is_active" doc:"Whether the printer names this tray as the one feeding the nozzle."`
	FilamentType         string  `json:"filament_type"`
	FilamentName         string  `json:"filament_name"`
	Brand                string  `json:"brand"`
	Color                string  `json:"color" doc:"As the printer has it, such as #FFFFFF."`
	NozzleMinimumCelsius float64 `json:"nozzle_minimum_celsius"`
	NozzleMaximumCelsius float64 `json:"nozzle_maximum_celsius"`
}

var trayStates = map[sdcp.TrayStatus]string{
	sdcp.TrayNotLoaded: "not-loaded", sdcp.TrayLoaded: "loaded", sdcp.TrayInUse: "in-use",
}

func materialsOf(materials sdcp.Materials) Materials {
	view := Materials{IsAutoRefillOn: bool(materials.AutoRefill), Feeders: []Feeder{}}
	for _, feeder := range materials.Feeders {
		feederView := Feeder{FeederID: feeder.ID, IsConnected: bool(feeder.Connected), Trays: []Tray{}}
		for _, tray := range feeder.Trays {
			state, known := trayStates[tray.Status]
			if !known {
				state = "unknown"
			}
			feederView.Trays = append(feederView.Trays, Tray{
				TrayID: tray.ID, State: state, StateCode: int(tray.Status),
				IsActive:     feeder.ID == materials.ActiveFeederID && tray.ID == materials.ActiveTrayID,
				FilamentType: tray.FilamentType, FilamentName: tray.FilamentName, Brand: tray.Brand, Color: tray.Color,
				NozzleMinimumCelsius: tray.NozzleMinimumTemperature, NozzleMaximumCelsius: tray.NozzleMaximumTemperature,
			})
		}
		view.Feeders = append(view.Feeders, feederView)
	}
	return view
}
