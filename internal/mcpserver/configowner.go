package mcpserver

import (
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// foreignConfigReason says why this Jean must not change the MCP entries in
// the user's CLI configs on its own, or "" when it can. Those configs are
// shared by every Jean under one HOME, and their entries hold paths into one
// data dir. A second Jean (a test server with its own JEAN_DATA_DIR) would
// break the sessions of the first. A custom data dir alone is no reason: the
// server installer and Docker support it. The install commands that the user
// starts do not ask this function.
func foreignConfigReason(rt *core.Runtime) string {
	dataDir := realPath(rt.DataDir)
	if home, err := os.UserHomeDir(); err == nil && inTempDir(dataDir) && !inTempDir(realPath(home)) {
		return "the data directory is temporary"
	}
	defaultDir, err := core.DefaultDataDir()
	if err != nil || realPath(defaultDir) == dataDir {
		return ""
	}
	conn, err := net.DialTimeout("unix", SocketPath(&core.Runtime{DataDir: defaultDir}), time.Second)
	if err != nil {
		return ""
	}
	_ = conn.Close()
	return "the Jean in " + defaultDir + " is running and owns them"
}

func inTempDir(path string) bool {
	return platform.PathWithin(path, realPath(os.TempDir())) || platform.PathWithin(path, realPath("/tmp"))
}

func realPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}
