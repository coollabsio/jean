package opinionated

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/cli/commandcode"
	"github.com/coollabsio/jean/internal/cli/cursor"
	"github.com/coollabsio/jean/internal/cli/grok"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/cli/pi"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// backend is one Jean backend that skill packs install into.
type backend struct {
	id, label string
	resolve   func(*core.Runtime) string
}

// installableBackends is Rust installable_jean_backends, in status order.
var installableBackends = []backend{
	{"claude", "Claude", claude.ResolveBinary},
	{"codex", "Codex", codex.ResolveBinary},
	{"opencode", "OpenCode", opencode.ResolveBinary},
	{"cursor", "Cursor", cursor.ResolveBinary},
	{"pi", "Pi", pi.ResolveBinary},
	{"commandcode", "Command Code", commandcode.ResolveBinary},
	{"grok", "Grok", grok.ResolveBinary},
}

func backendIDs() []string {
	ids := make([]string, len(installableBackends))
	for i, b := range installableBackends {
		ids[i] = b.id
	}
	return ids
}

// detectedJeanBackends lists the backends whose resolved CLI binary exists.
func detectedJeanBackends(rt *core.Runtime) []string {
	var detected []string
	for _, b := range installableBackends {
		if platform.Exists(b.resolve(rt)) {
			detected = append(detected, b.id)
		}
	}
	return detected
}

// statusInstalled: every detected backend is covered, and at least one is detected.
func statusInstalled(covered, detected []string) bool {
	if len(detected) == 0 {
		return false
	}
	for _, d := range detected {
		if !slices.Contains(covered, d) {
			return false
		}
	}
	return true
}

func backendStatuses(home, pluginID string) []BackendPluginStatus {
	statuses := make([]BackendPluginStatus, 0, len(installableBackends))
	for _, b := range installableBackends {
		var installed bool
		switch pluginID {
		case "caveman":
			installed = cavemanInstalledForBackend(home, b.id)
		case "superpowers":
			installed = superpowersInstalledForBackend(home, b.id)
		case "pstack":
			installed = pstackInstalledForBackend(home, b.id)
		case "tstack":
			installed = copiedSkillInstalledForBackend(home, tstackPack, b.id)
		case "security-audit":
			installed = copiedSkillInstalledForBackend(home, securityAuditPack, b.id)
		}
		statuses = append(statuses, BackendPluginStatus{ID: b.id, Label: b.label, Installed: installed})
	}
	return statuses
}

func cavemanInstalledForBackend(home, backend string) bool {
	global := skillInstalledMarker(jeanGlobalBackendSkillsDir(home, backend), "caveman")
	switch backend {
	case "claude":
		return pluginInstalledMarker(home, "caveman") || global
	case "codex":
		return skillInstalledMarker(filepath.Join(home, ".codex", "skills"), "caveman") || global
	case "opencode":
		dir := opencodeConfigDir(home)
		return platform.Exists(filepath.Join(dir, "plugins", "caveman", "plugin.js")) ||
			skillInstalledMarker(filepath.Join(dir, "skills"), "caveman") ||
			platform.Exists(filepath.Join(dir, "commands", "caveman.md")) ||
			global
	case "cursor":
		return skillInstalledMarker(filepath.Join(home, ".cursor", "skills-cursor"), "caveman") ||
			platform.Exists(filepath.Join(home, ".cursor", "rules", "caveman.mdc")) ||
			global
	case "grok":
		// Grok CLI only discovers ~/.grok/skills, not Jean's global mirror.
		return skillInstalledMarker(filepath.Join(home, ".grok", "skills"), "caveman") || global
	case "pi", "commandcode", "kimi":
		return global
	}
	return false
}

func superpowersInstalledForBackend(home, backend string) bool {
	global := skillInstalledMarker(jeanGlobalBackendSkillsDir(home, backend), "superpowers")
	switch backend {
	case "claude":
		return pluginInstalledMarker(home, "superpowers") || global
	case "codex":
		return skillInstalledMarker(filepath.Join(home, ".codex", "skills"), "superpowers") ||
			codexPluginRegistered(home, codexPluginKey("superpowers")) ||
			platform.Exists(filepath.Join(home, ".codex", "plugins", "cache", "openai-curated", "superpowers")) ||
			global
	case "opencode":
		return skillInstalledMarker(filepath.Join(opencodeConfigDir(home), "skills"), "superpowers") || global
	case "cursor":
		return skillInstalledMarker(filepath.Join(home, ".cursor", "skills-cursor"), "superpowers") || global
	case "grok":
		return skillInstalledMarker(filepath.Join(home, ".grok", "skills"), "superpowers") || global
	case "pi", "commandcode", "kimi":
		return global
	}
	return false
}

func pstackInstalledForBackend(home, backend string) bool {
	// Claude uses the pstack-claude plugin. Loose poteto-mode skill copies in
	// Claude dirs are the old Cursor-flavored install and do not count.
	if backend == "claude" {
		return pluginInstalledMarker(home, "pstack")
	}
	if backend == "codex" && codexPluginRegistered(home, pstackPlugin) {
		return true
	}
	if skillInstalledMarker(jeanGlobalBackendSkillsDir(home, backend), "poteto-mode") {
		return true
	}
	native, ok := backendSkillsDir(home, backend)
	return ok && skillInstalledMarker(native, "poteto-mode")
}

func jeanGlobalBackendSkillsDir(home, backend string) string {
	return filepath.Join(home, ".jean", "skills", backend)
}

// backendSkillsDir is the skill dir the backend's own CLI reads, when Jean
// knows one. Claude has none here: other packs reach it through its plugin.
func backendSkillsDir(home, backend string) (string, bool) {
	switch backend {
	case "codex":
		return filepath.Join(home, ".codex", "skills"), true
	case "opencode":
		return filepath.Join(opencodeConfigDir(home), "skills"), true
	case "cursor":
		return filepath.Join(home, ".cursor", "skills-cursor"), true
	case "grok":
		// Grok discovers user skills from ~/.grok/skills, not ~/.jean/skills/grok.
		return filepath.Join(home, ".grok", "skills"), true
	case "pi", "commandcode", "kimi":
		return jeanGlobalBackendSkillsDir(home, backend), true
	}
	return "", false
}

func opencodeConfigDir(home string) string {
	if xdg, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		return filepath.Join(xdg, "opencode")
	}
	if runtime.GOOS == "windows" {
		if appData, ok := os.LookupEnv("APPDATA"); ok {
			return filepath.Join(appData, "opencode")
		}
		return filepath.Join(home, "AppData", "Roaming", "opencode")
	}
	return filepath.Join(home, ".config", "opencode")
}

// skillInstalledMarker: skillsDir/<skillID>/SKILL.md, or any entry whose
// lowercase name contains skillID and holds a SKILL.md.
func skillInstalledMarker(skillsDir, skillID string) bool {
	if platform.Exists(filepath.Join(skillsDir, skillID, "SKILL.md")) {
		return true
	}
	for _, e := range readDir(skillsDir) {
		if strings.Contains(strings.ToLower(e.Name()), skillID) && hasSkillFile(filepath.Join(skillsDir, e.Name())) {
			return true
		}
	}
	return false
}

// pluginInstalledMarker looks for a Claude plugin in plugins/data,
// plugins/cache (two levels), and loose skills.
func pluginInstalledMarker(home, pluginID string) bool {
	plugins := filepath.Join(home, ".claude", "plugins")
	for _, e := range readDir(filepath.Join(plugins, "data")) {
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, pluginID+"-") || name == pluginID {
			return true
		}
	}
	cache := filepath.Join(plugins, "cache")
	for _, e := range readDir(cache) {
		if strings.Contains(strings.ToLower(e.Name()), pluginID) {
			return true
		}
		for _, child := range readDir(filepath.Join(cache, e.Name())) {
			if strings.Contains(strings.ToLower(child.Name()), pluginID) {
				return true
			}
		}
	}
	skills := filepath.Join(home, ".claude", "skills")
	for _, e := range readDir(skills) {
		if strings.Contains(strings.ToLower(e.Name()), pluginID) && platform.Exists(filepath.Join(skills, e.Name(), "SKILL.md")) {
			return true
		}
	}
	return false
}

// --- Removal ---

// removePathIfExists deletes path (a directory recursively) and records it.
// A symlink is removed, never followed.
func removePathIfExists(path string, removed *[]string) error {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("Failed to remove directory %q: %v", path, err)
		}
	} else if err := os.Remove(path); err != nil {
		return fmt.Errorf("Failed to remove file %q: %v", path, err)
	}
	*removed = append(*removed, path)
	return nil
}

// removeMatchingSkillDirs removes skill dirs whose lowercase name contains skillID.
func removeMatchingSkillDirs(skillsDir, skillID string, removed *[]string) error {
	if !isDir(skillsDir) {
		return nil
	}
	entries, err := os.ReadDir(skillsDir)
	if err != nil && len(entries) == 0 {
		return fmt.Errorf("Failed to read skills dir %q: %v", skillsDir, err)
	}
	for _, e := range entries {
		path := filepath.Join(skillsDir, e.Name())
		if isDir(path) && platform.Exists(filepath.Join(path, "SKILL.md")) && strings.Contains(strings.ToLower(e.Name()), skillID) {
			if err := removePathIfExists(path, removed); err != nil {
				return err
			}
		}
	}
	return nil
}

// removal collects removed paths across steps; after the first error every
// later step is skipped.
type removal struct {
	removed []string
	err     error
}

func (r *removal) do(step func(removed *[]string) error) {
	if r.err == nil {
		r.err = step(&r.removed)
	}
}

func (r *removal) path(path string) {
	r.do(func(removed *[]string) error { return removePathIfExists(path, removed) })
}

func (r *removal) skills(skillsDir, skillID string) {
	r.do(func(removed *[]string) error { return removeMatchingSkillDirs(skillsDir, skillID, removed) })
}

func (r *removal) result() ([]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.removed, nil
}

// --- Copying ---

func hasSkillFile(dir string) bool {
	return isDir(dir) && platform.Exists(filepath.Join(dir, "SKILL.md"))
}

func dirContainsSkill(dir string) bool {
	for _, e := range readDir(dir) {
		if hasSkillFile(filepath.Join(dir, e.Name())) {
			return true
		}
	}
	return false
}

// copySkillDirs copies every skill dir in source (except skipped names) to
// target, replacing existing copies, and returns how many it copied.
func copySkillDirs(source, target, what string, skip func(name string) bool) (int, error) {
	if err := os.MkdirAll(target, 0o777); err != nil {
		return 0, fmt.Errorf("Failed to create skills dir %q: %v", target, err)
	}
	entries, err := os.ReadDir(source)
	if err != nil && len(entries) == 0 {
		return 0, fmt.Errorf("Failed to read %s %q: %v", what, source, err)
	}
	copied := 0
	for _, e := range entries {
		if skip != nil && skip(e.Name()) || !hasSkillFile(filepath.Join(source, e.Name())) {
			continue
		}
		if err := copyDirReplace(filepath.Join(source, e.Name()), filepath.Join(target, e.Name())); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

// skillDirNames lists the skill dirs in source (except skipped names), sorted.
func skillDirNames(source, what string, skip func(name string) bool) ([]string, error) {
	entries, err := os.ReadDir(source)
	if err != nil && len(entries) == 0 {
		return nil, fmt.Errorf("Failed to read %s %q: %v", what, source, err)
	}
	var names []string
	for _, e := range entries {
		if (skip == nil || !skip(e.Name())) && hasSkillFile(filepath.Join(source, e.Name())) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func copyDirReplace(source, target string) error {
	if platform.Exists(target) {
		if err := os.RemoveAll(target); err != nil {
			return fmt.Errorf("Failed to remove existing dir %q: %v", target, err)
		}
	}
	return copyDirRecursive(source, target)
}

// copyDirRecursive copies source into target, following symlinks and keeping
// file permissions (like std::fs::copy).
func copyDirRecursive(source, target string) error {
	if err := os.MkdirAll(target, 0o777); err != nil {
		return fmt.Errorf("Failed to create dir %q: %v", target, err)
	}
	entries, err := os.ReadDir(source)
	if err != nil && len(entries) == 0 {
		return fmt.Errorf("Failed to read dir %q: %v", source, err)
	}
	for _, e := range entries {
		src, dst := filepath.Join(source, e.Name()), filepath.Join(target, e.Name())
		if isDir(src) {
			if err := copyDirRecursive(src, dst); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(src, dst); err != nil {
			return fmt.Errorf("Failed to copy %q to %q: %v", src, dst, err)
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, info.Mode().Perm())
}

// --- Startup maintenance ---

// CleanupDisallowedSkillsOnStartup removes the Superpowers git-worktree skill
// everywhere Jean or a backend could load it. Mirrors
// cleanup_disallowed_opinionated_skills_on_startup.
func CleanupDisallowedSkillsOnStartup() (int, error) {
	home, err := homeDir()
	if err != nil {
		return 0, err
	}
	return cleanupDisallowedSkillsInHome(home)
}

func cleanupDisallowedSkillsInHome(home string) (int, error) {
	var removed []string
	err := removeSuperpowersGitWorktreeSkill(home, &removed)
	return len(removed), err
}

// SyncNativeBackendSkillsOnStartup copies skills present under
// ~/.jean/skills/<backend> into the backend's native skill dir when they are
// missing there (notably Grok, ~/.grok/skills). Existing native skills are
// never overwritten. Mirrors sync_native_backend_skills_on_startup.
func SyncNativeBackendSkillsOnStartup() (int, error) {
	home, err := homeDir()
	if err != nil {
		return 0, err
	}
	return syncNativeBackendSkillsInHome(home)
}

func syncNativeBackendSkillsInHome(home string) (int, error) {
	synced := 0
	for _, b := range installableBackends {
		jeanDir := jeanGlobalBackendSkillsDir(home, b.id)
		native, ok := backendSkillsDir(home, b.id)
		if !ok || native == jeanDir || !isDir(jeanDir) {
			continue
		}
		for _, e := range readDir(jeanDir) {
			source := filepath.Join(jeanDir, e.Name())
			target := filepath.Join(native, e.Name())
			if !hasSkillFile(source) || platform.Exists(filepath.Join(target, "SKILL.md")) {
				continue
			}
			if err := copyDirReplace(source, target); err != nil {
				return synced, err
			}
			synced++
		}
	}
	return synced, nil
}

// --- fs helpers ---

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// readDir is read_dir(..).flatten(): unreadable dirs yield nothing.
func readDir(dir string) []os.DirEntry {
	entries, _ := os.ReadDir(dir)
	return entries
}

// writeManifest records the installed skill names of a pack (one per line).
func writeManifest(path string, names []string, packID string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return fmt.Errorf("Failed to create %s manifest dir %q: %v", packID, filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(names, "\n")), 0o666); err != nil {
		return fmt.Errorf("Failed to write the %s install manifest: %v", packID, err)
	}
	return nil
}

// readManifest returns the non-empty lines of a Jean install manifest.
func readManifest(path string) []string {
	data, _ := os.ReadFile(path)
	var names []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if line != "" {
			names = append(names, line)
		}
	}
	return names
}
