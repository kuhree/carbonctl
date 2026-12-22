package gcode

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func add(t *testing.T, store *Store, name, content string, at time.Time) Copy {
	t.Helper()
	kept, err := store.Add(name, strings.NewReader(content), -1, at, at)
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

func open(t *testing.T, directory string, now time.Time) *Store {
	t.Helper()
	store, err := OpenStore(directory, now)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func copies(t *testing.T, store *Store) []Copy {
	t.Helper()
	all, err := store.Copies()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func files(t *testing.T, directory string) int {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestTheStoreKeepsTheSameContentOnce(t *testing.T) {
	directory := t.TempDir()
	store := open(t, directory, hours(0))
	add(t, store, "a.gcode", "G1 X1\n", hours(0))
	again := add(t, store, "a.gcode", "G1 X1\n", hours(2))
	if len(copies(t, store)) != 1 || !again.Since.Equal(hours(0)) || len(again.Again) != 1 || files(t, directory) != 2 {
		t.Fatalf("got %+v, %d files", again, files(t, directory))
	}
	add(t, store, "b.gcode", "G1 X1\n", hours(0))
	add(t, store, "a.gcode", "G1 X2\n", hours(3))
	reopened := open(t, directory, hours(4))
	if len(copies(t, reopened)) != 3 {
		t.Fatalf("after reopening got %+v", copies(t, reopened))
	}
	compressed, err := reopened.Content(again)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	unzipped, err := gzip.NewReader(compressed)
	if err != nil {
		t.Fatal(err)
	}
	if content, err := io.ReadAll(unzipped); err != nil || string(content) != "G1 X1\n" || again.Bytes != 6 {
		t.Fatalf("got %q %v", content, err)
	}
}

func TestTheStoreSkipsWhatIsDamagedOrForeign(t *testing.T) {
	directory := t.TempDir()
	store := open(t, directory, hours(0))
	whole := add(t, store, "whole.gcode", "G1 X1\n", hours(0))
	cut := add(t, store, "cut.gcode", "G1 X2\n", hours(0))
	garbled := add(t, store, "garbled.gcode", "G1 X3\n", hours(0))
	orphan := add(t, store, "orphan.gcode", "G1 X4\n", hours(0))
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(idOf(cut.Name, cut.MD5)+contentSuffix, "")
	write(idOf(garbled.Name, garbled.MD5)+factsSuffix, "{")
	if err := os.Remove(store.path(idOf(orphan.Name, orphan.MD5), factsSuffix)); err != nil {
		t.Fatal(err)
	}
	write("notes.txt", "foreign")
	write("foreign.json", "{}")
	write("foreign.gz", "x")
	write(partialPrefix+"1", "half")
	if err := os.Mkdir(filepath.Join(directory, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}

	reopened := open(t, directory, hours(1))
	if got := copies(t, reopened); len(got) != 1 || got[0].Name != whole.Name {
		t.Fatalf("got %+v", got)
	}
	if exists(filepath.Join(directory, partialPrefix+"1")) || exists(reopened.path(idOf(orphan.Name, orphan.MD5), contentSuffix)) {
		t.Error("what a crash left is still there")
	}
	if !exists(filepath.Join(directory, "foreign.gz")) || !exists(filepath.Join(directory, "notes.txt")) {
		t.Error("a foreign file was removed")
	}
}

func TestTheStoreDropsTheExpiredAndKeepsNoHalfCopy(t *testing.T) {
	directory := t.TempDir()
	store := open(t, directory, hours(0))
	add(t, store, "old.gcode", "G1 X1\n", hours(0))
	add(t, store, "new.gcode", "G1 X2\n", hours(0).Add(AgeMaximum+time.Hour))
	if got := copies(t, store); len(got) != 1 || got[0].Name != "new.gcode" {
		t.Fatalf("got %+v", got)
	}
	if _, err := store.Add("short.gcode", strings.NewReader("G1"), 3, hours(0), hours(0)); !errors.Is(err, errWrongSize) {
		t.Fatalf("got %v", err)
	}
	if files(t, directory) != 2 {
		t.Fatalf("%d files", files(t, directory))
	}
}
