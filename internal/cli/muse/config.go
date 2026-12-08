package muse

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	// CLIDirName is the Jean-managed install directory under the app data dir.
	CLIDirName = "muse-cli"
	// ManagedCLIBinaryName is the bash launcher the official installer
	// writes next to the versioned muse-bin-<version> binary. The launcher is
	// the stable entrypoint.
	ManagedCLIBinaryName = "muse"
	// ProviderEnv overrides the serve/exec provider (for example "echo") so
	// the whole app can be smoke-tested offline.
	ProviderEnv = "JEAN_MUSE_PROVIDER"
	// DefaultModelID is the server's default model.
	DefaultModelID = "muse/default"
)

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Muse CLI directory: %v", err)
	}
	return dir, nil
}

// CLIBinaryPath is the Jean-managed muse launcher.
func CLIBinaryPath(rt *core.Runtime) string { return filepath.Join(cliDir(rt), ManagedCLIBinaryName) }

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceJean
	sourcePath
)

// readSourcePreference reads muse_cli_source straight from preferences.json.
// Any present value other than "path" means Jean.
func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	value, ok := prefs["muse_cli_source"]
	if !ok {
		return sourceMissing
	}
	var source string
	if json.Unmarshal(value, &source) == nil && source == "path" {
		return sourcePath
	}
	return sourceJean
}

// FindSystemBinary finds muse on PATH, skipping the Jean-managed launcher,
// else the installer's default ~/.local/bin/muse.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	managed, _ := filepath.EvalSymlinks(CLIBinaryPath(rt))
	if found := platform.DetectCLIInPath("muse", managed, ""); found.Path != "" {
		return found.Path, true
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	path := filepath.Join(home, ".local", "bin", "muse")
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, true
	}
	return "", false
}

// ResolveBinary mirrors muse_cli::resolve_cli_binary. In WSL mode it is the
// distro's muse. Otherwise an explicit "path" source uses PATH, a missing
// source prefers PATH, and "jean" uses the managed launcher. It falls back to
// the bare name "muse".
func ResolveBinary(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if path, ok := platform.WSLWhich(wsl.Distro, "muse", ""); ok {
			return path
		}
		return "muse"
	}
	system, systemFound := FindSystemBinary(rt)
	switch readSourcePreference(rt) {
	case sourcePath:
		if systemFound {
			return system
		}
		return "muse"
	case sourceMissing:
		if systemFound {
			return system
		}
	}
	if managed := CLIBinaryPath(rt); platform.Exists(managed) {
		return managed
	}
	return "muse"
}

// BinaryExists reports whether an absolute path exists or a bare name is on
// PATH.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) {
		return platform.Exists(path)
	}
	_, err := exec.LookPath(path)
	return err == nil
}

// ConfigDir is $XDG_CONFIG_HOME/muse, default ~/.config/muse. It returns ""
// when neither is known.
func ConfigDir() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "muse")
}

// SettingsPath is Muse's settings.json (MCP servers live there), or "".
func SettingsPath() string { return inConfigDir("settings.json") }

// AuthPath is Muse's auth.json, or "".
func AuthPath() string { return inConfigDir("auth.json") }

func inConfigDir(name string) string {
	if dir := ConfigDir(); dir != "" {
		return filepath.Join(dir, name)
	}
	return ""
}

// ProviderOverride is the trimmed JEAN_MUSE_PROVIDER value, or "".
func ProviderOverride() string { return strings.TrimSpace(os.Getenv(ProviderEnv)) }

// Model strips the "muse/" prefix. "" or "default" means the server default
// and returns "".
func Model(model string) string {
	model = strings.TrimPrefix(model, "muse/")
	if model == "default" {
		return ""
	}
	return model
}

// ReasoningEffort passes a Jean effort through only when Muse's closed tier
// vocabulary has it; otherwise it returns "".
func ReasoningEffort(effort string) string {
	switch effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return effort
	}
	return ""
}

// Mode is how one Jean execution mode maps onto `muse serve` and MSP
// session params.
type Mode struct {
	PermissionProfile string
	// ApprovalMode is "" when the session sets none.
	ApprovalMode   string
	DisableSandbox bool
	// AutoApprove answers approval/request with approve; plan mode denies.
	AutoApprove bool
}

// ModeFor mirrors muse_mode. "" means no mode, which is build.
func ModeFor(mode string) Mode {
	switch mode {
	case "yolo":
		return Mode{PermissionProfile: ":unrestricted", DisableSandbox: true, AutoApprove: true}
	case "", "build", "auto", "supervised":
		return Mode{PermissionProfile: ":ask-me", ApprovalMode: "allowAll", AutoApprove: true}
	}
	return Mode{PermissionProfile: ":read-only"}
}
