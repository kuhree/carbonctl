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
		// After a restart no tray feeds the nozzle (seen 2026-12-22).
		if materials.ActiveTrayID == sdcp.NoActiveTray {
			return checkLoaded(types[0], materials)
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
		want, err := wanted(types[slot.ColorIndex])
		if err != nil {
			return err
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

func wanted(material string) (string, error) {
	want := strings.TrimSpace(material)
	if want == "" || want == "?" {
		return "", errors.New("unknown material; re-slice")
	}
	if strings.HasPrefix(strings.ToUpper(want), "TPU") {
		return "", errors.New("TPU cannot use CANVAS and an external spool cannot be verified. Choose a supported material and re-slice.")
	}
	return want, nil
}

// checkLoaded judges a single colour with no active tray: whichever loaded
// tray the printer takes must hold the wanted material.
func checkLoaded(material string, materials sdcp.Materials) error {
	want, err := wanted(material)
	if err != nil {
		return err
	}
	loaded := 0
	for _, feeder := range materials.Feeders {
		for _, tray := range feeder.Trays {
			if !bool(feeder.Connected) || tray.Status != sdcp.TrayLoaded && tray.Status != sdcp.TrayInUse {
				continue
			}
			if !strings.EqualFold(want, strings.TrimSpace(tray.FilamentType)) {
				return fmt.Errorf("no tray is active and tray %d has %s; leave only %s loaded", tray.ID, tray.FilamentType, want)
			}
			loaded++
		}
	}
	if loaded == 0 {
		return fmt.Errorf("no tray is loaded; load %s on the printer", want)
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
