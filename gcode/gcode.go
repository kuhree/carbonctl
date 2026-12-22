// Package gcode keeps the G-code of what is printed, so a client can draw the
// real part. Choose, Drop, NameOf, IsGCode and Follow decide and are pure; the
// store and the library read and keep files.
package gcode

import (
	"path"
	"slices"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	// ClockSlack is how far the printer's clock and the server's may differ
	// for two times to be taken as the same moment.
	ClockSlack = 10 * time.Minute
	// TotalMaximumBytes is the most all copies take on disk, compressed.
	TotalMaximumBytes = 512 << 20
	// AgeMaximum is how long a copy is kept after it was last added.
	AgeMaximum = 365 * 24 * time.Hour
	// TimesMaximum is how many later times one copy remembers it was put on
	// the printer; the oldest of them is forgotten first.
	TimesMaximum = 32
)

// Copy is one kept file.
type Copy struct {
	Name  string `json:"name"`
	Bytes int64  `json:"size_bytes"`
	MD5   string `json:"md5"`
	// Since is when this content was first known to be on the printer.
	Since time.Time `json:"since"`
	// Again is the later times the same content was put there under the name.
	Again []time.Time `json:"again,omitempty"`
	// KeptAt is when the copy was last added, which ages it.
	KeptAt time.Time `json:"kept_at"`
	// StoredBytes is the size of the compressed content on disk.
	StoredBytes int64 `json:"stored_bytes"`
}

// Listed is the printer's listing entry for a file.
type Listed struct {
	Bytes     int64
	CreatedAt time.Time
}

// Verdict is where the file that is wanted comes from.
type Verdict int

const (
	NotKept Verdict = iota
	Kept
	ReadFromPrinter
)

// Choose says which copy is the file of this name as it stood at the time (the
// zero time is now). The listed entry is nil when the printer has no such file
// or could not be asked.
func Choose(copies []Copy, name string, listed *Listed, at time.Time) (Copy, Verdict) {
	isPrintersFile := listed != nil && (at.IsZero() || !listed.CreatedAt.After(at.Add(ClockSlack)))
	var chosen Copy
	var chosenAt time.Time
	found := false
	for _, candidate := range copies {
		if candidate.Name != name || (isPrintersFile && candidate.Bytes != listed.Bytes) {
			continue
		}
		for _, when := range candidate.times() {
			if isPrintersFile && when.Sub(listed.CreatedAt).Abs() > ClockSlack {
				continue
			}
			if !isPrintersFile && !at.IsZero() && when.After(at.Add(ClockSlack)) {
				continue
			}
			if !found || when.After(chosenAt) {
				chosen, chosenAt, found = candidate, when, true
			}
		}
	}
	switch {
	case found:
		return chosen, Kept
	case isPrintersFile:
		return Copy{}, ReadFromPrinter
	default:
		return Copy{}, NotKept
	}
}

func (copy Copy) times() []time.Time {
	return append([]time.Time{copy.Since}, copy.Again...)
}

// merge is the one copy of the same content added twice under one name.
func merge(old, added Copy) Copy {
	times := append(old.times(), added.times()...)
	slices.SortFunc(times, time.Time.Compare)
	times = slices.CompactFunc(times, time.Time.Equal)
	added.Since, added.Again = times[0], times[1:]
	if excess := len(added.Again) - TimesMaximum; excess > 0 {
		added.Again = added.Again[excess:]
	}
	return added
}

// Drop says which copies go: those over AgeMaximum, then the oldest until the
// rest fit in TotalMaximumBytes. The one just added is never dropped. Copies
// and the answer are told apart by id.
func Drop(copies map[string]Copy, justAdded string, now time.Time) []string {
	ids := make([]string, 0, len(copies))
	var total int64
	for id, kept := range copies {
		ids = append(ids, id)
		total += kept.StoredBytes
	}
	slices.SortFunc(ids, func(left, right string) int {
		if order := copies[left].KeptAt.Compare(copies[right].KeptAt); order != 0 {
			return order
		}
		return strings.Compare(left, right)
	})
	dropped := []string{}
	for _, id := range ids {
		isExpired := now.Sub(copies[id].KeptAt) > AgeMaximum
		if id == justAdded || (!isExpired && total <= TotalMaximumBytes) {
			continue
		}
		dropped = append(dropped, id)
		total -= copies[id].StoredBytes
	}
	return dropped
}

// NameOf is the name of a file in the printer's own storage from its path,
// such as /local/part.gcode, or from a bare file name. No other path is read.
func NameOf(filePath string) (string, bool) {
	name := filePath
	if strings.Contains(filePath, "/") {
		rest, isLocal := strings.CutPrefix(filePath, sdcp.LocalDirectory+"/")
		if !isLocal {
			return "", false
		}
		name = rest
	}
	if name == "" || strings.ContainsAny(name, "\\\x00") || path.Clean("/"+name) != "/"+name {
		return "", false
	}
	return name, true
}

// IsGCode says the name ends in .gcode, in any case.
func IsGCode(name string) bool {
	return strings.EqualFold(path.Ext(name), ".gcode")
}
