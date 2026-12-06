package pi

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// CLIDirName is the Jean-managed install directory under the app data dir.
const CLIDirName = "pi-cli"

// CLIBinaryName is the npm launcher name inside node_modules/.bin.
var CLIBinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "pi.cmd"
	}
	return "pi"
}()

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func cliBinaryPath(rt *core.Runtime) string {
	return filepath.Join(cliDir(rt), "node_modules", ".bin", CLIBinaryName)
}

// ResolveBinary mirrors pi_cli::resolve_cli_binary: PATH when pi_cli_source
// is "path" and pi is found, the WSL distro's pi in WSL mode, else the
// Jean-managed launcher.
func ResolveBinary(rt *core.Runtime) string {
	if usePathSource(rt) {
		if path, ok := findInPath(); ok {
			return path
		}
		log.Printf("pi_cli_source is 'path' but pi was not found in PATH, falling back to Jean-managed binary")
	}
	if platform.GetWSLConfig().Enabled {
		// WSL has no Jean-managed PI installation yet. Resolve the selected
		// distro's executable so npm shebangs can use the matching sibling
		// Node runtime even when the non-login WSL environment has a
		// different PATH.
		if path, ok := findInPath(); ok {
			return path
		}
		return "pi"
	}
	return cliBinaryPath(rt)
}

// usePathSource reads pi_cli_source straight from preferences.json, as Rust
// does, so resolving a binary never runs preference migrations.
func usePathSource(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var prefs struct {
		PiCLISource string `json:"pi_cli_source"`
	}
	return json.Unmarshal(data, &prefs) == nil && prefs.PiCLISource == "path"
}

func findInPath() (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return platform.WSLWhich(wsl.Distro, "pi", "")
	}
	return platform.FindCLIInHostPath("pi", "")
}
