package kiro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Release lookup, install, update and uninstall of the Kiro CLI. Install and
// update run the official installer; it always installs the current release.

// manifestURL is a variable so tests can point it at a local server.
var manifestURL = "https://prod.download.cli.kiro.dev/stable/latest/manifest.json"

// installTimeout bounds the official installer (download plus setup).
var installTimeout = 10 * time.Minute

var httpClient = &http.Client{Timeout: 10 * time.Second}

type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tagName"`
	PublishedAt string `json:"publishedAt"`
	Prerelease  bool   `json:"prerelease"`
}

type installProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit("kiro-cli:install-progress", installProgress{Stage: stage, Message: message, Percent: percent})
}

// availableVersions returns the current stable release as the only entry, or
// none when the manifest is unavailable.
func availableVersions(ctx context.Context) ([]ReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "jean-desktop")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Kiro manifest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return []ReleaseInfo{}, nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read Kiro manifest: %v", err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("Failed to parse Kiro manifest: %v", err)
	}
	version, ok := manifest["version"].(string)
	if !ok {
		version = "latest"
	}
	version = strings.TrimLeft(version, "v")
	return []ReleaseInfo{{
		Version:    version,
		TagName:    version,
		Prerelease: strings.Contains(version, "-"),
	}}, nil
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "latest" {
		return true, nil
	}
	releases, err := availableVersions(ctx)
	if err != nil {
		return false, err
	}
	for _, release := range releases {
		if release.Version == version {
			return true, nil
		}
	}
	return false, nil
}

func runningSessionsError(action string) error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	verb := "sessions are"
	if count == 1 {
		verb = "session is"
	}
	return fmt.Errorf("Cannot %s Kiro CLI while %d %s running. Please stop all active sessions first.", action, count, verb)
}

// install runs the official installer (action "install" or "update"): on
// the host, or inside the distro in WSL mode.
func install(_ context.Context, rt *core.Runtime, action string) error {
	if err := runningSessionsError(action); err != nil {
		return err
	}
	if !hostCanRunInstaller() {
		return errors.New("The Kiro CLI installer needs a Unix shell. Enable WSL mode to install Kiro CLI on Windows.")
	}
	emitProgress(rt, "starting", "Preparing Kiro CLI installation", 5)
	command := installCommand()
	emitProgress(rt, "installing", "Running the Kiro CLI installer", 30)
	out, err := runWithTimeout(platform.WSLAwareCommand(command.Command, "", command.Args...), installTimeout)
	if err != nil {
		return fmt.Errorf("Failed to run Kiro CLI installer: %v", err)
	}
	if out == nil {
		return errors.New("Kiro CLI installer timed out")
	}
	if !out.success {
		detail := strings.TrimSpace(stripANSI(string(out.stderr)))
		if detail == "" {
			detail = strings.TrimSpace(stripANSI(string(out.stdout)))
		}
		if detail == "" {
			return errors.New("Kiro CLI installer failed. Run it manually to diagnose.")
		}
		return fmt.Errorf("Kiro CLI installer failed: %s", lastLines(detail, 5))
	}
	emitProgress(rt, "complete", "Kiro CLI installed", 100)
	return nil
}

// lastLines keeps the last n lines of text.
func lastLines(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// uninstall removes the Jean-managed Kiro CLI. A PATH install from the
// official installer is left alone.
func uninstall(rt *core.Runtime) error {
	if err := runningSessionsError("uninstall"); err != nil {
		return err
	}
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemoveFile(wsl.Distro, unixPath); err != nil {
			return fmt.Errorf("Failed to remove Kiro CLI from WSL: %v", err)
		}
		return nil
	}
	if err := os.RemoveAll(CLIDir(rt)); err != nil {
		return fmt.Errorf("Failed to remove Kiro CLI directory: %v", err)
	}
	return nil
}
