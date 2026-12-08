package opinionated

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Claude Code/Codex/Pi port of cursor/plugins pstack. The upstream skills use
// Cursor-only tool names and paths, so Jean installs the port instead.
const pstackRepoURL = "https://github.com/michael-denyer/pstack-claude"

func skipSetupPstack(name string) bool { return name == "setup-pstack" }

func copyPstackSkills(source, target string) (int, error) {
	return copySkillDirs(source, target, "pstack skills dir", skipSetupPstack)
}

func pstackSkillNames(source string) ([]string, error) {
	return skillDirNames(source, "pstack skills dir", skipSetupPstack)
}

func pstackManifestPath(home string) string {
	return filepath.Join(home, ".jean", "opinionated", "pstack-skills.txt")
}

// clonePstackSkillsDir sparse-clones plugins/pstack/skills into a temp dir.
func clonePstackSkillsDir() (string, error) {
	temp, err := os.MkdirTemp("", "jean-pstack-")
	if err != nil {
		return "", fmt.Errorf("Failed to create pstack temp dir %q: %v", os.TempDir(), err)
	}
	repo := filepath.Join(temp, "pstack-claude")
	out, err := runOutput(platform.SilentCommand("git", "clone", "--depth", "1", "--filter=blob:none", "--sparse", pstackRepoURL, repo))
	if err != nil {
		return "", fmt.Errorf("Failed to run git clone for pstack: %v", err)
	}
	if !out.success {
		return "", errors.New(commandFailureMessage("Failed to clone pstack", out))
	}
	sparse := platform.SilentCommand("git", "sparse-checkout", "set", "plugins/pstack/skills")
	sparse.Dir = repo
	out, err = runOutput(sparse)
	if err != nil {
		return "", fmt.Errorf("Failed to configure the pstack sparse checkout: %v", err)
	}
	if !out.success {
		return "", errors.New(commandFailureMessage("Failed to fetch the pstack directory", out))
	}
	skills := filepath.Join(repo, "plugins", "pstack", "skills")
	if !dirContainsSkill(skills) {
		return "", errors.New("pstack did not contain installable skills")
	}
	return skills, nil
}

func installPstack(ctx context.Context, rt *core.Runtime) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	latest := fetchLatestPluginVersion(ctx, "pstack")
	skillsDir, err := clonePstackSkillsDir()
	if err != nil {
		return "", err
	}
	tempRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(skillsDir))))
	names, err := pstackSkillNames(skillsDir)
	if err != nil {
		return "", err
	}
	var installed, warnings []string

	// Drop skills from an earlier install first: older installs copied the
	// Cursor-flavored pack into Claude dirs, and the port may drop skills.
	if _, err := removeSkillCopies(home, readManifest(pstackManifestPath(home))); err != nil {
		return "", err
	}

	// Claude and Codex get the native plugin (skills, agents, routing hook).
	// Codex falls back to a skills-only copy below if its plugin install
	// fails; a successful plugin must not also get copies, or Codex lists
	// each skill twice.
	detected := detectedJeanBackends(rt)
	var nativePlugin []string
	if slices.Contains(detected, "claude") &&
		installMarketplacePlugin(claude.ResolveBinary(rt), claudePluginCLI, pstackMarketplace, pstackMarketplaceName, pstackPlugin, &warnings) {
		installed = append(installed, "Claude")
		nativePlugin = append(nativePlugin, "claude")
	}
	if slices.Contains(detected, "codex") &&
		installMarketplacePlugin(codex.ResolveBinary(rt), codexPluginCLI, pstackMarketplace, pstackMarketplaceName, pstackPlugin, &warnings) {
		installed = append(installed, "Codex")
		nativePlugin = append(nativePlugin, "codex")
	}

	for _, b := range installableBackends {
		if b.id == "claude" || slices.Contains(nativePlugin, b.id) {
			continue
		}
		ok := true
		for _, target := range installRoots(home, b.id) {
			if _, err := copyPstackSkills(skillsDir, target); err != nil {
				ok = false
				warnings = append(warnings, fmt.Sprintf("Failed to install pstack for %s: %v", b.label, err))
			}
		}
		if ok {
			installed = append(installed, b.label)
		}
	}

	if err := writeManifest(pstackManifestPath(home), names, "pstack"); err != nil {
		return "", err
	}
	_ = os.RemoveAll(tempRoot)

	if len(installed) == 0 {
		return "", fmt.Errorf("Failed to install pstack: %s", strings.Join(warnings, "; "))
	}
	writePluginVersionMarker(home, "pstack", latest)
	return withWarnings("pstack installed for Jean backends: "+strings.Join(installed, ", "), warnings), nil
}

// installRoots is the Jean-global skills dir of a backend plus its native
// skill dir when that differs. Claude, which has no native dir in
// backendSkillsDir (other packs reach it through its plugin), gets
// ~/.claude/skills.
func installRoots(home, backend string) []string {
	roots := []string{jeanGlobalBackendSkillsDir(home, backend)}
	if native, ok := backendSkillsDir(home, backend); ok && !slices.Contains(roots, native) {
		roots = append(roots, native)
	}
	if backend == "claude" {
		roots = append(roots, filepath.Join(home, ".claude", "skills"))
	}
	return roots
}

func uninstallPstackFromHome(home string) ([]string, error) {
	names := readManifest(pstackManifestPath(home))
	if !slices.Contains(names, "poteto-mode") {
		names = append(names, "poteto-mode")
	}
	removed, err := removeSkillCopies(home, names)
	if err != nil {
		return nil, err
	}
	r := removal{removed: removed}
	r.do(func(rm *[]string) error { return removeClaudePluginRegistration(home, "pstack", rm) })
	r.do(func(rm *[]string) error { return removeClaudePluginMarkers(home, "pstack", rm) })
	// Fallback for when `codex plugin remove` could not run.
	r.do(func(rm *[]string) error { return removeCodexPluginRegistration(home, pstackPlugin, rm) })
	r.path(filepath.Join(home, ".codex", "plugins", "cache", pstackMarketplaceName, "pstack"))
	r.path(pstackManifestPath(home))
	return r.result()
}

func uninstallPstack(rt *core.Runtime) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	var removed []string
	if codexPluginRegistered(home, pstackPlugin) {
		out, err := runOutput(platform.SilentCommand(codex.ResolveBinary(rt), "plugin", "remove", pstackPlugin))
		if err == nil && out.success {
			removed = append(removed, "Codex plugin "+pstackPlugin)
		}
	}
	fromHome, err := uninstallPstackFromHome(home)
	if err != nil {
		return "", err
	}
	removed = append(removed, fromHome...)
	if len(removed) == 0 {
		return "pstack was not installed", nil
	}
	return fmt.Sprintf("pstack uninstalled from %d locations", len(removed)), nil
}
