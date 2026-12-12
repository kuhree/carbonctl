package sdcp

import (
	"fmt"
	"strconv"
	"strings"
)

type MachineState int

const (
	MachineIdle         MachineState = 0
	MachinePrinting     MachineState = 1
	MachineFileTransfer MachineState = 2
	MachineCalibrating  MachineState = 3
	MachineTesting      MachineState = 4
)

// PrintStatus is PrintInfo.Status. Values 11 to 26 are the Centauri Carbon's own,
// as Elegoo's elegoo-link lists them; a value outside the list is kept as sent.
type PrintStatus int

const (
	PrintIdle         PrintStatus = 0
	PrintHoming       PrintStatus = 1
	PrintPausing      PrintStatus = 5
	PrintPaused       PrintStatus = 6
	PrintStopping     PrintStatus = 7
	PrintStopped      PrintStatus = 8
	PrintComplete     PrintStatus = 9
	PrintFileChecking PrintStatus = 10
)

type Status struct {
	MachineStates      []MachineState `json:"CurrentStatus"`
	Print              PrintInfo      `json:"PrintInfo"`
	NozzleTemperature  float64        `json:"TempOfNozzle"`
	NozzleTarget       float64        `json:"TempTargetNozzle"`
	BedTemperature     float64        `json:"TempOfHotbed"`
	BedTarget          float64        `json:"TempTargetHotbed"`
	ChamberTemperature float64        `json:"TempOfBox"`
	ChamberTarget      float64        `json:"TempTargetBox"`
	Position           Position       `json:"CurrenCoord"`
	Fans               FanSpeeds      `json:"CurrentFanSpeed"`
	Light              Light          `json:"LightStatus"`
	ZOffset            float64        `json:"ZOffset"`
	FeederConnected    Flag           `json:"AmsConnectStatus"`
	TimeLapse          Flag           `json:"TimeLapseStatus"`
	PlatformType       int            `json:"PlatFormType"`
}

type PrintInfo struct {
	Status       PrintStatus `json:"Status"`
	TaskID       string      `json:"TaskId"`
	Filename     string      `json:"Filename"`
	CurrentLayer int         `json:"CurrentLayer"`
	TotalLayers  int         `json:"TotalLayer"`
	// ElapsedSeconds has a fraction while a print runs (seen 2026-12-12).
	ElapsedSeconds float64 `json:"CurrentTicks"`
	TotalSeconds   float64 `json:"TotalTicks"`
	Progress       float64 `json:"Progress"`
	SpeedPercent   int     `json:"PrintSpeedPct"`
	ErrorNumber    int     `json:"ErrorNumber"`
}

type FanSpeeds struct {
	Model     int `json:"ModelFan"`
	Auxiliary int `json:"AuxiliaryFan"`
	Chamber   int `json:"BoxFan"`
}

type Light struct {
	On  Flag   `json:"SecondLight"`
	RGB [3]int `json:"RgbLight"`
}

// Flag is a boolean the printer sends as 0 or 1.
type Flag bool

func (flag *Flag) UnmarshalJSON(payload []byte) error {
	switch string(payload) {
	case "0", "false", "null":
		*flag = false
	case "1", "true":
		*flag = true
	default:
		return fmt.Errorf("sdcp: flag is %s, not 0 or 1", payload)
	}
	return nil
}

func (flag Flag) MarshalJSON() ([]byte, error) {
	if flag {
		return []byte("1"), nil
	}
	return []byte("0"), nil
}

// Position is the toolhead in millimetres, sent as the text "x,y,z".
type Position struct {
	X, Y, Z float64
}

func (position *Position) UnmarshalJSON(payload []byte) error {
	text, err := strconv.Unquote(string(payload))
	if err != nil {
		return fmt.Errorf("sdcp: position is %s, not text", payload)
	}
	parts := strings.Split(text, ",")
	if len(parts) != 3 {
		return fmt.Errorf("sdcp: position %q does not have three parts", text)
	}
	var values [3]float64
	for index, part := range parts {
		values[index], err = strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return fmt.Errorf("sdcp: position %q: %w", text, err)
		}
	}
	*position = Position{X: values[0], Y: values[1], Z: values[2]}
	return nil
}

func (position Position) MarshalJSON() ([]byte, error) {
	format := func(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
	return []byte(`"` + format(position.X) + "," + format(position.Y) + "," + format(position.Z) + `"`), nil
}

const (
	MachineLeveling     MachineState = 5
	MachineInputShaping MachineState = 6
	MachineStopping     MachineState = 7
	MachineStopped      MachineState = 8
	MachineHoming       MachineState = 9
	MachineFeeding      MachineState = 10
	MachineTuning       MachineState = 11
	MachineRecovering   MachineState = 12
)

const (
	PrintChecking         PrintStatus = 11
	PrintResuming         PrintStatus = 12
	PrintPrinting         PrintStatus = 13
	PrintError            PrintStatus = 14
	PrintLeveling         PrintStatus = 15
	PrintPreheating       PrintStatus = 16
	PrintResonanceTesting PrintStatus = 17
	PrintStarted          PrintStatus = 18
	PrintLeveled          PrintStatus = 19
	PrintPreheated        PrintStatus = 20
	PrintHomed            PrintStatus = 21
	PrintResonanceTested  PrintStatus = 22
	PrintFeeding          PrintStatus = 23
	PrintUnloading        PrintStatus = 24
	PrintUnloadFailed     PrintStatus = 25
	PrintUnloadPaused     PrintStatus = 26
)
