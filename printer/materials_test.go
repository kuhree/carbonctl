package printer

import (
	"testing"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

func TestActiveAndMappedFilament(t *testing.T) {
	m := sdcp.Materials{ActiveTrayID: 1, Feeders: []sdcp.Feeder{{Connected: true, Trays: []sdcp.Tray{{ID: 1, Status: sdcp.TrayLoaded, FilamentType: "PLA"}, {ID: 2, Status: sdcp.TrayInUse, FilamentType: "PETG"}}}}}
	pla := []string{"PLA"}
	both := []string{"PLA", "PETG"}
	slots := []sdcp.Slot{{TrayID: 1}, {ColorIndex: 1, TrayID: 2}}
	for _, tc := range []struct {
		types   []string
		mapping []sdcp.Slot
		ok      bool
	}{
		{pla, nil, true}, {both, slots, true}, {both, slots[:1], false}, {both, []sdcp.Slot{slots[0], slots[0]}, false}, {pla, slots[:1], false}, {[]string{"TPU"}, nil, false}, {[]string{"PLA-CF"}, nil, false},
	} {
		if err := CheckMaterials(tc.types, tc.mapping, m); (err == nil) != tc.ok {
			t.Errorf("%v %v: %v", tc.types, tc.mapping, err)
		}
	}
}

func TestNoActiveTrayUsesWhatIsLoaded(t *testing.T) {
	tray := func(id int, status sdcp.TrayStatus, material string) sdcp.Tray {
		return sdcp.Tray{ID: id, Status: status, FilamentType: material}
	}
	for _, tc := range []struct {
		name  string
		trays []sdcp.Tray
		ok    bool
	}{
		{"one loaded, as after the restart of 2026-12-22", []sdcp.Tray{tray(0, 0, "PLA"), tray(1, sdcp.TrayLoaded, "PLA")}, true},
		{"several, all wanted", []sdcp.Tray{tray(0, sdcp.TrayLoaded, "PLA"), tray(1, sdcp.TrayLoaded, "PLA")}, true},
		{"several, mixed", []sdcp.Tray{tray(0, sdcp.TrayLoaded, "PLA"), tray(1, sdcp.TrayLoaded, "PETG")}, false},
		{"one of another material", []sdcp.Tray{tray(1, sdcp.TrayLoaded, "PETG")}, false},
		{"none", []sdcp.Tray{tray(0, 0, "PLA")}, false},
	} {
		m := sdcp.Materials{ActiveTrayID: sdcp.NoActiveTray, Feeders: []sdcp.Feeder{{Connected: true, Trays: tc.trays}}}
		if err := CheckMaterials([]string{"PLA"}, nil, m); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
