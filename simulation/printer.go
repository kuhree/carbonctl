// Package simulation is a model of the printer for tests: it answers the
// print commands and moves through a print one Tick at a time. It has no
// clock, no randomness and no input or output, so a test that drives it is
// the same on every run.
package simulation

import (
	"bytes"
	"fmt"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// Fault is a way the real printer has been seen to misbehave.
type Fault int

const (
	// FaultRefuseNextStart answers the next start with "file not found" and
	// accepts the one after, as seen twice on 2026-12-05.
	FaultRefuseNextStart Fault = iota + 1
	// FaultHangAfterStart accepts a start, reports the machine as printing
	// and never loads the job (2026-12-09 and 2026-12-22). Even a stop on
	// the screen left this status unchanged on 2026-12-22.
	FaultHangAfterStart
	// FaultLateTask shows a started job's status at once and its task and
	// filename only when preparation is over, as seen on 2026-12-12 (50
	// seconds) and on 2026-12-14 (7.5 minutes, with bed leveling).
	FaultLateTask
	// FaultPreheatedAfterLastLayer reports "preheated" between the last
	// layer and "complete", as seen on 2026-12-14 (96 seconds).
	FaultPreheatedAfterLastLayer
	// FaultStuckControl accepts a control without a status change, like
	// the stuck Preparing display after the screen stop on December 22.
	FaultStuckControl
	// FaultUnloadError shows error 11 after a CANVAS unload (December 14).
	FaultUnloadError
	FaultEmptyFeeder
	// FaultRefuseEveryStart answers every start with "file not found".
	FaultRefuseEveryStart
)

var preparation = []sdcp.PrintStatus{
	sdcp.PrintFileChecking, sdcp.PrintHoming, sdcp.PrintPreheating, sdcp.PrintLeveling,
}

type Printer struct {
	status          sdcp.Status
	files           map[string]file
	faults          map[Fault]bool
	tasksStarted    int
	preparationStep int
	hung            bool
	lateTask        sdcp.PrintInfo
	videoEnabled    bool
	history         []sdcp.Task
	uploads         map[string]*bytes.Buffer

	// VideoAddress is what the printer names as its camera's address.
	VideoAddress string
	// Now is when an uploaded file is created; nil is one fixed time.
	Now func() time.Time
}

// New is an idle printer holding the files given, each with its layer count.
func New(files map[string]int) *Printer {
	printer := &Printer{files: map[string]file{}, faults: map[Fault]bool{}}
	for name, layers := range files {
		printer.files[name] = file{layers: layers, createdAt: printer.now()}
	}
	printer.status.MachineStates = []sdcp.MachineState{sdcp.MachineIdle}
	printer.status.Print.SpeedPercent = 100
	return printer
}

func (printer *Printer) Inject(fault Fault) {
	printer.faults[fault] = true
	if fault == FaultUnloadError {
		printer.status.Print.ErrorNumber = 11
	}
}

func (printer *Printer) Status() sdcp.Status {
	status := printer.status
	status.MachineStates = append([]sdcp.MachineState(nil), printer.status.MachineStates...)
	return status
}

// Send answers one of the print commands as the printer would.
func (printer *Printer) Send(command sdcp.Command, filename string) sdcp.Acknowledgement {
	if printer.faults[FaultStuckControl] && command != sdcp.CommandStartPrint {
		return sdcp.Accepted
	}
	print := &printer.status.Print
	switch command {
	case sdcp.CommandStartPrint:
		return printer.start(filename)
	case sdcp.CommandPausePrint:
		if print.Status != sdcp.PrintPrinting {
			return 1
		}
		print.Status = sdcp.PrintPausing
	case sdcp.CommandResumePrint:
		if print.Status != sdcp.PrintPaused {
			return 1
		}
		print.Status = sdcp.PrintResuming
	case sdcp.CommandStopPrint:
		if !printer.jobUnderway() {
			return 1
		}
		print.Status = sdcp.PrintStopping
	default:
		panic("simulation: Send does not model " + command.Name())
	}
	return sdcp.Accepted
}

func (printer *Printer) start(filename string) sdcp.Acknowledgement {
	if printer.jobUnderway() || printer.hung {
		return 1
	}
	stored, found := printer.files[filename]
	if !found {
		return 2
	}
	if printer.faults[FaultRefuseEveryStart] {
		return 2
	}
	if printer.faults[FaultRefuseNextStart] {
		delete(printer.faults, FaultRefuseNextStart)
		return 2
	}
	printer.status.MachineStates = []sdcp.MachineState{sdcp.MachinePrinting}
	if printer.faults[FaultHangAfterStart] {
		printer.hung = true
		printer.status.Print = sdcp.PrintInfo{SpeedPercent: 100}
		return sdcp.Accepted
	}
	printer.tasksStarted++
	printer.preparationStep = 0
	printer.status.Print = sdcp.PrintInfo{
		Status:       preparation[0],
		TaskID:       fmt.Sprintf("task-%d", printer.tasksStarted),
		Filename:     filename,
		TotalLayers:  stored.layers,
		SpeedPercent: 100,
	}
	if printer.faults[FaultLateTask] {
		printer.lateTask = printer.status.Print
		printer.status.Print.TaskID, printer.status.Print.Filename, printer.status.Print.TotalLayers = "", "", 0
	}
	return sdcp.Accepted
}

// Tick moves the printer one step: through preparation, one layer of a
// print, or to the end of a pause, a resume or a stop.
func (printer *Printer) Tick() {
	print := &printer.status.Print
	switch print.Status {
	case sdcp.PrintFileChecking, sdcp.PrintHoming, sdcp.PrintPreheating, sdcp.PrintLeveling:
		printer.preparationStep++
		if printer.preparationStep < len(preparation) {
			print.Status = preparation[printer.preparationStep]
		} else {
			print.Status = sdcp.PrintPrinting
			if printer.lateTask.TaskID != "" {
				print.TaskID, print.Filename, print.TotalLayers = printer.lateTask.TaskID, printer.lateTask.Filename, printer.lateTask.TotalLayers
				printer.lateTask = sdcp.PrintInfo{}
			}
		}
	case sdcp.PrintPrinting:
		print.CurrentLayer++
		print.ElapsedSeconds += 30
		print.Progress = float64(100 * print.CurrentLayer / print.TotalLayers)
		switch {
		case print.CurrentLayer < print.TotalLayers:
		case printer.faults[FaultPreheatedAfterLastLayer]:
			print.Status = sdcp.PrintPreheated
		default:
			printer.end(sdcp.PrintComplete)
		}
	case sdcp.PrintPreheated:
		printer.end(sdcp.PrintComplete)
	case sdcp.PrintPausing:
		print.Status = sdcp.PrintPaused
	case sdcp.PrintResuming:
		print.Status = sdcp.PrintPrinting
	case sdcp.PrintStopping:
		printer.end(sdcp.PrintStopped)
	}
}

func (printer *Printer) end(status sdcp.PrintStatus) {
	printer.record(status)
	printer.status.Print.Status = status
	printer.status.MachineStates = []sdcp.MachineState{sdcp.MachineIdle}
}

func (printer *Printer) jobUnderway() bool {
	switch printer.status.Print.Status {
	case sdcp.PrintIdle, sdcp.PrintStopped, sdcp.PrintComplete:
		return false
	}
	return true
}
