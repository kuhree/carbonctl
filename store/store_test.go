package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

var (
	ctx   = context.Background()
	epoch = time.Unix(1797100000, 0).UTC()
)

func jobEvent(kind printer.EventKind, taskID string, layer int) printer.Event {
	return printer.Event{Kind: kind, At: epoch, Job: &printer.Job{TaskID: taskID, StartedAt: epoch, CurrentLayer: layer}}
}

func phaseEvent(from, to printer.Phase) printer.Event {
	return printer.Event{Kind: printer.EventPhaseChanged, At: epoch, From: from, To: to}
}

// Every Store passes this, whatever it keeps its records in.
func testStore(t *testing.T, open func(t *testing.T) Store) {
	t.Run("records come back numbered, in order and unchanged", func(t *testing.T) {
		store := open(t)
		events := []printer.Event{phaseEvent(printer.PhaseIdle, printer.PhasePreparing), jobEvent(printer.EventJobStarted, "a", 0)}
		added, err := store.Append(ctx, events)
		if err != nil || len(added) != 2 || added[0].Sequence != 1 || added[1].Sequence != 2 {
			t.Fatalf("got %+v, %v", added, err)
		}
		more, err := store.Append(ctx, []printer.Event{jobEvent(printer.EventLayerChanged, "a", 1)})
		if err != nil || more[0].Sequence != 3 {
			t.Fatalf("got %+v, %v", more, err)
		}
		records, err := store.Records(ctx, Query{})
		if err != nil || !reflect.DeepEqual(records, append(added, more...)) {
			t.Fatalf("got %+v, %v", records, err)
		}
	})
	t.Run("a query narrows by sequence, task and limit", func(t *testing.T) {
		store := open(t)
		_, err := store.Append(ctx, []printer.Event{
			jobEvent(printer.EventJobStarted, "a", 0), phaseEvent(printer.PhaseIdle, printer.PhasePrinting),
			jobEvent(printer.EventJobStarted, "b", 0), jobEvent(printer.EventLayerChanged, "a", 1),
		})
		if err != nil {
			t.Fatal(err)
		}
		sequences := func(query Query) []int64 {
			records, err := store.Records(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			result := []int64{}
			for _, record := range records {
				result = append(result, record.Sequence)
			}
			return result
		}
		for _, test := range []struct {
			query Query
			want  []int64
		}{
			{Query{After: 2}, []int64{3, 4}},
			{Query{TaskID: "a"}, []int64{1, 4}},
			{Query{Limit: 2}, []int64{1, 2}},
			{Query{Limit: 2, Newest: true}, []int64{3, 4}},
			{Query{After: 9}, []int64{}},
		} {
			if got := sequences(test.query); !reflect.DeepEqual(got, test.want) {
				t.Errorf("%+v: got %v, want %v", test.query, got, test.want)
			}
		}
	})
	t.Run("a closed store refuses", func(t *testing.T) {
		store := open(t)
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Append(ctx, []printer.Event{phaseEvent("a", "b")}); !errors.Is(err, ErrClosed) {
			t.Fatalf("got %v", err)
		}
		if _, err := store.Records(ctx, Query{}); !errors.Is(err, ErrClosed) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestMemory(t *testing.T) {
	testStore(t, func(*testing.T) Store { return NewMemory() })
}

func TestFile(t *testing.T) {
	testStore(t, func(t *testing.T) Store {
		store, err := OpenFile(filepath.Join(t.TempDir(), "state", "events.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	})
}

func TestFileCarriesOnAfterReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	first, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Append(ctx, []printer.Event{jobEvent(printer.EventJobStarted, "a", 0)}); err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	second, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	added, err := second.Append(ctx, []printer.Event{jobEvent(printer.EventLayerChanged, "a", 1)})
	if err != nil || added[0].Sequence != 2 {
		t.Fatalf("got %+v, %v", added, err)
	}
	records, _ := second.Records(ctx, Query{})
	if len(records) != 2 {
		t.Fatalf("got %+v", records)
	}
}

func TestFileSurvivesACutWriteAndADamagedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	store, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, []printer.Event{jobEvent(printer.EventJobStarted, "a", 0), jobEvent(printer.EventLayerChanged, "a", 1)}); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	content, _ := os.ReadFile(path)
	damaged := append([]byte("this line is not a record\n"), content...)
	damaged = append(damaged, []byte(`{"sequence":3,"event":{"kind":"job-en`)...)
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Damaged() != 2 {
		t.Fatalf("counted %d damaged lines", reopened.Damaged())
	}
	added, err := reopened.Append(ctx, []printer.Event{jobEvent(printer.EventJobEnded, "a", 1)})
	if err != nil || added[0].Sequence != 3 {
		t.Fatalf("got %+v, %v", added, err)
	}
	records, err := reopened.Records(ctx, Query{})
	if err != nil || len(records) != 3 || records[2].Event.Kind != printer.EventJobEnded {
		t.Fatalf("got %+v, %v", records, err)
	}
}

func TestFileSetsAFullLogAsideAndKeepsCounting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	store, err := openFile(path, 300)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for index := range 12 {
		if _, err := store.Append(ctx, []printer.Event{jobEvent(printer.EventLayerChanged, "a", index)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("no older generation: %v", err)
	}
	records, err := store.Records(ctx, Query{})
	if err != nil || len(records) == 0 || records[len(records)-1].Sequence != 12 {
		t.Fatalf("got %d records, %v", len(records), err)
	}
	for index := 1; index < len(records); index++ {
		if records[index].Sequence != records[index-1].Sequence+1 {
			t.Fatalf("sequences jump: %+v", records)
		}
	}
}

func TestJobsAreDerivedFromTheRecords(t *testing.T) {
	memory := NewMemory()
	ended := jobEvent(printer.EventJobEnded, "a", 3)
	ended.Job.Outcome = printer.OutcomeComplete
	_, _ = memory.Append(ctx, []printer.Event{
		jobEvent(printer.EventJobStarted, "a", 0), phaseEvent(printer.PhasePreparing, printer.PhasePrinting),
		jobEvent(printer.EventLayerChanged, "a", 1), ended, jobEvent(printer.EventJobStarted, "b", 0),
	})
	records, _ := memory.Records(ctx, Query{})
	jobs := Jobs(records)
	if len(jobs) != 2 || jobs[0].TaskID != "a" || jobs[0].Outcome != printer.OutcomeComplete || jobs[0].CurrentLayer != 3 ||
		jobs[1].TaskID != "b" || !jobs[1].Active() {
		t.Fatalf("got %+v", jobs)
	}
}

func FuzzDecodeLine(f *testing.F) {
	line, _ := EncodeLine(Record{Sequence: 1, Event: jobEvent(printer.EventJobStarted, "a", 0)})
	f.Add(line)
	f.Add([]byte(`{"sequence":0}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		record, err := DecodeLine(line)
		if err != nil {
			return
		}
		again, err := EncodeLine(record)
		if err != nil {
			t.Fatal(err)
		}
		twice, err := DecodeLine(again)
		if err != nil || !reflect.DeepEqual(twice, record) {
			t.Fatalf("%s decoded to %+v then %+v (%v)", line, record, twice, fmt.Sprint(err))
		}
	})
}

func TestTheJobUnderwayIsListedAsItStandsNow(t *testing.T) {
	ended := printer.Job{TaskID: "a", Outcome: printer.OutcomeComplete, Progress: 100}
	recorded := printer.Job{TaskID: "b", CurrentLayer: 1}
	live := printer.Job{TaskID: "b", CurrentLayer: 1, Progress: 6}
	jobs := []printer.Job{ended, recorded}

	if got := WithLiveJob(jobs, live); got[0] != ended || got[1] != live || jobs[1] != recorded {
		t.Fatalf("the live job did not replace its entry alone: %+v, given %+v", got, jobs)
	}
	if got := WithLiveJob(jobs, printer.Job{TaskID: "c", Progress: 1}); len(got) != 2 || got[1] != recorded {
		t.Fatalf("a job the records do not hold was listed: %+v", got)
	}
	if got := WithLiveJob([]printer.Job{ended}, printer.Job{TaskID: "a", Progress: 50}); got[0] != ended {
		t.Fatalf("an ended job was overwritten: %+v", got)
	}
	if got := WithLiveJob(jobs, printer.Job{}); got[1] != recorded {
		t.Fatalf("no live job changed the list: %+v", got)
	}
}
