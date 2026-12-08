package codex

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// cleanVersion turns "codex-cli 0.104.0" or "v0.104.0" into "0.104.0"; nil
// when nothing is left.
func cleanVersion(raw string) *string {
	fields := strings.Fields(raw)
	last := raw
	if len(fields) > 0 {
		last = fields[len(fields)-1]
	}
	return core.OptionalString(strings.TrimLeft(last, "v"))
}

func bubblewrapInstallHint() string {
	switch {
	case platform.Exists("/etc/debian_version"):
		return "Codex sandbox requires bubblewrap. Install it with: sudo apt install bubblewrap"
	case platform.Exists("/etc/fedora-release") || platform.Exists("/etc/redhat-release"):
		return "Codex sandbox requires bubblewrap. Install it with: sudo dnf install bubblewrap"
	case platform.Exists("/etc/arch-release"):
		return "Codex sandbox requires bubblewrap. Install it with: sudo pacman -S bubblewrap"
	}
	return "Codex sandbox requires bubblewrap (bwrap). Install it via your package manager (e.g. `sudo apt install bubblewrap` on Debian/Ubuntu)."
}

// hostSandboxStatus reports whether Codex on a Linux host finds bubblewrap:
// on PATH, or bundled as codex-resources/bwrap next to the binary.
func hostSandboxStatus(binaryPath string) (*bool, *string) {
	if runtime.GOOS != "linux" {
		return nil, nil
	}
	if platform.SilentCommand("bwrap", "--version").Run() == nil {
		return core.Ptr(true), nil
	}
	if info, err := os.Stat(filepath.Join(filepath.Dir(binaryPath), "codex-resources", "bwrap")); err == nil && info.Mode().IsRegular() {
		return core.Ptr(true), nil
	}
	return core.Ptr(false), core.Ptr(bubblewrapInstallHint())
}

func wslSandboxStatus(distro, binaryPath string) (*bool, *string) {
	if platform.CheckWSLTool(distro, "bwrap") {
		return core.Ptr(true), nil
	}
	if platform.WSLFileExecutable(distro, path.Dir(binaryPath)+"/codex-resources/bwrap") {
		return core.Ptr(true), nil
	}
	return core.Ptr(false), core.Ptr("Codex sandbox requires bubblewrap inside WSL. Install it with: sudo apt install bubblewrap (or your distro's equivalent).")
}

// wslToolInstalled checks a resolved Codex path (or bare tool name) inside WSL.
func wslToolInstalled(distro, tool string) bool {
	if strings.HasPrefix(tool, "/") {
		return platform.WSLFileExecutable(distro, tool)
	}
	return platform.CheckWSLTool(distro, tool)
}

// CheckInstalled reports whether the resolved Codex binary exists, its
// version, and (Linux/WSL) sandbox readiness (check_codex_cli_installed).
func CheckInstalled(_ context.Context, rt *core.Runtime) (Status, error) {
	binary, err := resolveBinary(rt)
	if err != nil {
		return Status{}, err
	}

	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !wslToolInstalled(wsl.Distro, binary) {
			return Status{}, nil
		}
		raw, _ := platform.WSLToolVersion(wsl.Distro, binary)
		ready, message := wslSandboxStatus(wsl.Distro, binary)
		return Status{Installed: true, Version: cleanVersion(raw), Path: &binary, SandboxReady: ready, SandboxMessage: message}, nil
	}

	if !platform.Exists(binary) {
		return Status{}, nil
	}
	var version *string
	if stdout, _, ok, err := runCommand(platform.CLICommand(binary, "", "--version")); err == nil && ok {
		// `codex --version` prints "codex-cli 0.104.0" or just "0.104.0".
		if trimmed := strings.TrimSpace(stdout); trimmed != "" {
			fields := strings.Fields(trimmed)
			version = core.Ptr(strings.TrimLeft(fields[len(fields)-1], "v"))
		}
	}
	ready, message := hostSandboxStatus(binary)
	return Status{Installed: true, Version: version, Path: &binary, SandboxReady: ready, SandboxMessage: message}, nil
}

// CheckAuth runs `codex login status` (check_codex_cli_auth).
func CheckAuth(_ context.Context, rt *core.Runtime) (AuthStatus, error) {
	binary, err := resolveBinary(rt)
	if err != nil {
		return AuthStatus{}, err
	}
	wsl := platform.GetWSLConfig()
	if !wsl.Enabled && !platform.Exists(binary) {
		return AuthStatus{Error: core.Ptr("Codex CLI not installed")}, nil
	}
	if wsl.Enabled && !wslToolInstalled(wsl.Distro, binary) {
		return AuthStatus{Error: core.Ptr("Codex CLI not installed inside WSL")}, nil
	}

	_, stderr, ok, err := runCommand(platform.WSLAwareCommand(binary, "", "login", "status"))
	if err != nil {
		return AuthStatus{}, fmt.Errorf("Failed to execute Codex CLI: %v", err)
	}
	if ok {
		return AuthStatus{Authenticated: true}, nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = "Not authenticated"
	}
	return AuthStatus{Error: &msg}, nil
}

// DetectInPath finds a system Codex, skipping the Jean-managed binary
// (detect_codex_in_path).
func DetectInPath(_ context.Context, rt *core.Runtime) (PathDetection, error) {
	managedWSL := ""
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managedWSL, _ = wslBinaryPath(wsl.Distro)
	}
	d := platform.DetectCLIInPath("codex", canonicalize(BinaryPath(rt)), managedWSL)
	if !d.Found {
		return PathDetection{}, nil
	}
	return PathDetection{
		Found:          true,
		Path:           core.OptionalString(d.Path),
		Version:        cleanVersion(d.Version),
		PackageManager: core.OptionalString(d.PackageManager),
	}, nil
}
