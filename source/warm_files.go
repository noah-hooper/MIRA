package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// These processes already hold the elaborated imports and current diagnostics.
// All accesses are under app.mu and only within one trusted project.
type warmFile struct {
	key     string
	preview *document
	config  [4]int64
	expiry  *time.Timer
}

func projectStamp(root string) (stamp [4]int64) {
	for i, name := range []string{"lean-toolchain", "lake-manifest.json", "lakefile.toml", "lakefile.lean"} {
		if info, err := os.Stat(filepath.Join(root, name)); err == nil {
			stamp[i] = info.ModTime().UnixNano()
		}
	}
	return
}

func (a *app) takeWarm(key, root string) *document {
	for i, slot := range a.warm {
		if slot.key == key {
			slot.expiry.Stop()
			a.warm = slices.Delete(a.warm, i, i+1)
			stamp := projectStamp(root)
			// Lake writes its first empty manifest while starting a dependency-free
			// project. This is the same imported environment.
			if slot.config[1] == 0 && stamp[1] != 0 && len(readDependencyManifest(filepath.Join(root, "lake-manifest.json")).Packages) == 0 {
				slot.config[1] = stamp[1]
			}
			if slot.config == stamp {
				return slot.preview
			}
			slot.preview.close()
			break
		}
	}
	return nil
}

func (a *app) parkWarm(base, preview *document) {
	a.takeWarm(base.tabKey, base.workspace).close()
	slot := warmFile{key: base.tabKey, preview: preview, config: preview.configStamp}
	// The timer belongs to this parking interval. A resumed and re-parked
	// document must survive a callback already waiting for the lock.
	slot.expiry = time.AfterFunc(5*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		for i, parked := range a.warm {
			if parked.expiry == slot.expiry {
				a.warm = slices.Delete(a.warm, i, i+1)
				parked.preview.close()
				return
			}
		}
	})
	a.warm = append(a.warm, slot)
}

func (a *app) trimWarm() {
	if len(a.warm) > 1 {
		a.warm[0].expiry.Stop()
		a.warm[0].preview.close()
		a.warm = slices.Delete(a.warm, 0, 1)
	}
}

func (a *app) clearWarm() {
	for _, slot := range a.warm {
		slot.expiry.Stop()
		slot.preview.close()
	}
	a.warm = nil
}
