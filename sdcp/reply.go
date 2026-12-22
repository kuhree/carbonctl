package sdcp

import (
	"encoding/json"
	"fmt"
)

// Acknowledgement is the printer's verdict on a request. Zero is success;
// what another value means depends on the command.
type Acknowledgement int

const Accepted Acknowledgement = 0

var startPrintRefusals = map[Acknowledgement]string{
	1: "the printer is busy",
	2: "the file was not found",
	3: "the file's MD5 check failed",
	4: "the file could not be read",
	5: "the file's resolution does not match",
	6: "the file's format is unknown",
	7: "the file is for another machine model",
}

var videoStreamRefusals = map[Acknowledgement]string{
	1: "the limit of open video streams is reached",
	2: "the printer has no camera",
	3: "the printer gave no reason",
}

// Refusal says why the printer refused a command, in words where the
// protocol defines them.
func Refusal(command Command, acknowledgement Acknowledgement) string {
	var reasons map[Acknowledgement]string
	switch command {
	case CommandStartPrint:
		reasons = startPrintRefusals
	case CommandVideoStream:
		reasons = videoStreamRefusals
	}
	if reason, ok := reasons[acknowledgement]; ok {
		return reason
	}
	return fmt.Sprintf("the printer answered %d", acknowledgement)
}

type FileKind int

const (
	KindFolder FileKind = 0
	KindFile   FileKind = 1
)

type File struct {
	MD5         string   `json:"MD5,omitempty"`
	Path        string   `json:"name"`
	Kind        FileKind `json:"type"`
	CreatedAt   int64    `json:"CreateTime"`
	Bytes       int64    `json:"FileSize"`
	TotalLayers int      `json:"TotalLayers"`
}

type TaskStatus int

const (
	TaskOther     TaskStatus = 0
	TaskCompleted TaskStatus = 1
	TaskFailed    TaskStatus = 2
	TaskStopped   TaskStatus = 3
)

// TimeLapseRecorded is the TimeLapseVideoStatus of a task that has a video.
const TimeLapseRecorded = 1

type Task struct {
	ID            string     `json:"TaskId"`
	FilePath      string     `json:"TaskName"`
	FileMD5       string     `json:"MD5"`
	BeganAt       int64      `json:"BeginTime"`
	EndedAt       int64      `json:"EndTime"`
	Status        TaskStatus `json:"TaskStatus"`
	ErrorReason   int        `json:"ErrorStatusReason"`
	PrintedLayers int        `json:"AlreadyPrintLayer"`
	// TimeLapseStatus is TimeLapseRecorded when the task has a video, as the printer's own
	// page reads it; 4 was seen on tasks without one (2026-12-12).
	TimeLapseStatus int    `json:"TimeLapseVideoStatus"`
	TimeLapsePath   string `json:"TimeLapseVideoUrl"`
	Slice           struct {
		TotalLayers int `json:"total_layer_numbers"`
	} `json:"SliceInformation"`
}

func (response Response) Files() ([]File, error) {
	var data struct {
		Files []File `json:"FileList"`
	}
	return data.Files, response.decode(CommandListFiles, &data)
}

func (response Response) HistoryTaskIDs() ([]string, error) {
	var data struct {
		TaskIDs []string `json:"HistoryData"`
	}
	return data.TaskIDs, response.decode(CommandListHistory, &data)
}

func (response Response) Tasks() ([]Task, error) {
	var data struct {
		Tasks []Task `json:"HistoryDetailList"`
	}
	return data.Tasks, response.decode(CommandTaskDetails, &data)
}

func (response Response) VideoURL() (string, error) {
	var data struct {
		URL string `json:"VideoUrl"`
	}
	return data.URL, response.decode(CommandVideoStream, &data)
}

func (response Response) decode(command Command, target any) error {
	if response.Command != command {
		return fmt.Errorf("sdcp: the response answers %s, not %s", response.Command.Name(), command.Name())
	}
	if response.Acknowledgement != Accepted {
		return fmt.Errorf("sdcp: %s refused: %s", command.Name(), Refusal(command, response.Acknowledgement))
	}
	return json.Unmarshal(response.Data, target)
}

// TrayStatus is a feeder tray's status. The printer's own page does not show
// the feeder, so the values are as seen on 2026-12-14: 0 on trays not printed
// from, 1 on the loaded tray while idle, 2 on it during and after a print.
type TrayStatus int

const (
	TrayNotLoaded TrayStatus = 0
	TrayLoaded    TrayStatus = 1
	TrayInUse     TrayStatus = 2
)

// NoActiveTray is Materials.ActiveTrayID when no tray feeds the nozzle.
const NoActiveTray = -1

type Tray struct {
	ID                       int        `json:"tray_id"`
	Status                   TrayStatus `json:"status"`
	FilamentType             string     `json:"filament_type"`
	FilamentName             string     `json:"filament_name"`
	Brand                    string     `json:"brand"`
	Color                    string     `json:"filament_color"`
	NozzleMinimumTemperature float64    `json:"min_nozzle_temp"`
	NozzleMaximumTemperature float64    `json:"max_nozzle_temp"`
}

// Feeder is one CANVAS unit.
type Feeder struct {
	ID        int    `json:"canvas_id"`
	Connected Flag   `json:"connected"`
	Trays     []Tray `json:"tray_list"`
}

type Materials struct {
	ActiveFeederID int      `json:"active_canvas_id"`
	ActiveTrayID   int      `json:"active_tray_id"`
	AutoRefill     Flag     `json:"auto_refill"`
	Feeders        []Feeder `json:"canvas_list"`
}

func (response Response) Materials() (Materials, error) {
	var materials Materials
	return materials, response.decode(CommandMaterials, &materials)
}
