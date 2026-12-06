package terminal

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	core.CommandRequired("get_run_scripts", []string{"worktree_path"}, func(_ context.Context, rt *core.Runtime, a worktreePathArgs) ([]string, error) {
		return runScripts(rt, a.WorktreePath), nil
	})
	core.CommandRequired("get_package_scripts", []string{"worktree_path"}, func(_ context.Context, _ *core.Runtime, a worktreePathArgs) ([]packageScript, error) {
		return readPackageScripts(a.WorktreePath), nil
	})
	core.CommandRequired("get_ports", []string{"worktree_path"}, func(_ context.Context, rt *core.Runtime, a worktreePathArgs) ([]projects.PortEntry, error) {
		return configuredPorts(rt, a.WorktreePath), nil
	})
}

type worktreePathArgs struct {
	WorktreePath string `json:"worktreePath"`
}

// runScripts is the jean.json run script(s) for a worktree.
func runScripts(rt *core.Runtime, worktreePath string) []string {
	config := resolveJeanConfigForWorktree(rt, worktreePath)
	if config == nil || config.Scripts.Run == nil {
		return []string{}
	}
	if scripts := config.Scripts.Run.Scripts(); scripts != nil {
		return scripts
	}
	return []string{}
}

// configuredPorts is the jean.json ports list for a worktree.
func configuredPorts(rt *core.Runtime, worktreePath string) []projects.PortEntry {
	config := resolveJeanConfigForWorktree(rt, worktreePath)
	if config == nil || config.Ports == nil {
		return []projects.PortEntry{}
	}
	return config.Ports
}

type packageScript struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// readPackageScripts lists the string scripts of package.json as
// `<manager> run <name>`. They come sorted by name, as serde_json (without
// preserve_order) returned them in Rust.
func readPackageScripts(dir string) []packageScript {
	scripts := []packageScript{}
	content, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return scripts
	}
	var pkg map[string]json.RawMessage
	if json.Unmarshal(content, &pkg) != nil {
		return scripts
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(pkg["scripts"], &entries) != nil {
		return scripts
	}

	manager := detectPackageManager(dir)
	var declared string
	if json.Unmarshal(pkg["packageManager"], &declared) == nil {
		if name, _, _ := strings.Cut(declared, "@"); slices.Contains([]string{"bun", "pnpm", "yarn", "npm"}, name) {
			manager = name
		}
	}
	binary := packageManagerBinary(manager)

	for _, name := range slices.Sorted(maps.Keys(entries)) {
		var value string
		if json.Unmarshal(entries[name], &value) != nil {
			continue
		}
		scripts = append(scripts, packageScript{Name: name, Command: binary, Args: []string{"run", name}})
	}
	return scripts
}

func detectPackageManager(dir string) string {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case has("bun.lock") || has("bun.lockb"):
		return "bun"
	case has("pnpm-lock.yaml"):
		return "pnpm"
	case has("yarn.lock"):
		return "yarn"
	}
	return "npm"
}

func packageManagerBinary(manager string) string {
	if runtime.GOOS == "windows" && manager != "bun" {
		return manager + ".cmd"
	}
	return manager
}

// --- jean.json resolution (git::resolve_jean_config) ---------------------------
//
// The projects package has ReadJeanConfig but not the worktree/project
// resolution, so it is ported here.

func resolveJeanConfigForWorktree(rt *core.Runtime, worktreePath string) *projects.JeanConfig {
	return resolveJeanConfig(worktreePath, projectPathForWorktree(rt, worktreePath))
}

func projectPathForWorktree(rt *core.Runtime, worktreePath string) string {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return ""
	}
	normalized := normalizePath(worktreePath)
	for _, w := range data.Worktrees {
		if normalizePath(w.Path) != normalized {
			continue
		}
		for _, p := range data.Projects {
			if p.ID == w.ProjectID {
				return p.Path
			}
		}
		return ""
	}
	return ""
}

type jeanConfigCandidate struct {
	config      *projects.JeanConfig
	dirty       bool
	committedAt uint64
}

// resolveJeanConfig reads jean.json for a worktree, preferring the project's
// copy when it is newer: a locally edited (dirty) file wins over a clean one,
// otherwise the later commit wins, with ties going to the project.
func resolveJeanConfig(worktreePath, projectPath string) *projects.JeanConfig {
	worktree := jeanConfigCandidateAt(worktreePath)
	var project *jeanConfigCandidate
	if projectPath != "" && !sameRepoPath(projectPath, worktreePath) {
		project = jeanConfigCandidateAt(projectPath)
	}
	switch {
	case worktree == nil && project == nil:
		return nil
	case project == nil:
		return worktree.config
	case worktree == nil:
		return project.config
	case project.dirty && !worktree.dirty:
		return project.config
	case worktree.dirty && !project.dirty:
		return worktree.config
	case project.committedAt >= worktree.committedAt:
		return project.config
	}
	return worktree.config
}

func jeanConfigCandidateAt(path string) *jeanConfigCandidate {
	config := projects.ReadJeanConfig(path)
	if config == nil {
		return nil
	}
	return &jeanConfigCandidate{config: config, dirty: jeanJSONIsDirty(path), committedAt: jeanJSONCommittedAt(path)}
}

func sameRepoPath(left, right string) bool {
	return filepath.Clean(strings.TrimRight(left, `/\`)) == filepath.Clean(strings.TrimRight(right, `/\`))
}

// jeanJSONIsDirty: outside a git checkout (or when git fails) an on-disk
// file is locally authoritative.
func jeanJSONIsDirty(repoPath string) bool {
	out, err := platform.WSLAwareCommand("git", repoPath, "status", "--porcelain", "--untracked-files=normal", "--", "jean.json").Output()
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(out)) != ""
}

func jeanJSONCommittedAt(repoPath string) uint64 {
	out, err := platform.WSLAwareCommand("git", repoPath, "log", "-1", "--format=%ct", "--", "jean.json").Output()
	if err != nil {
		return 0
	}
	ts, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	return ts
}
