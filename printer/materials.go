package printer

import (
	"errors"
	"fmt"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const Unproven = "multi-colour printing is unproven here; explicitly choose one tray per colour"

func CheckMaterials(types []string, slots []sdcp.Slot, materials sdcp.Materials) error {
	if len(types) == 1 {
		if len(slots) > 0 {
			return errors.New("single-colour files use the loaded filament; omit slots")
		}
		slots = []sdcp.Slot{{FeederID: materials.ActiveFeederID, TrayID: materials.ActiveTrayID}}
	} else if len(slots) != len(types) {
		return errors.New(Unproven)
	}
	seen := map[int]bool{}
	for _, slot := range slots {
		if slot.ColorIndex < 0 || slot.ColorIndex >= len(types) || seen[slot.ColorIndex] {
			return errors.New(Unproven)
		}
		seen[slot.ColorIndex] = true
		want := strings.TrimSpace(types[slot.ColorIndex])
		if want == "" || want == "?" {
			return errors.New("unknown material; re-slice")
		}
		if strings.HasPrefix(strings.ToUpper(want), "TPU") {
			return errors.New("TPU cannot use CANVAS and an external spool cannot be verified. Choose a supported material and re-slice.")
		}
		tray, found := loadedTray(materials, slot)
		if !found || slot.TrayID == sdcp.NoActiveTray {
			return fmt.Errorf("no confirmed filament for colour %d; load %s on the printer and check the active tray", slot.ColorIndex, want)
		}
		if !strings.EqualFold(want, strings.TrimSpace(tray.FilamentType)) {
			return fmt.Errorf("tray %d has %s; load %s for colour %d", tray.ID, tray.FilamentType, want, slot.ColorIndex)
		}
	}
	return nil
}

func loadedTray(materials sdcp.Materials, slot sdcp.Slot) (sdcp.Tray, bool) {
	for _, feeder := range materials.Feeders {
		if !feeder.Connected || feeder.ID != slot.FeederID {
			continue
		}
		for _, tray := range feeder.Trays {
			if tray.ID == slot.TrayID && (tray.Status == sdcp.TrayLoaded || tray.Status == sdcp.TrayInUse) {
				return tray, true
			}
		}
	}
	return sdcp.Tray{}, false
}
