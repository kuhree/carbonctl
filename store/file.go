package store

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

const (
	// FileMaximumBytes is the size at which the log file is set aside as
	// its one older generation (the same name with ".1") and a new one begun.
	FileMaximumBytes = 32 << 20
	// LineMaximumBytes is the longest line read back from a log file.
	LineMaximumBytes = 1 << 20
)

// File is a Store in a file of JSON lines, one record a line, appended and
// synced to disk on every write.
type File struct {
	path         string
	maximumBytes int64

	mutex   sync.Mutex
	file    *os.File
	bytes   int64
	last    int64
	damaged int
}

// OpenFile opens the log at the path, creating it and its folder if needed.
// Lines that do not decode (a write cut short by a crash) are skipped and
// counted; a cut last line is removed so the next record starts a line.
func OpenFile(path string) (*File, error) {
	return openFile(path, FileMaximumBytes)
}

func openFile(path string, maximumBytes int64) (*File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	store := &File{path: path, maximumBytes: maximumBytes}
	for _, generation := range []string{path + ".1", path} {
		records, damaged, validBytes, err := readLines(generation)
		if err != nil {
			return nil, err
		}
		store.damaged += damaged
		if len(records) > 0 {
			store.last = records[len(records)-1].Sequence
		}
		if generation == path {
			store.bytes = validBytes
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Truncate(store.bytes); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := file.Seek(store.bytes, 0); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	store.file = file
	return store, nil
}

// Damaged is how many lines did not decode when the log was opened.
func (store *File) Damaged() int { return store.damaged }

func (store *File) Append(_ context.Context, events []printer.Event) ([]Record, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.file == nil {
		return nil, ErrClosed
	}
	if len(events) == 0 {
		return nil, nil
	}
	if store.bytes >= store.maximumBytes {
		if err := store.rotate(); err != nil {
			return nil, err
		}
	}
	added := number(events, store.last)
	var lines bytes.Buffer
	for _, record := range added {
		line, err := EncodeLine(record)
		if err != nil {
			return nil, err
		}
		lines.Write(line)
		lines.WriteByte('\n')
	}
	written, err := store.file.Write(lines.Bytes())
	store.bytes += int64(written)
	if err == nil {
		err = store.file.Sync()
	}
	if err != nil {
		return nil, fmt.Errorf("store: writing %s: %w", store.path, err)
	}
	store.last = added[len(added)-1].Sequence
	return added, nil
}

func (store *File) rotate() error {
	if err := store.file.Close(); err != nil {
		return err
	}
	if err := os.Rename(store.path, store.path+".1"); err != nil {
		return err
	}
	file, err := os.OpenFile(store.path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	store.file, store.bytes = file, 0
	return nil
}

func (store *File) Records(_ context.Context, query Query) ([]Record, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.file == nil {
		return nil, ErrClosed
	}
	var all []Record
	for _, generation := range []string{store.path + ".1", store.path} {
		records, _, _, err := readLines(generation)
		if err != nil {
			return nil, err
		}
		all = append(all, records...)
	}
	return Select(all, query), nil
}

func (store *File) Close() error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.file == nil {
		return nil
	}
	err := store.file.Close()
	store.file = nil
	return err
}

// readLines reads the records of one file. validBytes is the length of the
// file up to the end of its last whole line.
func readLines(path string) (records []Record, damaged int, validBytes int64, err error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, 0, nil
	}
	if err != nil {
		return nil, 0, 0, err
	}
	validBytes = int64(bytes.LastIndexByte(content, '\n') + 1)
	if validBytes < int64(len(content)) {
		damaged++
	}
	scanner := bufio.NewScanner(bytes.NewReader(content[:validBytes]))
	scanner.Buffer(make([]byte, 0, 64<<10), LineMaximumBytes)
	for scanner.Scan() {
		record, err := DecodeLine(scanner.Bytes())
		if err != nil {
			damaged++
			continue
		}
		records = append(records, record)
	}
	return records, damaged, validBytes, scanner.Err()
}
