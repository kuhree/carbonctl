package upload

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

var ctx = context.Background()

func TestPiecesCoverTheFileInOrder(t *testing.T) {
	cases := []struct {
		total, piece int64
		want         []Piece
	}{
		{0, 4, []Piece{{0, 0}}},
		{3, 4, []Piece{{0, 3}}},
		{4, 4, []Piece{{0, 4}}},
		{9, 4, []Piece{{0, 4}, {4, 4}, {8, 1}}},
	}
	for _, test := range cases {
		got := Pieces(test.total, test.piece)
		if len(got) != len(test.want) {
			t.Fatalf("%d in pieces of %d: got %v", test.total, test.piece, got)
		}
		for index := range got {
			if got[index] != test.want[index] {
				t.Errorf("%d in pieces of %d: got %v, want %v", test.total, test.piece, got, test.want)
			}
		}
	}
}

func FuzzPieces(f *testing.F) {
	f.Add(int64(2_500_000), int64(PieceBytes))
	f.Fuzz(func(t *testing.T, total, piece int64) {
		if total < 0 || total > 1<<32 || piece <= 0 || total/piece > 1<<16 {
			t.Skip()
		}
		offset := int64(0)
		for _, got := range Pieces(total, piece) {
			if got.Offset != offset || got.Bytes > piece || got.Bytes < 0 || got.Bytes == 0 && total != 0 {
				t.Fatalf("%d in pieces of %d: piece %+v at %d", total, piece, got, offset)
			}
			offset += got.Bytes
		}
		if offset != total {
			t.Fatalf("%d in pieces of %d: the pieces hold %d", total, piece, offset)
		}
	})
}

func TestOnlyABareFileNameIsAName(t *testing.T) {
	for name, want := range map[string]bool{"part.gcode": true, "a b.gcode": true, "": false, ".": false, "..": false, "a/b.gcode": false, `a\b`: false, "/local/a.gcode": false} {
		if ValidName(name) != want {
			t.Errorf("%q: valid is %v", name, !want)
		}
	}
}

func fixture(t *testing.T, model *simulation.Printer) (Uploader, *simulation.Host, *time.Duration) {
	t.Helper()
	host := simulation.NewHost(model)
	t.Cleanup(host.Close)
	slept := new(time.Duration)
	return Uploader{
		BaseURL: "http://" + host.Address(), NewID: func() string { return "transfer" },
		Sleep: func(_ context.Context, duration time.Duration) { *slept += duration },
	}, host, slept
}

func files(host *simulation.Host) []sdcp.File {
	var response sdcp.Response
	host.With(func(printer *simulation.Printer) {
		frame, _ := sdcp.Request{Command: sdcp.CommandListFiles, RequestID: "r"}.Encode()
		message, _ := sdcp.Decode(printer.Handle(frame)[0])
		response = message.(sdcp.Response)
	})
	listed, _ := response.Files()
	return listed
}

func TestAFileArrivesInPiecesAndCanBeStarted(t *testing.T) {
	uploader, host, slept := fixture(t, simulation.New(nil))
	content := bytes.Repeat([]byte("G1 X1 Y1\n;LAYER_CHANGE\n"), 120_000)
	if len(content) <= 2*PieceBytes {
		t.Fatal("the file is to span three pieces")
	}
	result, err := uploader.Upload(ctx, "part.gcode", bytes.NewReader(content))
	sum := md5.Sum(content)
	if err != nil || result.Bytes != int64(len(content)) || result.MD5 != hex.EncodeToString(sum[:]) || result.Path != "/local/part.gcode" {
		t.Fatalf("got %+v %v", result, err)
	}
	if listed := files(host); len(listed) != 1 || listed[0].Path != "/local/part.gcode" || listed[0].TotalLayers != 120_000 {
		t.Fatalf("the printer holds %+v", listed)
	}
	if *slept != CloseDelay {
		t.Fatalf("waited %s for the printer to close the file", *slept)
	}
}

func TestAnEmptyFileIsOnePiece(t *testing.T) {
	uploader, host, _ := fixture(t, simulation.New(nil))
	if _, err := uploader.Upload(ctx, "empty.gcode", bytes.NewReader(nil)); err != nil {
		t.Fatal(err)
	}
	if listed := files(host); len(listed) != 1 {
		t.Fatalf("the printer holds %+v", listed)
	}
}

func TestWhatThePrinterRefusesIsReportedWithItsReason(t *testing.T) {
	model := simulation.New(nil)
	model.Inject(simulation.FaultCorruptUpload)
	uploader, host, slept := fixture(t, model)
	_, err := uploader.Upload(ctx, "part.gcode", bytes.NewReader([]byte("G1")))
	var refused Refused
	if !errors.As(err, &refused) || refused.Reason != "the file's MD5 does not match" || *slept != 0 {
		t.Fatalf("got %v", err)
	}
	if listed := files(host); len(listed) != 0 {
		t.Fatalf("the printer holds %+v", listed)
	}
	if _, err := uploader.Upload(ctx, "a/b.gcode", bytes.NewReader(nil)); err == nil {
		t.Fatal("a path was taken as a name")
	}
}
