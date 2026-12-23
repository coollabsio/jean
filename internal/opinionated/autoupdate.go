package opinionated

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// Auto-update runs in the server that owns the installs, so it works for a
// headless server and for a remote server picked in Settings.

const (
	autoUpdateFirstDelay = 2 * time.Minute
	autoUpdateInterval   = time.Hour
	// Packs without a release number install from the upstream default
	// branch. Jean refreshes them at most once a day.
	packRefreshInterval = 24 * time.Hour
)

// AutoUpdatedEvent is the payload of opinionated:auto-updated.
type AutoUpdatedEvent struct {
	PluginID string `json:"pluginId"`
	Message  string `json:"message"`
}

func init() {
	var stop chan struct{}
	core.OnStart(func(rt *core.Runtime) {
		stop = make(chan struct{})
		go runAutoUpdates(rt, stop)
	})
	core.OnStop(func(*core.Runtime) {
		if stop != nil {
			close(stop)
		}
	})
}

func runAutoUpdates(rt *core.Runtime, stop chan struct{}) {
	// Plugin id → release that failed to install. Jean does not try that
	// release again until the app restarts.
	failed := map[string]string{}
	timer := time.NewTimer(autoUpdateFirstDelay)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		autoUpdateEnabledPlugins(context.Background(), rt, failed)
		timer.Reset(autoUpdateInterval)
	}
}

func autoUpdateEnabledPlugins(ctx context.Context, rt *core.Runtime, failed map[string]string) {
	prefs, err := preferences.Read(rt)
	if err != nil || len(prefs.OpinionatedAutoUpdate) == 0 {
		return
	}
	home, err := homeDir()
	if err != nil {
		return
	}
	for _, id := range prefs.OpinionatedAutoUpdate {
		status, err := CheckPluginStatus(ctx, rt, id)
		if err != nil {
			log.Printf("Auto-update: cannot check %s: %v", id, err)
			continue
		}
		release, due := autoUpdateDue(home, id, status, time.Now())
		if !due || (release != "" && failed[id] == release) {
			continue
		}
		if release == "" {
			// Mark the refresh first, so a failing refresh waits a day too.
			touchRefreshMarker(home, id)
		}
		message, err := refreshInstalled(ctx, rt, home, id, status.LatestVersion)
		if err != nil {
			if release != "" {
				failed[id] = release
			}
			log.Printf("Auto-update of %s failed: %v", id, err)
			continue
		}
		if message == "" {
			continue
		}
		_ = rt.Emit("opinionated:auto-updated", AutoUpdatedEvent{PluginID: id, Message: message})
	}
}

// autoUpdateDue reports whether an enabled plugin needs an update. For a
// plugin with releases it also returns the newer release; for a pack without
// releases it returns "".
func autoUpdateDue(home, id string, status PluginStatus, now time.Time) (release string, due bool) {
	present := status.Installed || slices.ContainsFunc(status.Backends, func(b BackendPluginStatus) bool { return b.Installed })
	if !present || !status.InstallSupported {
		return "", false
	}
	switch id {
	case "rtk", "pstack", "caveman":
		installed := status.InstalledVersion
		if id == "rtk" {
			installed = status.Version
		}
		if installed == nil || status.LatestVersion == nil {
			return "", false
		}
		latest := extractVersion(*status.LatestVersion)
		current := extractVersion(*installed)
		if latest == nil || current == nil || compareVersionKeys(*latest, *current) <= 0 {
			return "", false
		}
		return *latest, true
	}
	info, err := os.Stat(refreshMarkerPath(home, id))
	return "", err != nil || now.Sub(info.ModTime()) >= packRefreshInterval
}

func refreshMarkerPath(home, pluginID string) string {
	return filepath.Join(home, ".jean", "opinionated", pluginID+"-auto-refreshed.txt")
}

// touchRefreshMarker is best effort: a failed write only makes the next
// refresh come sooner.
func touchRefreshMarker(home, pluginID string) {
	path := refreshMarkerPath(home, pluginID)
	_ = os.MkdirAll(filepath.Dir(path), 0o777)
	_ = os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339)), 0o666)
}
