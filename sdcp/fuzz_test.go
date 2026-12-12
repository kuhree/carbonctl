package sdcp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Whatever arrives on the socket, Decode returns a message or an error and
// never panics; a status that decodes survives being encoded and decoded
// again unchanged.
func FuzzDecode(f *testing.F) {
	recordings, err := filepath.Glob("testdata/*.json")
	if err != nil || len(recordings) == 0 {
		f.Fatal("no recordings to seed the fuzzer")
	}
	for _, recording := range recordings {
		frame, err := os.ReadFile(recording)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(frame)
	}
	f.Fuzz(func(t *testing.T, frame []byte) {
		message, err := Decode(frame)
		if (message == nil) == (err == nil) {
			t.Fatalf("got message %v and error %v", message, err)
		}
		report, isStatus := message.(StatusReport)
		if !isStatus {
			return
		}
		encoded, err := EncodeStatusReport(report)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Decode(encoded)
		if err != nil {
			t.Fatalf("the encoded status does not decode: %v\n%s", err, encoded)
		}
		if !reflect.DeepEqual(again, message) {
			t.Fatalf("got  %+v\nwant %+v", again, message)
		}
	})
}
