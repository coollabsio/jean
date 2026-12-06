package opinionated

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// PluginStatus is the status of one opinionated plugin (snake_case JSON).
type PluginStatus struct {
	Installed         bool                  `json:"installed"`
	Version           *string               `json:"version"`
	InstallSupported  bool                  `json:"install_supported"`
	UnsupportedReason *string               `json:"unsupported_reason,omitempty"`
	Backends          []BackendPluginStatus `json:"backends,omitzero"`
	// Newest upstream release, when Jean can check it (RTK, pstack, Caveman).
	LatestVersion *string `json:"latest_version,omitempty"`
	// Installed release of a versioned skill pack (pstack, Caveman). For these
	// packs Version lists the covered backends instead.
	InstalledVersion *string `json:"installed_version,omitempty"`
}

// BackendPluginStatus is one backend row of a PluginStatus.
type BackendPluginStatus struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Installed bool   `json:"installed"`
}

type pluginArgs struct {
	PluginName string `json:"pluginName"`
}

func init() {
	pluginCommand("check_opinionated_plugin_status", CheckPluginStatus)
	pluginCommand("install_opinionated_plugin", InstallPlugin)
	pluginCommand("uninstall_opinionated_plugin", UninstallPlugin)

	core.OnStart(func(rt *core.Runtime) {
		go func() {
			if _, err := CleanupDisallowedSkillsOnStartup(); err != nil {
				log.Printf("Failed to clean disallowed opinionated skills: %v", err)
			}
			if _, err := SyncNativeBackendSkillsOnStartup(); err != nil {
				log.Printf("Failed to sync native backend skills: %v", err)
			}
		}()
		go RetireCLIProxyAPIOnStartup(context.Background(), rt)
	})
}

// pluginCommand registers a command that takes one `pluginName` string. An
// absent field fails with "Missing field", a null or non-string one with
// "Invalid field".
func pluginCommand[R any](name string, fn func(context.Context, *core.Runtime, string) (R, error)) {
	core.Register(name, func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		value, ok := fields["pluginName"]
		if !ok {
			return nil, errors.New("Missing field: pluginName")
		}
		var pluginName string
		if err := json.Unmarshal(value, &pluginName); err != nil || string(value) == "null" {
			detail := "invalid type: null, expected a string"
			if err != nil {
				detail = err.Error()
			}
			return nil, fmt.Errorf("Invalid field 'pluginName': %s", detail)
		}
		return fn(ctx, rt, pluginName)
	})
}

// CheckPluginStatus backs the check_opinionated_plugin_status command.
func CheckPluginStatus(ctx context.Context, rt *core.Runtime, pluginName string) (PluginStatus, error) {
	switch pluginName {
	case "rtk":
		return checkRTKStatus(ctx, rt)
	case "caveman", "pstack":
		return checkVersionedPackStatus(ctx, rt, pluginName)
	case "superpowers", "tstack", "security-audit":
		return checkPackStatus(rt, pluginName)
	}
	return PluginStatus{}, fmt.Errorf("Unknown plugin: %s", pluginName)
}

// InstallPlugin backs the install_opinionated_plugin command.
func InstallPlugin(ctx context.Context, rt *core.Runtime, pluginName string) (string, error) {
	switch pluginName {
	case "rtk":
		return installRTK(ctx, rt)
	case "caveman":
		return installCaveman(ctx, rt)
	case "superpowers":
		return installSuperpowers(rt)
	case "pstack":
		return installPstack(ctx, rt)
	case "tstack":
		return installCopiedSkillPack(tstackPack)
	case "security-audit":
		return installCopiedSkillPack(securityAuditPack)
	}
	return "", fmt.Errorf("Unknown plugin: %s", pluginName)
}

// UninstallPlugin backs the uninstall_opinionated_plugin command.
func UninstallPlugin(_ context.Context, rt *core.Runtime, pluginName string) (string, error) {
	switch pluginName {
	case "caveman":
		return uninstallFromHome("Caveman", uninstallCavemanFromHome)
	case "superpowers":
		return uninstallFromHome("Superpowers", uninstallSuperpowersFromHome)
	case "pstack":
		return uninstallPstack(rt)
	case "tstack":
		return uninstallCopiedSkillPack(tstackPack)
	case "security-audit":
		return uninstallCopiedSkillPack(securityAuditPack)
	case "rtk":
		return "", errors.New("RTK is a system-wide CLI; uninstall it with your package manager")
	}
	return "", fmt.Errorf("Unknown plugin: %s", pluginName)
}

// uninstallFromHome runs remove against the home dir and words the result the
// way uninstall_caveman / uninstall_superpowers do.
func uninstallFromHome(label string, remove func(home string) ([]string, error)) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	removed, err := remove(home)
	if err != nil {
		return "", err
	}
	if len(removed) == 0 {
		return label + " was not installed", nil
	}
	suffix := "s"
	if len(removed) == 1 {
		suffix = ""
	}
	return fmt.Sprintf("%s uninstalled from %d location%s", label, len(removed), suffix), nil
}

// checkVersionedPackStatus covers caveman and pstack: backend coverage plus
// the installed and newest release.
func checkVersionedPackStatus(ctx context.Context, rt *core.Runtime, pluginID string) (PluginStatus, error) {
	status, err := checkPackStatus(rt, pluginID)
	if err != nil {
		return status, err
	}
	home, _ := homeDir()
	status.InstalledVersion, status.LatestVersion = pluginVersions(ctx, home, pluginID, status.Version != nil)
	return status, nil
}

// checkPackStatus is the status of a skill pack: installed when every
// detected backend is covered; Version lists the covered backends.
func checkPackStatus(rt *core.Runtime, pluginID string) (PluginStatus, error) {
	home, err := homeDir()
	if err != nil {
		return PluginStatus{}, err
	}
	statuses := backendStatuses(home, pluginID)
	var covered []string
	for _, s := range statuses {
		if s.Installed {
			covered = append(covered, s.ID)
		}
	}
	var version *string
	if len(covered) > 0 {
		joined := strings.Join(covered, ", ")
		version = &joined
	}
	return PluginStatus{
		Installed:        statusInstalled(covered, detectedJeanBackends(rt)),
		Version:          version,
		InstallSupported: true,
		Backends:         statuses,
	}, nil
}

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("Cannot determine home directory")
	}
	return home, nil
}

var versionPattern = regexp.MustCompile(`(\d+\.\d+(?:\.\d+)?)`)

// extractVersion returns the first dotted version number in s, or nil.
func extractVersion(s string) *string {
	m := versionPattern.FindString(s)
	if m == "" {
		return nil
	}
	return &m
}
