package projects

import (
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

// In WSL mode new worktrees go to ~/jean inside the distro, as in Jean 1.0.
func TestProjectWorktreesPathInWSLMode(t *testing.T) {
	old := platform.GetWSLConfig()
	platform.InitWSLConfig(true, "Ubuntu")
	t.Cleanup(func() { platform.InitWSLConfig(old.Enabled, old.Distro) })
	oldHome := wslHomeDir
	wslHomeDir = func(distro string) (string, error) { return "/home/" + distro + "-user", nil }
	t.Cleanup(func() { wslHomeDir = oldHome })

	got, err := ProjectWorktreesPath("my app", "")
	want := filepath.Join(`\\wsl.localhost\Ubuntu\home\Ubuntu-user\jean`, "my-app")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	// A project's own worktrees folder still wins.
	if got, _ := ProjectWorktreesPath("my app", "/custom"); got != filepath.Join("/custom", "my-app") {
		t.Fatalf("custom base: %q", got)
	}
}
