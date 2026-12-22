package printer

import (
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

func clock(value string) time.Time {
	at, err := time.Parse(time.TimeOnly, value)
	if err != nil {
		panic(err)
	}
	return at
}

// The Home of 2026-12-22: sent 20:00:31, nozzle off at 20:01:05, 120 °C and
// falling at 20:01:39, position still 0,0,0 at 20:21.
func TestTheHomeThatNeverMoved(t *testing.T) {
	home := Home{StartedAt: clock("20:00:31")}
	home = home.Observe(clock("20:01:39"), sdcp.Status{NozzleTemperature: 120})
	if home.Next(clock("20:03:30")) != HomeWait || home.Next(clock("20:03:31")) != HomeStalled {
		t.Fatal("not stalled at 3 minutes")
	}
	if !home.NeedsRelease(clock("20:01:39")) {
		t.Fatal("a Home with its nozzle off needs its release")
	}
	home.ReleasedAt = clock("20:19:26")
	if home.NeedsRelease(clock("20:19:27")) || home.Next(clock("20:22:25")) != HomeWait || home.Next(clock("20:22:26")) != HomeReleaseFailed {
		t.Fatal("the release has its own 3 minutes")
	}
}

func TestAHomeEndsAfterItHeatsAndRests(t *testing.T) {
	home := Home{StartedAt: clock("20:00:31")}
	home = home.Observe(clock("20:01:04"), sdcp.Status{NozzleTemperature: 139})
	home = home.Observe(clock("20:01:20"), sdcp.Status{NozzleTemperature: 140, Position: sdcp.Position{Z: 5}})
	if home.Next(clock("20:01:49")) != HomeWait {
		t.Fatal("ended while the head had just moved")
	}
	if home.Next(clock("20:01:50")) != HomeDone {
		t.Fatal("did not end")
	}
}

func TestOnlyALongAbsenceIsARestart(t *testing.T) {
	if Restarted(clock("20:12:45"), clock("20:12:47")) || !Restarted(clock("20:24:58"), clock("20:25:49")) {
		t.Fatal("misread today's disconnects")
	}
}

// The second start of 2026-12-22 was sent at 20:26:34 and leveled by 20:34:18.
func TestStopNote(t *testing.T) {
	start := clock("20:26:34")
	for at, want := range map[string]string{
		"20:28:00": "Stopping after leveling, about 7 min left",
		"20:34:18": "Stopping after leveling, any moment now",
		"20:35:34": "Stop has not taken effect; the printer may need a restart",
	} {
		if got := StopNote(start, clock(at)); got != want {
			t.Errorf("%s: %q", at, got)
		}
	}
}

// The Home check of 2026-12-22: nozzle off at 79 °C, nothing moved for two
// minutes, 140 set again, and the printer turned the nozzle off at the end.
func TestTheRecordedStuckHomeAndItsRelease(t *testing.T) {
	at := sdcp.Position{X: 202, Y: 264.5, Z: 12.14}
	reading := func(target, nozzle, x, y, z float64) sdcp.Status {
		return sdcp.Status{NozzleTarget: target, NozzleTemperature: nozzle, Position: sdcp.Position{X: x, Y: y, Z: z}}
	}
	still := func(target, nozzle float64) sdcp.Status { return reading(target, nozzle, at.X, at.Y, at.Z) }
	home := Home{StartedAt: clock("23:21:51"), Position: at}
	observe := func(when string, status sdcp.Status) {
		home = home.Observe(clock(when), status)
	}
	observe("23:21:55", still(140, 32))
	observe("23:22:04", still(140, 68))
	observe("23:22:08", still(0, 79)) // turned off while heating
	observe("23:22:11", still(0, 87))
	observe("23:24:04", still(0, 59))
	if home.Next(clock("23:24:05")) != HomeWait || home.PassedHeat || home.Finished {
		t.Fatalf("the stuck Home: %+v", home)
	}
	observe("23:24:10", still(140, 60))
	observe("23:24:32", still(140, 135))
	observe("23:24:35", reading(140, 142, 236.5, 406.25, 12.14))
	observe("23:24:38", reading(140, 142, 236.5, -2.5, 12.14))
	observe("23:24:42", reading(140, 141, 256.5, 27.5, 12.14))
	observe("23:24:48", still(140, 141))
	observe("23:24:57", reading(140, 140, 202, 264.5, 14.36))
	if home.Finished {
		t.Fatal("finished while the nozzle target was still 140")
	}
	observe("23:25:01", reading(0, 140, 202, 264.5, 14.36))
	if !home.Finished || home.Next(clock("23:25:01")) != HomeDone {
		t.Fatalf("the released Home: %+v", home)
	}
}
