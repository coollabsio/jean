package opinionated

import (
	"os"
	"path/filepath"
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

func TestRefreshOnlyReplacesExistingSkillCopies(t *testing.T) {
	for _, tc := range []struct{ id, name, target string }{
		{"caveman", "caveman", "caveman"},
		{"superpowers", "brainstorming", "superpowers-brainstorming"},
		{"pstack", "poteto-mode", "poteto-mode"},
		{"tstack", "full-send", "full-send"},
		{"security-audit", "security-audit", "security-audit"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			_, home := newRuntime(t)
			source := t.TempDir()
			writeSkill(t, filepath.Join(source, tc.name), "new")
			writeSkill(t, filepath.Join(source, "extra"), "extra")
			native, _ := backendSkillsDir(home, "codex")
			writeSkill(t, filepath.Join(native, tc.target), "old")
			mirror := jeanGlobalBackendSkillsDir(home, "grok")
			writeSkill(t, filepath.Join(mirror, tc.target), "old")
			roots := installedSkillRoots(home, tc.id)
			n, err := refreshSkillCopies(tc.id, source, roots)
			if err != nil || n != 2 {
				t.Fatalf("copies %d: %v", n, err)
			}
			for _, root := range []string{mirror, native} {
				if readFile(t, filepath.Join(root, tc.target, "SKILL.md")) != "new" {
					t.Fatal("stale skill")
				}
				assertExists(t, filepath.Join(root, "extra"), false)
				assertExists(t, filepath.Join(root, "superpowers-extra"), false)
			}
			assertExists(t, jeanGlobalBackendSkillsDir(home, "codex"), false)
			assertExists(t, filepath.Join(home, ".grok", "skills"), false)
			assertExists(t, filepath.Join(home, ".cursor"), false)
		})
	}
}

func TestRefreshSkipsSystemRTK(t *testing.T) {
	rt, home := newRuntime(t)
	writeFile(t, filepath.Join(home, ".local", "bin", rtkBinaryName()), "external")
	message, err := refreshInstalled(t.Context(), rt, home, "rtk", nil)
	if message != "" || err != nil {
		t.Fatalf("unmanaged RTK: %q, %v", message, err)
	}
}

func TestRefreshRejectsLinkedSourceBeforeReplacingSkill(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeSkill(t, filepath.Join(source, "caveman"), "new")
	writeSkill(t, filepath.Join(target, "caveman"), "old")
	if err := os.Symlink(t.TempDir(), filepath.Join(source, "caveman", "link")); err != nil {
		t.Skip(err)
	}
	if _, err := refreshSkillCopies("caveman", source, []string{target}); err == nil {
		t.Fatal("accepted linked source")
	}
	if readFile(t, filepath.Join(target, "caveman", "SKILL.md")) != "old" {
		t.Fatal("old skill lost")
	}
}
