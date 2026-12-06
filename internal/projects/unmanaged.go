package projects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Ports of jean-core/src/projects/unmanaged_worktrees.rs and the
// list_unmanaged_worktrees / import_worktree commands: git worktrees that
// exist on disk but that Jean does not track.

func init() {
	core.CommandRequired("list_unmanaged_worktrees", []string{"project_id"}, listUnmanagedWorktrees)
	core.CommandRequired("import_worktree", []string{"project_id", "path"}, importWorktree)
}

// UnmanagedWorktree is one git worktree Jean does not track for the project.
type UnmanagedWorktree struct {
	Path string `json:"path"`
	// Branch has no refs/heads/ prefix; nil for detached and bare checkouts.
	Branch *string `json:"branch"`
	// Head is the full oid from porcelain, or "" when git printed none.
	Head      string `json:"head"`
	HeadShort string `json:"headShort"`
	Prunable  bool   `json:"prunable"`
	Locked    bool   `json:"locked"`
	Detached  bool   `json:"detached"`
	Bare      bool   `json:"bare"`
}

// BlockedImportKind says why a path must not be imported: it is the Jean
// project checkout, or the repository's main working tree.
type BlockedImportKind string

const (
	BlockedImportProject BlockedImportKind = "project"
	BlockedImportMain    BlockedImportKind = "main"
)

// BlockedImportPath is a checkout the import dialog must not offer.
type BlockedImportPath struct {
	Path string            `json:"path"`
	Kind BlockedImportKind `json:"kind"`
}

// UnmanagedWorktreeListing is the importable worktrees plus reserved checkouts.
type UnmanagedWorktreeListing struct {
	Worktrees    []UnmanagedWorktree `json:"worktrees"`
	BlockedPaths []BlockedImportPath `json:"blockedPaths"`
}

func listUnmanagedWorktrees(_ context.Context, rt *core.Runtime, a projectIDArgs) (*UnmanagedWorktreeListing, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	if project.IsFolder {
		return nil, errors.New("Folders do not have git worktrees to import")
	}
	porcelain, err := pmReadWorktreeListPorcelain(project.Path)
	if err != nil {
		return nil, err
	}
	listing := pmUnmanagedListing(porcelain, project.Path, pmTrackedPaths(data))
	return &listing, nil
}

type pmImportWorktreeArgs struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
}

func importWorktree(_ context.Context, rt *core.Runtime, a pmImportWorktreeArgs) (*Worktree, error) {
	info, err := os.Stat(a.Path)
	if err != nil {
		return nil, fmt.Errorf("Path does not exist: %s", a.Path)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("Path is not a directory: %s", a.Path)
	}
	if !platform.Exists(filepath.Join(a.Path, ".git")) {
		return nil, fmt.Errorf("Path is not a git worktree or repository: %s", a.Path)
	}
	name := filepath.Base(a.Path)
	if strings.HasSuffix(a.Path, "..") || name == string(filepath.Separator) || name == "." {
		return nil, fmt.Errorf("Invalid path: %s", a.Path)
	}

	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}

	var mainCheckout string
	if porcelain, err := pmReadWorktreeListPorcelain(project.Path); err == nil {
		if entries := pmParseWorktreeListPorcelain(porcelain); len(entries) > 0 {
			mainCheckout = entries[0].Path
		}
	}
	if err := pmReservedCheckoutImportError(a.Path, pmBlockedImportPaths(project.Path, mainCheckout)); err != nil {
		return nil, err
	}
	if pmWorktreePathIsTracked(a.Path, pmTrackedPaths(data)) {
		return nil, fmt.Errorf("A worktree with this path is already tracked: %s", a.Path)
	}

	// Detached HEAD stores the short commit id, not the literal "HEAD".
	branch, err := gsCheckoutBranchLabel(a.Path)
	if err != nil {
		return nil, err
	}

	var maxOrder uint32
	for _, w := range data.WorktreesForProject(a.ProjectID) {
		maxOrder = max(maxOrder, w.Order)
	}
	worktree := Worktree{
		ID:          core.NewUUID(),
		ProjectID:   a.ProjectID,
		Name:        name,
		Path:        a.Path,
		Branch:      branch,
		CreatedAt:   core.NowSecs(),
		SessionType: SessionWorktree,
		Order:       maxOrder + 1,
	}
	data.AddWorktree(worktree)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.Emit("worktree:created", WorktreeCreatedEvent{Worktree: worktree, AutoOpenInJean: true})
	rt.EmitCacheInvalidation("projects")
	return &worktree, nil
}

// pmTrackedPaths is every worktree path Jean stores, for every project,
// archived worktrees included.
func pmTrackedPaths(data *ProjectsData) []string {
	paths := make([]string, 0, len(data.Worktrees))
	for _, w := range data.Worktrees {
		paths = append(paths, w.Path)
	}
	return paths
}

func pmReadWorktreeListPorcelain(repoPath string) (string, error) {
	r, err := runGit(repoPath, "worktree", "list", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("Failed to run git worktree list: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to list worktrees: %s", strings.TrimSpace(r.stderr))
	}
	return r.stdout, nil
}

// pmUnmanagedListing drops the main checkout (porcelain lists it first), the
// project path, and tracked paths, and reports the checkouts import must reject.
func pmUnmanagedListing(porcelain, projectPath string, trackedPaths []string) UnmanagedWorktreeListing {
	entries := pmParseWorktreeListPorcelain(porcelain)
	var mainCheckout string
	if len(entries) > 0 {
		mainCheckout = entries[0].Path
	}

	projectKey := pmComparableWorktreePath(projectPath)
	tracked := make(map[string]bool, len(trackedPaths))
	for _, p := range trackedPaths {
		tracked[pmComparableWorktreePath(p)] = true
	}
	worktrees := []UnmanagedWorktree{}
	for i, entry := range entries {
		key := pmComparableWorktreePath(entry.Path)
		if i == 0 || key == projectKey || tracked[key] {
			continue
		}
		entry.HeadShort = pmShortHead(entry.Head)
		worktrees = append(worktrees, entry)
	}
	return UnmanagedWorktreeListing{
		Worktrees:    worktrees,
		BlockedPaths: pmBlockedImportPaths(projectPath, mainCheckout),
	}
}

// pmBlockedImportPaths is the project path, plus the primary working tree
// when it is a different directory.
func pmBlockedImportPaths(projectPath, mainCheckout string) []BlockedImportPath {
	blocked := []BlockedImportPath{}
	if strings.TrimSpace(projectPath) != "" {
		blocked = append(blocked, BlockedImportPath{Path: projectPath, Kind: BlockedImportProject})
	}
	if strings.TrimSpace(mainCheckout) != "" && pmComparableWorktreePath(mainCheckout) != pmComparableWorktreePath(projectPath) {
		blocked = append(blocked, BlockedImportPath{Path: mainCheckout, Kind: BlockedImportMain})
	}
	return blocked
}

// pmReservedCheckoutImportError rejects the project checkout and the repo's
// main worktree.
func pmReservedCheckoutImportError(importPath string, blocked []BlockedImportPath) error {
	key := pmComparableWorktreePath(importPath)
	for _, b := range blocked {
		if pmComparableWorktreePath(b.Path) != key {
			continue
		}
		if b.Kind == BlockedImportProject {
			return fmt.Errorf("Cannot import the project checkout: %s", importPath)
		}
		return fmt.Errorf("Cannot import the repository's main checkout: %s", importPath)
	}
	return nil
}

func pmWorktreePathIsTracked(path string, trackedPaths []string) bool {
	key := pmComparableWorktreePath(path)
	for _, p := range trackedPaths {
		if pmComparableWorktreePath(p) == key {
			return true
		}
	}
	return false
}

// pmParseWorktreeListPorcelain parses `git worktree list --porcelain`.
// HeadShort is left empty.
func pmParseWorktreeListPorcelain(output string) []UnmanagedWorktree {
	var entries []UnmanagedWorktree
	var current *UnmanagedWorktree
	var branchRef *string
	flush := func() {
		if current == nil || current.Path == "" {
			current, branchRef = nil, nil
			return
		}
		if !current.Detached && !current.Bare && branchRef != nil {
			current.Branch = core.Ptr(strings.TrimPrefix(*branchRef, "refs/heads/"))
		}
		entries = append(entries, *current)
		current, branchRef = nil, nil
	}
	for _, line := range gsLines(output) {
		if line == "" {
			flush()
			continue
		}
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			flush()
			current = &UnmanagedWorktree{Path: path}
			continue
		}
		if current == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			current.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			branchRef = core.Ptr(strings.TrimSpace(strings.TrimPrefix(line, "branch ")))
		case line == "detached":
			current.Detached = true
		case line == "bare":
			current.Bare = true
		case line == "locked" || strings.HasPrefix(line, "locked "):
			current.Locked = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			current.Prunable = true
		}
	}
	flush()
	return entries
}

// pmShortHead is the first 7 bytes, like `git rev-parse --short`'s default.
func pmShortHead(head string) string {
	trimmed := strings.TrimSpace(head)
	if len(trimmed) <= 7 {
		return trimmed
	}
	return trimmed[:7]
}

// pmComparableWorktreePath compares paths the way Jean stores them: trailing
// separators ignored, the real path used when the directory exists.
func pmComparableWorktreePath(path string) string {
	if canonical, err := canonicalize(path); err == nil {
		path = canonical
	}
	trimmed := strings.TrimSpace(path)
	base := strings.TrimRight(trimmed, `/\`)
	if base == "" {
		base = trimmed
	}
	if runtime.GOOS == "windows" {
		return asciiLower(strings.ReplaceAll(base, "/", `\`))
	}
	return base
}
