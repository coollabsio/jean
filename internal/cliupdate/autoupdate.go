package cliupdate

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/updatenotice"
)

// Auto-update runs in the server that owns the installs, so it also works for
// a headless server that no app is connected to.

const (
	autoUpdateFirstDelay = 30 * time.Second
	autoUpdateInterval   = time.Hour
)

// managedCLI is one CLI that Jean can install, and the commands that do it.
type managedCLI struct {
	id, name                          string
	source                            func(*preferences.AppPreferences) string
	status, detect, versions, install string
}

var managedCLIs = []managedCLI{
	{"claude", "Claude CLI", func(p *preferences.AppPreferences) string { return p.ClaudeCLISource },
		"check_claude_cli_installed", "detect_claude_in_path", "get_available_cli_versions", "install_claude_cli"},
	{"gh", "GitHub CLI", func(p *preferences.AppPreferences) string { return p.GHCLISource },
		"check_gh_cli_installed", "detect_gh_in_path", "get_available_gh_versions", "install_gh_cli"},
	{"codex", "Codex CLI", func(p *preferences.AppPreferences) string { return p.CodexCLISource },
		"check_codex_cli_installed", "detect_codex_in_path", "get_available_codex_versions", "install_codex_cli"},
	{"opencode", "OpenCode CLI", func(p *preferences.AppPreferences) string { return p.OpencodeCLISource },
		"check_opencode_cli_installed", "detect_opencode_in_path", "get_available_opencode_versions", "install_opencode_cli"},
	{"pi", "PI CLI", func(p *preferences.AppPreferences) string { return p.PiCLISource },
		"check_pi_cli_installed", "detect_pi_in_path", "get_available_pi_versions", "install_pi_cli"},
	{"coderabbit", "CodeRabbit CLI", func(p *preferences.AppPreferences) string { return p.CoderabbitCLISource },
		"check_coderabbit_cli_installed", "detect_coderabbit_in_path", "get_available_coderabbit_versions", "install_coderabbit_cli"},
	{"commandcode", "Command Code CLI", func(p *preferences.AppPreferences) string { return p.CommandcodeCLISource },
		"check_commandcode_cli_installed", "detect_commandcode_in_path", "get_available_commandcode_versions", "install_commandcode_cli"},
	{"grok", "Grok CLI", func(p *preferences.AppPreferences) string { return p.GrokCLISource },
		"check_grok_cli_installed", "detect_grok_in_path", "get_available_grok_versions", "install_grok_cli"},
	{"devin", "Devin CLI", func(p *preferences.AppPreferences) string { return p.DevinCLISource },
		"check_devin_cli_installed", "detect_devin_in_path", "get_available_devin_versions", "install_devin_cli"},
}

// CLIUpdate is a newer release of an installed CLI (list_cli_updates).
type CLIUpdate struct {
	Type           string `json:"type"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	// CLISource is "jean" for an install that Jean manages, else "path".
	CLISource      string  `json:"cliSource"`
	CLIPath        *string `json:"cliPath"`
	PackageManager *string `json:"packageManager"`
}

type cliStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

type pathDetection struct {
	Found   bool    `json:"found"`
	Version *string `json:"version"`
	Path    *string `json:"path"`
	// The CLIs do not agree on the name of this field.
	PackageManager      *string `json:"package_manager"`
	PackageManagerCamel *string `json:"packageManager"`
}

type release struct {
	Version    string `json:"version"`
	Prerelease bool   `json:"prerelease"`
}

func init() {
	core.Command("list_cli_updates", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]CLIUpdate, error) {
		return ListCLIUpdates(ctx, rt)
	})
	var cancel context.CancelFunc
	core.OnStart(func(rt *core.Runtime) {
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		go runAutoUpdates(ctx, rt)
	})
	core.OnStop(func(*core.Runtime) {
		if cancel != nil {
			cancel()
		}
	})
}

func runAutoUpdates(ctx context.Context, rt *core.Runtime) {
	// Tool id → release that failed to install. Jean does not try that
	// release again until it restarts.
	failed := map[string]string{}
	timer := time.NewTimer(autoUpdateFirstDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		autoUpdateTools(ctx, rt, failed)
		timer.Reset(autoUpdateInterval)
	}
}

func autoUpdateTools(ctx context.Context, rt *core.Runtime, failed map[string]string) {
	prefs, err := preferences.Read(rt)
	if err != nil || !prefs.AutoUpdateAIBackends {
		return
	}
	for _, cli := range managedCLIs {
		if ctx.Err() != nil {
			return
		}
		// Jean never updates a disabled backend or a CLI that the user installed.
		if cli.source(&prefs) != "jean" || slices.Contains(prefs.DisabledBackends, cli.id) {
			continue
		}
		due, err := findCLIUpdate(ctx, rt, cli, &prefs)
		if err != nil {
			log.Printf("Auto-update: cannot check %s: %v", cli.id, err)
			continue
		}
		if due == nil || due.CLISource != "jean" {
			continue
		}
		update(rt, failed, cli.id, cli.name, due.LatestVersion, func() error {
			return runCommand(ctx, rt, cli.install, map[string]string{"version": due.LatestVersion}, nil)
		})
	}
	if prefs.AgentBrowserEnabled && ctx.Err() == nil {
		autoUpdateAgentBrowser(ctx, rt, failed)
	}
}

func autoUpdateAgentBrowser(ctx context.Context, rt *core.Runtime, failed map[string]string) {
	// The check offers only releases that are 3+ days old, and the install
	// verifies the npm provenance.
	var status struct {
		ManagedInstall  bool    `json:"managedInstall"`
		LatestVersion   *string `json:"latestVersion"`
		UpdateAvailable bool    `json:"updateAvailable"`
	}
	if err := runCommand(ctx, rt, "check_agent_browser_update", nil, &status); err != nil {
		log.Printf("Auto-update: cannot check agent-browser: %v", err)
		return
	}
	if !status.ManagedInstall || !status.UpdateAvailable || status.LatestVersion == nil {
		return
	}
	update(rt, failed, "agent-browser", "Agent Browser", *status.LatestVersion, func() error {
		if err := runCommand(ctx, rt, "install_agent_browser", nil, nil); err != nil {
			return err
		}
		return runCommand(ctx, rt, "install_agent_browser_mcp", nil, nil)
	})
}

// update installs version, unless it failed before, and publishes the result.
func update(rt *core.Runtime, failed map[string]string, id, name, version string, install func() error) {
	if failed[id] == version {
		return
	}
	label := strings.TrimPrefix(version, "v")
	if err := install(); err != nil {
		log.Printf("Auto-update of %s to %s failed: %v", id, version, err)
		// Some installs refuse to run next to a session. Try again later.
		if len(registry.RunningSessions()) > 0 {
			return
		}
		failed[id] = version
		updatenotice.Publish(rt, id, fmt.Sprintf("%s update to v%s failed: %v", name, label, err), true)
		return
	}
	updatenotice.Publish(rt, id, fmt.Sprintf("%s updated to v%s", name, label), false)
}

// ListCLIUpdates finds the newer releases of the installed CLIs, for the user
// to install. A CLI that cannot be checked is left out.
func ListCLIUpdates(ctx context.Context, rt *core.Runtime) ([]CLIUpdate, error) {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return nil, err
	}
	found := make([]*CLIUpdate, len(managedCLIs))
	var wg sync.WaitGroup
	for i, cli := range managedCLIs {
		if slices.Contains(prefs.DisabledBackends, cli.id) {
			continue
		}
		wg.Go(func() {
			var err error
			if found[i], err = findCLIUpdate(ctx, rt, cli, &prefs); err != nil {
				log.Printf("Cannot check %s for updates: %v", cli.id, err)
			}
		})
	}
	wg.Wait()
	updates := []CLIUpdate{}
	for _, u := range found {
		if u != nil {
			updates = append(updates, *u)
		}
	}
	return updates, nil
}

// findCLIUpdate returns the newer release of a CLI, or nil when it is not
// installed or up to date.
func findCLIUpdate(ctx context.Context, rt *core.Runtime, cli managedCLI, prefs *preferences.AppPreferences) (*CLIUpdate, error) {
	var status cliStatus
	if err := runCommand(ctx, rt, cli.status, nil, &status); err != nil {
		return nil, err
	}
	var onPath pathDetection
	if err := runCommand(ctx, rt, cli.detect, nil, &onPath); err != nil {
		return nil, err
	}
	u := CLIUpdate{Type: cli.id, CLISource: "path", PackageManager: cmp.Or(onPath.PackageManager, onPath.PackageManagerCamel)}
	switch {
	case status.Installed && status.Version != nil:
		u.CurrentVersion, u.CLIPath = *status.Version, status.Path
		// The resolver can fall back to PATH even with Jean selected.
		usesPath := onPath.Found && status.Path != nil && onPath.Path != nil && *status.Path == *onPath.Path
		if cli.source(prefs) == "jean" && !usesPath {
			u.CLISource = "jean"
		}
	case onPath.Found && onPath.Version != nil:
		u.CurrentVersion, u.CLIPath = *onPath.Version, onPath.Path
	default:
		return nil, nil
	}
	var releases []release
	if err := runCommand(ctx, rt, cli.versions, nil, &releases); err != nil {
		return nil, err
	}
	// OpenCode 2.x has another API and config than 1.x, so an update never
	// moves an install to another major version.
	u.LatestVersion = latestStableUpdate(releases, u.CurrentVersion, cli.id == "opencode")
	if u.LatestVersion == "" {
		return nil, nil
	}
	return &u, nil
}

// latestStableUpdate returns the newest stable release when it is newer than
// installed, else "". releases are newest first. With sameMajor, releases of
// another major version are skipped.
func latestStableUpdate(releases []release, installed string, sameMajor bool) string {
	current := parseVersion(installed)
	for _, r := range releases {
		candidate := parseVersion(r.Version)
		if r.Prerelease || (sameMajor && candidate[0] != current[0]) {
			continue
		}
		if slices.Compare(candidate, current) > 0 {
			return r.Version
		}
		return ""
	}
	return ""
}

// parseVersion returns the numbers before any "-". It has at least three, so
// 1.2 and 1.2.0 are equal.
func parseVersion(version string) []int {
	main, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	parts := make([]int, 0, 3)
	for _, field := range strings.Split(main, ".") {
		n, _ := strconv.Atoi(field)
		parts = append(parts, n)
	}
	for len(parts) < 3 {
		parts = append(parts, 0)
	}
	return parts
}

// runCommand runs a registered command, so this package does not import each CLI.
func runCommand(ctx context.Context, rt *core.Runtime, command string, args, result any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	out, err := core.Dispatch(ctx, rt, command, raw)
	if err != nil || result == nil {
		return err
	}
	return json.Unmarshal(out, result)
}
