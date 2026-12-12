package sdcp

import (
	"encoding/json"
	"path"
	"strings"
)

// The parameters below are the Data of each command, as the printer's own
// web page sends them (read from its code on 2026-12-12). A command with no
// type here takes no parameters or has not been seen sent.

// LocalDirectory is where the printer keeps the files sent to it.
const LocalDirectory = "/local"

// LocalPath is a file's path on the printer from its name or its path.
func LocalPath(name string) string {
	return LocalDirectory + "/" + path.Base(strings.TrimSpace(name))
}

// StartPrint starts a file that is on the printer. Every field is sent,
// the slots as an empty list when there are none, as the printer's own page
// does: starts sent with fields left out were accepted and never began
// (2026-12-09).
type StartPrint struct {
	Path         string `json:"Filename"`
	StartLayer   int    `json:"StartLayer"`
	BedLeveling  Flag   `json:"Calibration_switch"`
	PlatformType int    `json:"PrintPlatformType"`
	TimeLapse    Flag   `json:"Tlp_Switch"`
	// Slots says which tray of the feeder prints each colour of the file.
	// Without it the printer uses the loaded filament.
	Slots []Slot `json:"slot_map"`
}

func (start StartPrint) MarshalJSON() ([]byte, error) {
	type plain StartPrint
	if start.Slots == nil {
		start.Slots = []Slot{}
	}
	return json.Marshal(plain(start))
}

type Slot struct {
	ColorIndex int `json:"t"`
	FeederID   int `json:"canvas_id"`
	TrayID     int `json:"tray_id"`
}

// InDirectory names a directory (list files) or a file (file details).
type InDirectory struct {
	Path string `json:"Url"`
}

type DeleteFiles struct {
	Paths []string `json:"FileList"`
}

type RenameFile struct {
	From string `json:"SrcPath"`
	To   string `json:"TargetPath"`
}

// TaskIDs names history tasks, to read (task details) or delete them.
type TaskIDs struct {
	IDs []string `json:"Id"`
}

type VideoStream struct {
	Enable Flag `json:"Enable"`
}

// MoveAxis moves one axis by a distance in millimetres; negative is toward
// the axis's origin.
type MoveAxis struct {
	Axis string  `json:"Axis"`
	Step float64 `json:"Step"`
}

// HomeAxis homes the axes named, such as "XYZ" or "Z".
type HomeAxis struct {
	Axes string `json:"Axis"`
}

// SetStatus changes what its fields name and leaves the rest. The fans go
// together: the printer takes all three speeds at once.
type SetStatus struct {
	NozzleTarget *float64   `json:"TempTargetNozzle,omitempty"`
	BedTarget    *float64   `json:"TempTargetHotbed,omitempty"`
	Fans         *FanSpeeds `json:"TargetFanSpeed,omitempty"`
	Light        *Light     `json:"LightStatus,omitempty"`
	SpeedPercent *int       `json:"PrintSpeedPct,omitempty"`
}

// PowerLossAction answers the printer's question after a power loss:
// resume the interrupted print, or drop it.
type PowerLossAction struct {
	Resume Flag `json:"action"`
}
