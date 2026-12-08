package opinionated

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const cavemanUnixInstallURL = "https://raw.githubusercontent.com/JuliusBrussee/caveman/main/install.sh"

func cavemanUnixInstallCommand(backends []string) string {
	var only strings.Builder
	for _, b := range backends {
		only.WriteString(" --only " + b)
	}
	return "curl -fsSL " + cavemanUnixInstallURL + " | bash -s -- --non-interactive" + only.String()
}

func installCaveman(ctx context.Context, rt *core.Runtime) (string, error) {
	latest := fetchLatestPluginVersion(ctx, "caveman")
	detected := detectedJeanBackends(rt)
	var native []string
	for _, b := range detected {
		switch b {
		case "claude", "codex", "opencode", "cursor":
			native = append(native, b)
		}
	}
	// Headless Linux servers may use Jean-managed backends the Caveman
	// installer cannot see. Codex is a reliable seed install that Jean mirrors
	// to every backend.
	if runtime.GOOS == "linux" && len(native) == 0 {
		native = append(native, "codex")
	}

	if len(native) > 0 {
		var cmd *exec.Cmd
		if runtime.GOOS != "windows" {
			cmd = platform.SilentCommand("sh", "-c", cavemanUnixInstallCommand(native))
		} else {
			args := []string{"-y", "github:JuliusBrussee/caveman", "--", "--non-interactive", "--with-init"}
			for _, b := range native {
				args = append(args, "--only", b)
			}
			// Windows ships npx.cmd, which is not directly launchable.
			cmd = platform.PathToolCommand("npx", args...)
		}
		out, err := runOutput(cmd)
		if err != nil {
			return "", fmt.Errorf("Failed to run Caveman installer: %v", err)
		}
		if !out.success {
			detail := strings.TrimSpace(string(out.stderr))
			if detail == "" {
				detail = strings.TrimSpace(string(out.stdout))
			}
			return "", fmt.Errorf("Failed to install Caveman: %s", detail)
		}
	}

	home, err := homeDir()
	if err != nil {
		return "", err
	}
	// The installer skips an installed Claude plugin, so update it here.
	if slices.Contains(detected, "claude") && claudePluginVersion(home, "caveman") != nil {
		updateMarketplacePlugin(claude.ResolveBinary(rt), claudePluginCLI, cavemanMarketplace, cavemanPlugin)
	}
	writePluginVersionMarker(home, "caveman", latest)

	var warnings []string
	if _, err := mirrorCavemanToJeanGlobalBackends(home, backendIDs()); err != nil {
		warnings = append(warnings, err.Error())
	}

	var installed, missing []string
	for _, s := range backendStatuses(home, "caveman") {
		if s.Installed {
			installed = append(installed, s.Label)
		} else {
			missing = append(missing, s.Label)
		}
	}
	if len(missing) == 0 {
		return "Caveman installed for Jean backends: " + strings.Join(installed, ", "), nil
	}
	installedText := "none"
	if len(installed) > 0 {
		installedText = strings.Join(installed, ", ")
	}
	message := fmt.Sprintf("Caveman partially installed. Installed: %s. Missing: %s", installedText, strings.Join(missing, ", "))
	return withWarnings(message, warnings), nil
}

// findCavemanSkillDir finds an installed Caveman skill to mirror.
func findCavemanSkillDir(home string) (string, bool) {
	for _, skillsDir := range []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".codex", "skills"),
		filepath.Join(opencodeConfigDir(home), "skills"),
		filepath.Join(home, ".cursor", "skills-cursor"),
		filepath.Join(home, ".grok", "skills"),
		jeanGlobalBackendSkillsDir(home, "pi"),
		jeanGlobalBackendSkillsDir(home, "commandcode"),
		jeanGlobalBackendSkillsDir(home, "grok"),
	} {
		for _, e := range readDir(skillsDir) {
			path := filepath.Join(skillsDir, e.Name())
			if hasSkillFile(path) && strings.Contains(strings.ToLower(e.Name()), "caveman") {
				return path, true
			}
		}
	}
	return "", false
}

// cavemanSkillSources is the Caveman pack: the primary skill dir plus its
// siblings (caveman-*, cavecrew) in the same parent dir.
func cavemanSkillSources(source string) []string {
	var sources []string
	if hasSkillFile(source) {
		sources = append(sources, source)
	}
	parent := filepath.Dir(source)
	for _, e := range readDir(parent) {
		path := filepath.Join(parent, e.Name())
		if slices.Contains(sources, path) {
			continue
		}
		name := strings.ToLower(e.Name())
		if hasSkillFile(path) && (strings.Contains(name, "caveman") || name == "cavecrew") {
			sources = append(sources, path)
		}
	}
	return sources
}

func mirrorCavemanToJeanGlobalBackends(home string, backends []string) (int, error) {
	source, ok := findCavemanSkillDir(home)
	if !ok {
		return 0, errors.New("No installed Caveman skill directory found to mirror globally")
	}
	return mirrorCavemanSourceToJeanGlobalBackends(source, home, backends)
}

// mirrorCavemanSourceToJeanGlobalBackends copies the Caveman pack to each
// backend's Jean-global dir and, when it differs, its native skill dir.
func mirrorCavemanSourceToJeanGlobalBackends(source, home string, backends []string) (int, error) {
	sources := cavemanSkillSources(source)
	if len(sources) == 0 {
		return 0, fmt.Errorf("No Caveman skill files found under %s", source)
	}
	copied := 0
	for _, b := range backends {
		jeanDir := jeanGlobalBackendSkillsDir(home, b)
		targets := []string{jeanDir}
		if native, ok := backendSkillsDir(home, b); ok && native != jeanDir {
			targets = append(targets, native)
		}
		for _, dir := range targets {
			for _, src := range sources {
				if err := copyDirReplace(src, filepath.Join(dir, filepath.Base(src))); err != nil {
					return copied, err
				}
				copied++
			}
		}
	}
	return copied, nil
}

func uninstallCavemanFromHome(home string) ([]string, error) {
	var r removal
	r.do(func(rm *[]string) error { return removeClaudePluginRegistration(home, "caveman", rm) })
	r.do(func(rm *[]string) error { return removeClaudePluginMarkers(home, "caveman", rm) })
	r.skills(filepath.Join(home, ".codex", "skills"), "caveman")
	opencodeDir := opencodeConfigDir(home)
	r.skills(filepath.Join(opencodeDir, "skills"), "caveman")
	r.path(filepath.Join(opencodeDir, "plugins", "caveman"))
	r.path(filepath.Join(opencodeDir, "commands", "caveman.md"))
	r.skills(filepath.Join(home, ".cursor", "skills-cursor"), "caveman")
	r.path(filepath.Join(home, ".cursor", "rules", "caveman.mdc"))
	// Grok CLI discovers skills from ~/.grok/skills, not Jean's global mirror.
	r.skills(filepath.Join(home, ".grok", "skills"), "caveman")
	// The Caveman pack also ships cavecrew as a sibling skill.
	r.skills(filepath.Join(home, ".grok", "skills"), "cavecrew")
	for _, b := range installableBackends {
		r.skills(jeanGlobalBackendSkillsDir(home, b.id), "caveman")
		r.skills(jeanGlobalBackendSkillsDir(home, b.id), "cavecrew")
	}
	return r.result()
}
