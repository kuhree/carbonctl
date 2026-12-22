package main

import (
	"strings"
	"testing"

	"git.kuhree.com/kuhree.com/carbonctl/client"
)

func TestWaitStep(t *testing.T) {
	cases := []struct {
		name          string
		event         client.StreamEvent
		hasSeenStatus bool
		withLayers    bool
		line          string
		isDone        bool
		isError       bool
	}{
		{name: "a hung start ends the wait with an instruction", event: client.StreamEvent{Name: "status", Data: `{"phase":"preparing","is_connected":true,"preparation_stalled":true}`}, hasSeenStatus: true, line: `"kind":"hung"`, isDone: true},
		{name: "the first status with no job ends the wait",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"idle","is_connected":true}`}, line: `"kind":"waiting"`, isDone: true},
		{name: "the first status with a job underway goes on",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"printing","is_connected":true,"job":{"task_id":"task-1","filename":"a.gcode","outcome":""}}`}, line: `"phase":"printing"`},
		{name: "a server that has not heard from the printer goes on",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"unknown","is_connected":false}`}, line: `"is_connected":false`},
		{name: "a later status with nothing underway ends the wait and prints nothing",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"idle","is_connected":true}`}, hasSeenStatus: true, isDone: true},
		{name: "a later status of a job prints nothing",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"printing","is_connected":true}`}, hasSeenStatus: true},
		{name: "a job the printer has not named yet is underway",
			event: client.StreamEvent{Name: "status", Data: `{"phase":"preparing","is_connected":true}`}, line: `"phase":"preparing"`},
		{name: "a layer is left out",
			event: client.StreamEvent{Name: "record", Data: `{"event":{"kind":"layer-changed"}}`}, hasSeenStatus: true},
		{name: "a layer is printed when asked for",
			event: client.StreamEvent{Name: "record", Data: `{"event":{"kind":"layer-changed"}}`}, hasSeenStatus: true, withLayers: true, line: `"kind":"layer-changed"`},
		{name: "a phase change is printed",
			event: client.StreamEvent{Name: "record", Data: `{"event":{"kind":"phase-changed"}}`}, hasSeenStatus: true, line: `"kind":"phase-changed"`},
		{name: "the end of the job ends the wait",
			event: client.StreamEvent{Name: "record", Data: `{"event":{"kind":"job-ended"}}`}, hasSeenStatus: true, line: `"kind":"job-ended"`, isDone: true},
		{name: "a heartbeat is nothing", event: client.StreamEvent{}},
		{name: "a status that is not JSON is an error", event: client.StreamEvent{Name: "status", Data: `{`}, isError: true},
		{name: "a record that is not JSON is an error", event: client.StreamEvent{Name: "record", Data: `{`}, isError: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			progress, err := waitStep(test.event, test.hasSeenStatus, test.withLayers)
			if (err != nil) != test.isError {
				t.Fatalf("the error is %v", err)
			}
			if progress.isDone != test.isDone || (test.line == "") != (progress.line == "") || !strings.Contains(progress.line, test.line) {
				t.Fatalf("got %+v", progress)
			}
		})
	}
}
