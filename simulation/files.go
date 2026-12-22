package simulation

import (
	"bytes"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

// firstCreatedAt is when a file is created on a printer given no clock.
const firstCreatedAt = 1797100000

// The ways a read of a file over HTTP can go wrong. None has been seen on the
// real printer: the read has not been tried there.
const (
	// FaultShortDownload serves a file without its last byte.
	FaultShortDownload Fault = iota + 300
	// FaultWebPageDownload answers a file's address with a web page.
	FaultWebPageDownload
	// FileInfo on 2026-12-22 had no digest.
	FaultMissingDigest
)

type file struct {
	layers    int
	content   []byte
	createdAt time.Time
}

func (printer *Printer) now() time.Time {
	if printer.Now != nil {
		return printer.Now()
	}
	return time.Unix(firstCreatedAt, 0).UTC()
}

// AddFile puts a file with real content on the printer, created at the time
// given. Its layers are its ;LAYER_CHANGE markers, and at least one.
func (printer *Printer) AddFile(name string, content []byte, createdAt time.Time) {
	printer.files[name] = file{
		layers:    max(1, bytes.Count(content, []byte(toolpath.LayerMarker))),
		content:   bytes.Clone(content),
		createdAt: createdAt,
	}
}

// Download is what the printer's web server answers for a file in its
// storage.
func (printer *Printer) Download(name string) (content []byte, contentType string, found bool) {
	if printer.faults[FaultWebPageDownload] {
		return []byte("<!DOCTYPE html><html><body>the printer's page</body></html>"), "text/html", true
	}
	stored, found := printer.files[name]
	if !found || stored.content == nil {
		return nil, "", false
	}
	content = stored.content
	if printer.faults[FaultShortDownload] && len(content) > 0 {
		content = content[:len(content)-1]
	}
	return content, "application/octet-stream", true
}
