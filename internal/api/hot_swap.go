package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type plannedDiskRemoval struct {
	Slot      int       `json:"slot"`
	Device    string    `json:"device"`
	PDID      string    `json:"pd_id,omitempty"`
	Serial    string    `json:"serial,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

var plannedRemovalMu sync.Mutex

const plannedRemovalFile = "/run/nimbus/planned-disk-removals.json"

func loadPlannedRemovals() []plannedDiskRemoval {
	b, err := os.ReadFile(plannedRemovalFile)
	if err != nil { return nil }
	var items []plannedDiskRemoval
	if json.Unmarshal(b, &items) != nil { return nil }
	now := time.Now()
	out := items[:0]
	for _, item := range items {
		if item.ExpiresAt.After(now) { out = append(out, item) }
	}
	return out
}

func savePlannedRemovals(items []plannedDiskRemoval) {
	_ = os.MkdirAll(filepath.Dir(plannedRemovalFile), 0755)
	b, err := json.MarshalIndent(items, "", "  ")
	if err != nil { return }
	tmp := plannedRemovalFile + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil { _ = os.Rename(tmp, plannedRemovalFile) }
}

func planDiskRemoval(item plannedDiskRemoval) {
	plannedRemovalMu.Lock()
	defer plannedRemovalMu.Unlock()
	items := loadPlannedRemovals()
	now := time.Now()
	item.CreatedAt = now
	item.ExpiresAt = now.Add(30 * time.Minute)
	out := items[:0]
	for _, old := range items {
		if old.Slot != item.Slot { out = append(out, old) }
	}
	out = append(out, item)
	savePlannedRemovals(out)
}

func clearPlannedDiskRemoval(slot int, serial string) {
	plannedRemovalMu.Lock()
	defer plannedRemovalMu.Unlock()
	items := loadPlannedRemovals()
	out := items[:0]
	for _, item := range items {
		if item.Slot == slot || (serial != "" && item.Serial == serial) { continue }
		out = append(out, item)
	}
	if len(out) == 0 { _ = os.Remove(plannedRemovalFile); return }
	savePlannedRemovals(out)
}

func isPlannedDiskRemoval(slot int, device, serial, pdid string) bool {
	plannedRemovalMu.Lock()
	defer plannedRemovalMu.Unlock()
	items := loadPlannedRemovals()
	for _, item := range items {
		if item.Slot != slot { continue }
		if (serial != "" && item.Serial != "" && serial == item.Serial) ||
			(device != "" && item.Device != "" && device == item.Device) ||
			(pdid != "" && item.PDID != "" && pdid == item.PDID) {
			return true
		}
	}
	return false
}
