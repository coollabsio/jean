package opinionated

import (
	"os"
	"testing"
	"time"
)

func TestAutoUpdateDue(t *testing.T) {
	str := func(s string) *string { return &s }
	installed := PluginStatus{Installed: true, InstallSupported: true}
	partial := PluginStatus{InstallSupported: true, Backends: []BackendPluginStatus{{ID: "codex", Installed: true}}}
	now := time.Now()

	release := func(status PluginStatus, current, latest *string) PluginStatus {
		status.InstalledVersion, status.LatestVersion = current, latest
		return status
	}
	rtk := installed
	rtk.Version, rtk.LatestVersion = str("1.3.0"), str("v1.4.0")
	unsupported := rtk
	unsupported.InstallSupported = false

	tests := []struct {
		name        string
		id          string
		status      PluginStatus
		wantRelease string
		wantDue     bool
	}{
		{"newer pstack release", "pstack", release(installed, str("0.9.184"), str("0.9.185")), "0.9.185", true},
		{"partial pack still updates", "caveman", release(partial, str("5.1.0"), str("5.2.0")), "5.2.0", true},
		{"same release", "pstack", release(installed, str("0.9.185"), str("0.9.185")), "", false},
		{"older upstream", "pstack", release(installed, str("0.9.185"), str("0.9.20")), "", false},
		{"unknown installed release", "pstack", release(installed, nil, str("0.9.185")), "", false},
		{"upstream check failed", "caveman", release(installed, str("5.1.0"), nil), "", false},
		{"rtk reads version", "rtk", rtk, "1.4.0", true},
		{"install unsupported", "rtk", unsupported, "", false},
		{"not installed", "pstack", release(PluginStatus{InstallSupported: true}, str("0.9.1"), str("0.9.2")), "", false},
		{"pack never refreshed", "tstack", installed, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRelease, gotDue := autoUpdateDue(t.TempDir(), tc.id, tc.status, now)
			if gotRelease != tc.wantRelease || gotDue != tc.wantDue {
				t.Fatalf("autoUpdateDue = (%q, %v), want (%q, %v)", gotRelease, gotDue, tc.wantRelease, tc.wantDue)
			}
		})
	}
}

func TestAutoUpdateDueRefreshesPacksOncePerDay(t *testing.T) {
	home := t.TempDir()
	status := PluginStatus{Installed: true, InstallSupported: true}
	touchRefreshMarker(home, "superpowers")

	if _, due := autoUpdateDue(home, "superpowers", status, time.Now()); due {
		t.Fatal("pack refreshed again right after a refresh")
	}
	if _, due := autoUpdateDue(home, "superpowers", status, time.Now().Add(25*time.Hour)); !due {
		t.Fatal("pack not refreshed after a day")
	}
	if _, due := autoUpdateDue(home, "tstack", status, time.Now()); !due {
		t.Fatal("refresh marker of one pack blocked another pack")
	}
	if _, err := os.Stat(refreshMarkerPath(home, "superpowers")); err != nil {
		t.Fatal(err)
	}
}
