package mcpserver

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestForeignConfigReason(t *testing.T) {
	// Not t.TempDir: a Unix socket path has a length limit.
	home, err := os.MkdirTemp("", "jean")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	setHome := func(dir string) {
		for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_DATA_HOME"} {
			t.Setenv(name, dir)
		}
	}
	setHome(home)
	defaultDir, err := core.DefaultDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(defaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	owner := &core.Runtime{DataDir: defaultDir}
	custom := &core.Runtime{DataDir: filepath.Join(home, "custom")}

	if got := foreignConfigReason(custom); got != "" {
		t.Errorf("custom data dir, no other Jean: %q, want none", got)
	}
	ln, err := net.Listen("unix", SocketPath(owner))
	if err != nil {
		t.Fatal(err)
	}
	if foreignConfigReason(custom) == "" {
		t.Error("custom data dir next to a running Jean may change the configs")
	}
	if got := foreignConfigReason(owner); got != "" {
		t.Errorf("default data dir: %q, want none", got)
	}
	_ = ln.Close()
	if got := foreignConfigReason(custom); got != "" {
		t.Errorf("other Jean stopped: %q, want none", got)
	}

	setHome(filepath.Join(filepath.VolumeName(home)+string(filepath.Separator), "home", "someone"))
	if foreignConfigReason(custom) == "" {
		t.Error("temporary data dir with a real home may change the configs")
	}
}
