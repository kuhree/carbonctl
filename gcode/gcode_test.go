package gcode

import (
	"slices"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

var epoch = time.Unix(1797100000, 0).UTC()

func hours(count int) time.Time { return epoch.Add(time.Duration(count) * time.Hour) }

func TestChooseTheCopyThatIsTheFileWanted(t *testing.T) {
	first := Copy{Name: "a.gcode", Bytes: 10, MD5: "first", Since: hours(0)}
	second := Copy{Name: "a.gcode", Bytes: 20, MD5: "second", Since: hours(5)}
	returned := Copy{Name: "a.gcode", Bytes: 10, MD5: "returned", Since: hours(0), Again: []time.Time{hours(10)}}
	other := Copy{Name: "b.gcode", Bytes: 10, MD5: "other", Since: hours(0)}
	all := []Copy{first, second, other}
	listed := func(size int64, created time.Time) *Listed { return &Listed{Bytes: size, CreatedAt: created} }
	cases := []struct {
		name    string
		copies  []Copy
		listed  *Listed
		at      time.Time
		verdict Verdict
		md5     string
	}{
		{"the printer's file is kept", all, listed(20, hours(5)), noTime, Kept, "second"},
		{"within the clocks' slack", all, listed(20, hours(5).Add(-ClockSlack)), noTime, Kept, "second"},
		{"beyond the slack", all, listed(20, hours(5).Add(-ClockSlack-time.Second)), noTime, ReadFromPrinter, ""},
		{"the size differs", all, listed(21, hours(5)), noTime, ReadFromPrinter, ""},
		{"nothing is kept", nil, listed(20, hours(5)), noTime, ReadFromPrinter, ""},
		{"the printer's file is older than at", all, listed(20, hours(5)), hours(6), Kept, "second"},
		{"the printer's file is newer than at", all, listed(20, hours(5)), hours(1), Kept, "first"},
		{"at just before a copy, within slack", all, nil, hours(5).Add(-ClockSlack), Kept, "second"},
		{"no entry, now", all, nil, noTime, Kept, "second"},
		{"no entry, before every copy", all, nil, hours(-1), NotKept, ""},
		{"no entry and nothing kept", []Copy{other}, nil, noTime, NotKept, ""},
		{"content that came back is the printer's file", []Copy{returned, second}, listed(10, hours(10)), noTime, Kept, "returned"},
		{"content that came back is the newest", []Copy{returned, second}, nil, noTime, Kept, "returned"},
		{"between the two times of content that came back", []Copy{returned, second}, nil, hours(7), Kept, "second"},
	}
	for _, test := range cases {
		got, verdict := Choose(test.copies, "a.gcode", test.listed, test.at)
		if verdict != test.verdict || got.MD5 != test.md5 {
			t.Errorf("%s: got %v %q, want %v %q", test.name, verdict, got.MD5, test.verdict, test.md5)
		}
	}
}

func TestDropTheExpiredThenTheOldestAndNeverTheOneJustAdded(t *testing.T) {
	now := hours(0)
	kept := func(age time.Duration, size int64) Copy { return Copy{KeptAt: now.Add(-age), StoredBytes: size} }
	const half = TotalMaximumBytes / 2
	cases := []struct {
		name      string
		copies    map[string]Copy
		justAdded string
		want      []string
	}{
		{"all fit", map[string]Copy{"a": kept(time.Hour, half), "b": kept(0, half)}, "b", []string{}},
		{"the oldest goes", map[string]Copy{"a": kept(2*time.Hour, half), "b": kept(time.Hour, half), "c": kept(0, 1)}, "c", []string{"a"}},
		{"expired", map[string]Copy{"a": kept(AgeMaximum+time.Second, 1), "b": kept(AgeMaximum, 1)}, "", []string{"a"}},
		{"the one just added stays", map[string]Copy{"a": kept(2*time.Hour, half), "b": kept(time.Hour, half+1)}, "a", []string{"b"}},
	}
	for _, test := range cases {
		if got := Drop(test.copies, test.justAdded, now); !slices.Equal(got, test.want) {
			t.Errorf("%s: dropped %v, want %v", test.name, got, test.want)
		}
	}
}

func TestOneCopyRemembersABoundedNumberOfTimes(t *testing.T) {
	kept := Copy{Since: hours(0)}
	for count := 1; count <= TimesMaximum+5; count++ {
		kept = merge(kept, Copy{Since: hours(count)})
	}
	if !kept.Since.Equal(hours(0)) || len(kept.Again) != TimesMaximum || !kept.Again[TimesMaximum-1].Equal(hours(TimesMaximum+5)) {
		t.Fatalf("got %v and %d later times", kept.Since, len(kept.Again))
	}
}

func TestOnlyFilesOfThePrintersStorageAreNamed(t *testing.T) {
	good := map[string]string{"/local/a.gcode": "a.gcode", "a.gcode": "a.gcode", "/local/folder/a b.gcode": "folder/a b.gcode", "/local/a..b": "a..b"}
	for filePath, want := range good {
		if name, ok := NameOf(filePath); !ok || name != want {
			t.Errorf("%q is named %q %v", filePath, name, ok)
		}
	}
	for _, filePath := range []string{"", ".", "..", "/local/", "/local", "/usb/a.gcode", "/local/../etc", "/local/a/../../b", "/local//a", "local/a", `/local/a\b`, "/local/a\x00"} {
		if name, ok := NameOf(filePath); ok {
			t.Errorf("%q was taken as %q", filePath, name)
		}
	}
	if !IsGCode("a.GCode") || IsGCode("a.gcode.3mf") || IsGCode("gcode") {
		t.Error("IsGCode")
	}
}

func TestFollowWaitsForAFilenameThatComesLate(t *testing.T) {
	started := func(job printer.Job) []store.Record {
		return []store.Record{{Event: printer.Event{Kind: printer.EventJobStarted, Job: &job}}}
	}
	named := printer.Job{TaskID: "1", Filename: "a.gcode"}
	unnamed := printer.Job{TaskID: "1"}
	cases := []struct {
		name           string
		waiting        string
		records        []store.Record
		job            printer.Job
		next, filename string
	}{
		{"named at once", "", started(named), named, "", "a.gcode"},
		{"started unnamed", "", started(unnamed), unnamed, "1", ""},
		{"still unnamed", "1", nil, unnamed, "1", ""},
		{"named later", "1", nil, named, "", "a.gcode"},
		{"another job took its place", "1", nil, printer.Job{TaskID: "2", Filename: "b.gcode"}, "", ""},
		{"an update of a job already kept", "", nil, named, "", ""},
	}
	for _, test := range cases {
		next, filename := Follow(test.waiting, test.records, test.job)
		if next != test.next || filename != test.filename {
			t.Errorf("%s: got %q %q", test.name, next, filename)
		}
	}
}
