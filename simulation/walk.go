package simulation

import (
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

type Toolpath = toolpath.Toolpath
type Moment = toolpath.Moment

func PlanToolpath(text []byte) Toolpath { return toolpath.Plan(text) }

// Show puts a printing printer where the moment says, and ends the print when
// the file is done.
func (printer *Printer) Show(moment Moment) {
	if printer.status.Print.Status != sdcp.PrintPrinting {
		return
	}
	print := &printer.status.Print
	printer.status.Position = moment.Position
	print.CurrentLayer = moment.Layer
	print.ElapsedSeconds, print.TotalSeconds = moment.ElapsedSeconds, moment.TotalSeconds
	print.Progress = moment.Progress
	if moment.IsDone {
		printer.end(sdcp.PrintComplete)
	}
}
