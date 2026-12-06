package opinionated

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	superpowersGitWorktreeSkill = "using-git-worktrees"
	superpowersRepoURL          = "https://github.com/obra/superpowers"
	superpowersClaudePlugin     = "superpowers@claude-plugins-official"
)

var superpowersArchiveURL = "https://github.com/obra/superpowers/archive/refs/heads/main.zip"

func isBlockedSuperpowersSkillDir(name string) bool {
	return name == superpowersGitWorktreeSkill || name == "superpowers-"+superpowersGitWorktreeSkill
}

func installSuperpowers(rt *core.Runtime) (string, error) {
	detected := detectedJeanBackends(rt)
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	var installed, warnings []string

	if slices.Contains(detected, "claude") &&
		installMarketplacePlugin(claude.ResolveBinary(rt), claudePluginCLI, "obra/superpowers", "claude-plugins-official", superpowersClaudePlugin, &warnings) {
		installed = append(installed, "claude")
	}

	source, found := findSuperpowersSkillsDir(home)
	clonedRoot := ""
	if !found {
		source, err = cloneSuperpowersSkillsDir()
		if err != nil {
			return "", err
		}
		clonedRoot = filepath.Dir(filepath.Dir(source))
	}

	for _, b := range installableBackends {
		if b.id == "claude" {
			continue
		}
		target, ok := backendSkillsDir(home, b.id)
		if !ok {
			continue
		}
		count, err := copySuperpowersSkills(source, target)
		switch {
		case err != nil:
			warnings = append(warnings, fmt.Sprintf("Failed to install Superpowers for %s: %v", b.id, err))
		case count > 0:
			installed = append(installed, b.id)
		default:
			warnings = append(warnings, fmt.Sprintf("No Superpowers skills found to install for %s", b.id))
		}
	}

	for _, b := range installableBackends {
		count, err := copySuperpowersSkills(source, jeanGlobalBackendSkillsDir(home, b.id))
		switch {
		case err != nil:
			warnings = append(warnings, fmt.Sprintf("Failed to install global Superpowers skills for %s: %v", b.id, err))
		case count > 0 && !slices.Contains(installed, b.id):
			installed = append(installed, b.id)
		}
	}

	if clonedRoot != "" {
		_ = os.RemoveAll(clonedRoot)
	}

	var removed []string
	if err := removeSuperpowersGitWorktreeSkill(home, &removed); err != nil {
		warnings = append(warnings, fmt.Sprintf("Failed to remove Superpowers git worktree skill: %v", err))
	}

	if len(installed) == 0 {
		detail := "No backend-specific installer succeeded"
		if len(warnings) > 0 {
			detail = strings.Join(warnings, "; ")
		}
		return "", fmt.Errorf("Failed to install Superpowers: %s", detail)
	}
	return withWarnings("Superpowers installed for Jean backends: "+strings.Join(installed, ", "), warnings), nil
}

// withWarnings appends ". Warnings: a; b" when there are any.
func withWarnings(message string, warnings []string) string {
	if len(warnings) == 0 {
		return message
	}
	return message + ". Warnings: " + strings.Join(warnings, "; ")
}

func findSuperpowersSkillsDir(home string) (string, bool) {
	for _, root := range []string{
		filepath.Join(home, ".claude", "plugins", "cache"),
		filepath.Join(home, ".claude", "plugins", "data"),
	} {
		if found, ok := findNamedSkillsDir(root, "superpowers", 4); ok {
			return found, true
		}
	}
	return "", false
}

// findNamedSkillsDir finds, depth-first, a dir whose name contains nameHint
// and that has a skills/ dir holding at least one skill.
func findNamedSkillsDir(root, nameHint string, maxDepth int) (string, bool) {
	if maxDepth == 0 || !isDir(root) {
		return "", false
	}
	direct := filepath.Join(root, "skills")
	if strings.Contains(strings.ToLower(filepath.Base(root)), nameHint) && isDir(direct) && dirContainsSkill(direct) {
		return direct, true
	}
	for _, e := range readDir(root) {
		path := filepath.Join(root, e.Name())
		if isDir(path) {
			if found, ok := findNamedSkillsDir(path, nameHint, maxDepth-1); ok {
				return found, true
			}
		}
	}
	return "", false
}

// copySuperpowersSkills copies each skill as superpowers-<name> (names that
// already start with "superpowers" keep theirs), skipping the blocked
// git-worktree skill.
func copySuperpowersSkills(source, target string) (int, error) {
	if err := os.MkdirAll(target, 0o777); err != nil {
		return 0, fmt.Errorf("Failed to create skills dir %q: %v", target, err)
	}
	entries, err := os.ReadDir(source)
	if err != nil && len(entries) == 0 {
		return 0, fmt.Errorf("Failed to read Superpowers skills dir %q: %v", source, err)
	}
	copied := 0
	for _, e := range entries {
		name := e.Name()
		if !hasSkillFile(filepath.Join(source, name)) || isBlockedSuperpowersSkillDir(name) {
			continue
		}
		targetName := name
		if !strings.HasPrefix(name, "superpowers") {
			targetName = "superpowers-" + name
		}
		if isBlockedSuperpowersSkillDir(targetName) {
			continue
		}
		if err := copyDirReplace(filepath.Join(source, name), filepath.Join(target, targetName)); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

// cloneSuperpowersSkillsDir shallow-clones Superpowers into a temp dir and
// falls back to the GitHub archive when git fails.
func cloneSuperpowersSkillsDir() (string, error) {
	temp, err := os.MkdirTemp("", "jean-superpowers-")
	if err != nil {
		return "", fmt.Errorf("Failed to create temp dir %q: %v", os.TempDir(), err)
	}
	repo := filepath.Join(temp, "superpowers")
	var gitError string
	out, err := runOutput(platform.SilentCommand("git", "clone", "--depth", "1", superpowersRepoURL, repo))
	switch {
	case err != nil:
		gitError = fmt.Sprintf("Failed to run git clone: %v", err)
	case out.success:
		skills := filepath.Join(repo, "skills")
		if isDir(skills) {
			return skills, nil
		}
		gitError = "Superpowers repository did not contain a skills directory"
	default:
		detail := strings.TrimSpace(string(out.stderr))
		if detail == "" {
			detail = strings.TrimSpace(string(out.stdout))
		}
		gitError = "Failed to clone Superpowers: " + detail
	}

	skills, err := downloadSuperpowersSkillsDir(temp)
	if err != nil {
		return "", fmt.Errorf("%s; archive fallback failed: %v", gitError, err)
	}
	return skills, nil
}

func downloadSuperpowersSkillsDir(temp string) (string, error) {
	client := &http.Client{
		Timeout:   60 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext},
	}
	req, err := http.NewRequest(http.MethodGet, superpowersArchiveURL, nil)
	if err != nil {
		return "", fmt.Errorf("Failed to build HTTP client: %v", err)
	}
	req.Header.Set("User-Agent", "jean-superpowers-installer")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Failed to download Superpowers archive: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("Failed to download Superpowers archive: HTTP %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("Failed to read Superpowers archive: %v", err)
	}
	return extractSuperpowersArchive(body, temp)
}

// extractSuperpowersArchive writes every entry below the first "skills"
// path component to <temp>/superpowers-archive/skills.
func extractSuperpowersArchive(archive []byte, temp string) (string, error) {
	skillsDir := filepath.Join(temp, "superpowers-archive", "skills")
	if err := os.MkdirAll(skillsDir, 0o777); err != nil {
		return "", fmt.Errorf("Failed to create Superpowers skills dir %q: %v", skillsDir, err)
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("Failed to open archive: %v", err)
	}
	for _, file := range reader.File {
		parts, ok := enclosedParts(file.Name)
		if !ok {
			continue
		}
		idx := slices.Index(parts, "skills")
		if idx < 0 || idx == len(parts)-1 {
			continue
		}
		target := filepath.Join(append([]string{skillsDir}, parts[idx+1:]...)...)
		if strings.HasSuffix(file.Name, "/") {
			if err := os.MkdirAll(target, 0o777); err != nil {
				return "", fmt.Errorf("Failed to create archive dir %q: %v", target, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
			return "", fmt.Errorf("Failed to create archive dir %q: %v", filepath.Dir(target), err)
		}
		if err := extractZipFile(file, target); err != nil {
			return "", err
		}
	}
	if !dirContainsSkill(skillsDir) {
		return "", fmt.Errorf("Superpowers archive did not contain skills")
	}
	return skillsDir, nil
}

func extractZipFile(file *zip.File, target string) error {
	in, err := file.Open()
	if err != nil {
		return fmt.Errorf("Failed to read archive entry: %v", err)
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return fmt.Errorf("Failed to create archive file %q: %v", target, err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("Failed to write archive file %q: %v", target, err)
	}
	return nil
}

// enclosedParts splits a zip entry name into path components, like the zip
// crate's enclosed_name: absolute names, NUL bytes and names that climb
// above the archive root are rejected.
func enclosedParts(name string) ([]string, bool) {
	if strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return nil, false
	}
	var parts []string
	depth := 0
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if depth == 0 {
				return nil, false
			}
			depth--
		default:
			depth++
		}
		parts = append(parts, part)
	}
	return parts, true
}

func removeSuperpowersGitWorktreeSkill(home string, removed *[]string) error {
	blocked := []string{superpowersGitWorktreeSkill, "superpowers-" + superpowersGitWorktreeSkill}
	skillsDirs := []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".codex", "skills"),
		filepath.Join(opencodeConfigDir(home), "skills"),
		filepath.Join(home, ".cursor", "skills-cursor"),
		filepath.Join(home, ".grok", "skills"),
	}
	for _, b := range installableBackends {
		skillsDirs = append(skillsDirs, jeanGlobalBackendSkillsDir(home, b.id))
	}
	for _, dir := range skillsDirs {
		for _, name := range blocked {
			if err := removePathIfExists(filepath.Join(dir, name), removed); err != nil {
				return err
			}
		}
	}
	for _, root := range []string{
		filepath.Join(home, ".claude", "plugins", "cache"),
		filepath.Join(home, ".claude", "plugins", "data"),
		filepath.Join(home, ".codex", "plugins", "cache", "openai-curated", "superpowers"),
		filepath.Join(home, ".codex", ".tmp", "plugins", "plugins", "superpowers"),
	} {
		if err := removeNamedSkillDirsUnder(root, blocked, removed); err != nil {
			return err
		}
	}
	return nil
}

func removeNamedSkillDirsUnder(root string, blocked []string, removed *[]string) error {
	if !isDir(root) {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil && len(entries) == 0 {
		return fmt.Errorf("Failed to read directory %q: %v", root, err)
	}
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		if !isDir(path) {
			continue
		}
		if slices.Contains(blocked, e.Name()) && platform.Exists(filepath.Join(path, "SKILL.md")) {
			if err := removePathIfExists(path, removed); err != nil {
				return err
			}
			continue
		}
		if err := removeNamedSkillDirsUnder(path, blocked, removed); err != nil {
			return err
		}
	}
	return nil
}

func uninstallSuperpowersFromHome(home string) ([]string, error) {
	var r removal
	r.do(func(rm *[]string) error { return removeClaudePluginRegistration(home, "superpowers", rm) })
	r.do(func(rm *[]string) error { return removeClaudePluginMarkers(home, "superpowers", rm) })
	r.skills(filepath.Join(home, ".codex", "skills"), "superpowers")
	r.do(func(rm *[]string) error {
		return removeCodexPluginRegistration(home, codexPluginKey("superpowers"), rm)
	})
	r.do(func(rm *[]string) error { return removeCodexPluginCache(home, "superpowers", rm) })
	r.skills(filepath.Join(opencodeConfigDir(home), "skills"), "superpowers")
	r.skills(filepath.Join(home, ".cursor", "skills-cursor"), "superpowers")
	// Grok CLI discovers skills from ~/.grok/skills, not Jean's global mirror.
	r.skills(filepath.Join(home, ".grok", "skills"), "superpowers")
	for _, b := range installableBackends {
		r.skills(jeanGlobalBackendSkillsDir(home, b.id), "superpowers")
	}
	return r.result()
}
