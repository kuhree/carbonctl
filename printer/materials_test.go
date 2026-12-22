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
	m.ActiveTrayID = sdcp.NoActiveTray
	if CheckMaterials(pla, nil, m) == nil {
		t.Error("no active tray")
	}
}
