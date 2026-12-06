package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// AI change checkpoints, ported from jean-core/src/projects/checkpoints.rs.
//
// A checkpoint snapshots the worktree before an agent turn as git commit
// objects (built through a temporary index) kept alive by
// refs/jean/checkpoints/<id>/{start,end}. Metadata lives in
// <data dir>/ai-checkpoints/<worktree id>.json.

const (
	ckptMaxPerWorktree    = 100 // oldest pruned first
	ckptMessagePreviewLen = 120 // runes of the triggering user message
)

func init() {
	core.CommandRequired("create_ai_checkpoint", []string{"worktree_id", "worktree_path", "session_id", "user_message"}, createAICheckpointCmd)
	core.CommandRequired("list_ai_checkpoints", []string{"worktree_id"}, listAICheckpointsCmd)
	core.CommandRequired("get_ai_checkpoint", []string{"worktree_id", "checkpoint_id"}, getAICheckpointCmd)
	core.CommandRequired("get_ai_checkpoint_diff", []string{"worktree_id", "checkpoint_id"}, getAICheckpointDiffCmd)
	core.CommandRequired("restore_ai_checkpoint", []string{"worktree_id", "checkpoint_id"}, restoreAICheckpointCmd)
	core.CommandRequired("restore_ai_checkpoint_file", []string{"worktree_id", "checkpoint_id", "file_path"}, restoreAICheckpointFileCmd)
	core.CommandRequired("delete_ai_checkpoint", []string{"worktree_id", "checkpoint_id"}, deleteAICheckpointCmd)
	core.CommandRequired("finalize_ai_checkpoint", []string{"worktree_id", "checkpoint_id"}, finalizeAICheckpointCmd)
	core.CommandRequired("analyze_ai_checkpoint_restore", []string{"worktree_id", "checkpoint_id"}, analyzeAICheckpointRestoreCmd)
	core.CommandRequired("restore_ai_checkpoint_turn", []string{"worktree_id", "checkpoint_id"}, restoreAICheckpointTurnCmd)
	core.CommandRequired("propose_ai_checkpoint_restore", []string{"worktree_id", "checkpoint_id"}, proposeAICheckpointRestoreCmd)
	core.CommandRequired("apply_ai_checkpoint_restore_proposal", []string{"worktree_id", "checkpoint_id", "files"}, applyAICheckpointRestoreProposalCmd)
}

// =============================================================================
// Types
// =============================================================================

type CheckpointStatus string

const (
	CheckpointOpen      CheckpointStatus = "open"      // snapshot taken; agent may still run
	CheckpointFinalized CheckpointStatus = "finalized" // turn finished; file stats captured
	CheckpointRestored  CheckpointStatus = "restored"  // user restored it at some point
)

type CheckpointFileSummary struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // "added" | "modified" | "deleted" | "renamed"
	Additions uint32 `json:"additions"`
	Deletions uint32 `json:"deletions"`
}

type AiCheckpoint struct {
	ID                 string  `json:"id"`
	WorktreeID         string  `json:"worktreeId"`
	SessionID          string  `json:"sessionId"`
	RunID              *string `json:"runId,omitempty"`
	UserMessageID      *string `json:"userMessageId,omitempty"`
	UserMessagePreview string  `json:"userMessagePreview"`
	CreatedAt          uint64  `json:"createdAt"`
	FinalizedAt        *uint64 `json:"finalizedAt,omitempty"`
	// StartCommit captures the full working tree at snapshot time.
	StartCommit string `json:"startCommit"`
	// StartIndexCommit captures the real index. Older checkpoints lack it.
	StartIndexCommit *string                 `json:"startIndexCommit,omitempty"`
	EndCommit        *string                 `json:"endCommit,omitempty"`
	HeadCommit       *string                 `json:"headCommit,omitempty"`
	WorktreePath     string                  `json:"worktreePath"`
	Status           CheckpointStatus        `json:"status"`
	FilesChanged     []CheckpointFileSummary `json:"filesChanged"`
	TotalAdditions   uint32                  `json:"totalAdditions"`
	TotalDeletions   uint32                  `json:"totalDeletions"`
}

type ckptStore struct {
	Checkpoints []AiCheckpoint `json:"checkpoints"`
}

func (s *ckptStore) find(id string) *AiCheckpoint {
	for i := range s.Checkpoints {
		if s.Checkpoints[i].ID == id {
			return &s.Checkpoints[i]
		}
	}
	return nil
}

func ckptNotFound(id string) error { return fmt.Errorf("Checkpoint not found: %s", id) }

// =============================================================================
// Storage
// =============================================================================

// ckptLocks serializes store read-modify-write cycles per worktree.
var ckptLocks sync.Map // worktree id -> *sync.Mutex

func ckptLock(worktreeID string) *sync.Mutex {
	m, _ := ckptLocks.LoadOrStore(worktreeID, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func ckptStorePath(rt *core.Runtime, worktreeID string) (string, error) {
	dir := filepath.Join(rt.DataDir, "ai-checkpoints")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create checkpoints dir: %v", err)
	}
	safe := []rune(worktreeID)
	for i, c := range safe {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			safe[i] = '_'
		}
	}
	return filepath.Join(dir, string(safe)+".json"), nil
}

func ckptLoadStore(rt *core.Runtime, worktreeID string) (*ckptStore, error) {
	path, err := ckptStorePath(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &ckptStore{Checkpoints: []AiCheckpoint{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to read checkpoints: %v", err)
	}
	var store ckptStore
	if err := json.Unmarshal(content, &store); err != nil {
		return nil, fmt.Errorf("Failed to parse checkpoints: %v", err)
	}
	if store.Checkpoints == nil {
		store.Checkpoints = []AiCheckpoint{}
	}
	// serde defaults for fields older files may lack.
	for i := range store.Checkpoints {
		c := &store.Checkpoints[i]
		if c.Status == "" {
			c.Status = CheckpointOpen
		}
		if c.FilesChanged == nil {
			c.FilesChanged = []CheckpointFileSummary{}
		}
	}
	return &store, nil
}

func ckptSaveStore(rt *core.Runtime, worktreeID string, store *ckptStore) error {
	path, err := ckptStorePath(rt, worktreeID)
	if err != nil {
		return err
	}
	data, err := marshalJSON(store, "  ")
	if err != nil {
		return fmt.Errorf("Failed to serialize checkpoints: %v", err)
	}
	return platform.WriteFileAtomically(path, data)
}

// ckptUpdateStore runs fn on the store under the worktree lock and saves it
// when fn returns nil.
func ckptUpdateStore(rt *core.Runtime, worktreeID string, fn func(*ckptStore) error) error {
	lock := ckptLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	store, err := ckptLoadStore(rt, worktreeID)
	if err != nil {
		return err
	}
	if err := fn(store); err != nil {
		return err
	}
	return ckptSaveStore(rt, worktreeID, store)
}

func ckptTruncatePreview(message string) string {
	trimmed := strings.TrimSpace(message)
	if utf8.RuneCountInString(trimmed) <= ckptMessagePreviewLen {
		return trimmed
	}
	return string([]rune(trimmed)[:ckptMessagePreviewLen]) + "…"
}

// =============================================================================
// Git helpers
// =============================================================================

// ckptExec runs git in repoPath with an optional GIT_INDEX_FILE. The error is
// set only when git could not start.
func ckptExec(repoPath, indexFile string, args ...string) (stdout []byte, stderr string, code int, err error) {
	cmd := platform.SilentCommand("git", args...)
	cmd.Dir = repoPath
	if indexFile != "" {
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+ckptIndexEnvPath(indexFile))
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if runErr := cmd.Run(); runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return nil, "", -1, runErr
		}
		code = exitErr.ExitCode()
	}
	return out.Bytes(), platform.Lossy(errOut.Bytes()), code, nil
}

// ckptGit is the module's git_output: trimmed stdout or an error with stderr.
func ckptGit(repoPath, indexFile string, args ...string) (string, error) {
	stdout, stderr, code, err := ckptExec(repoPath, indexFile, args...)
	if err != nil {
		first := ""
		if len(args) > 0 {
			first = args[0]
		}
		return "", fmt.Errorf("Failed to run git %s: %v", first, err)
	}
	if code != 0 {
		return "", fmt.Errorf("git %s failed: %s", strings.Join(args, " "), stderr)
	}
	return strings.TrimSpace(platform.Lossy(stdout)), nil
}

// ckptIndexEnvPath strips Windows verbatim prefixes, which Git for Windows
// rejects in GIT_INDEX_FILE.
func ckptIndexEnvPath(index string) string {
	if rest, ok := strings.CutPrefix(index, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(index, `\\?\`)
}

func ckptHeadCommit(repoPath string) *string {
	head, err := ckptGit(repoPath, "", "rev-parse", "HEAD")
	if err != nil {
		return nil
	}
	return &head
}

// ckptGitDir is resolve_git_dirs' git dir: canonical, relative to repoPath.
func ckptGitDir(repoPath string) (string, bool) {
	r, err := runGit(repoPath, "rev-parse", "--git-dir", "--git-common-dir")
	if err != nil || !r.ok {
		return "", false
	}
	lines := strings.Split(r.stdout, "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[1]) == "" {
		return "", false
	}
	gitDir := strings.TrimSpace(lines[0])
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoPath, gitDir)
	}
	dir, err := canonicalize(gitDir)
	return dir, err == nil
}

type ckptRefKind string

const (
	ckptRefStart ckptRefKind = "start"
	ckptRefEnd   ckptRefKind = "end"
)

func ckptRef(id string, kind ckptRefKind) string {
	return "refs/jean/checkpoints/" + id + "/" + string(kind)
}

// ckptCaptureCommits captures the working tree (tracked and untracked, not
// ignored) and the real index as commits, without touching HEAD or the index.
// The index commit is the working commit's parent, so one ref keeps both.
func ckptCaptureCommits(repoPath, message string) (working, index string, err error) {
	gitDir, ok := ckptGitDir(repoPath)
	if !ok {
		return "", "", fmt.Errorf("Not a git repository: %s", repoPath)
	}
	tmpIndex := filepath.Join(gitDir, "jean-checkpoint-index-"+core.NewUUID())
	defer os.Remove(tmpIndex)

	indexTree, err := ckptGit(repoPath, "", "write-tree")
	if err != nil {
		return "", "", err
	}
	indexArgs := []string{"commit-tree", indexTree}
	if parent := ckptHeadCommit(repoPath); parent != nil {
		indexArgs = append(indexArgs, "-p", *parent)
	}
	if index, err = ckptGit(repoPath, "", append(indexArgs, "-m", message+":index")...); err != nil {
		return "", "", err
	}

	seed := []string{"read-tree", "--empty"}
	if gitHasHead(repoPath) {
		seed = []string{"read-tree", "HEAD"}
	}
	if _, err := ckptGit(repoPath, tmpIndex, seed...); err != nil {
		return "", "", err
	}
	// -A respects .gitignore, so build artifacts stay out.
	if _, err := ckptGit(repoPath, tmpIndex, "add", "-A", "--"); err != nil {
		return "", "", err
	}
	tree, err := ckptGit(repoPath, tmpIndex, "write-tree")
	if err != nil {
		return "", "", err
	}
	if tree == "" {
		return "", "", errors.New("git write-tree returned empty tree hash")
	}
	working, err = ckptGit(repoPath, "", "commit-tree", tree, "-p", index, "-m", message)
	if err != nil {
		return "", "", err
	}
	if len(working) < 7 {
		return "", "", fmt.Errorf("Unexpected commit hash: %s", working)
	}
	return working, index, nil
}

func ckptUpdateRef(repoPath, id string, kind ckptRefKind, commit string) error {
	_, err := ckptGit(repoPath, "", "update-ref", ckptRef(id, kind), commit)
	return err
}

func ckptDeleteRefs(repoPath, id string) {
	for _, ref := range []string{ckptRef(id, ckptRefStart), ckptRef(id, ckptRefEnd), "refs/jean/checkpoints/" + id} {
		_, _ = ckptGit(repoPath, "", "update-ref", "-d", ref) // the last is the pre-start/end legacy ref
	}
}

// ckptDiffCommits diffs from against to, or against the working tree (with
// untracked files) when to is "".
func ckptDiffCommits(repoPath, from, to string) (*GitDiff, error) {
	args := append(slices.Clone(gsNoQuotePathArgs), "diff", "--unified=3", from)
	if to != "" {
		args = append(args, to)
	}
	stdout, stderr, code, err := ckptExec(repoPath, "", args...)
	if err != nil {
		return nil, fmt.Errorf("Failed to run git diff: %v", err)
	}
	// Exit 1 means "there are differences".
	if code != 0 && code != 1 {
		return nil, fmt.Errorf("Git diff failed: %s", stderr)
	}
	rawPatch := platform.Lossy(stdout)
	files := ParseUnifiedDiff(rawPatch)

	if to == "" {
		for _, path := range ckptListUntracked(repoPath) {
			if slices.ContainsFunc(files, func(f DiffFile) bool { return f.Path == path }) {
				continue
			}
			file, ok := ckptUntrackedFileDiff(repoPath, path)
			if !ok {
				continue
			}
			if rawPatch != "" && !strings.HasSuffix(rawPatch, "\n") {
				rawPatch += "\n"
			}
			rawPatch += fmt.Sprintf("diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", path, path, path)
			files = append(files, file)
		}
	}

	diff := &GitDiff{DiffType: "checkpoint", BaseRef: from, TargetRef: to, Files: files, RawPatch: rawPatch}
	if to == "" {
		diff.TargetRef = "working directory"
	}
	for _, f := range files {
		diff.TotalAdditions += f.Additions
		diff.TotalDeletions += f.Deletions
	}
	return diff, nil
}

func ckptListUntracked(repoPath string) []string {
	out, err := ckptGit(repoPath, "", "-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil
	}
	return nonEmptyTrimmedLines(out)
}

func ckptUntrackedFileDiff(repoPath, relativePath string) (DiffFile, bool) {
	content, err := os.ReadFile(filepath.Join(repoPath, relativePath))
	if err != nil || !utf8.Valid(content) {
		return DiffFile{}, false
	}
	lines := gsLines(string(content))
	additions := uint32(len(lines))
	diffLines := make([]DiffLine, len(lines))
	for i, l := range lines {
		diffLines[i] = DiffLine{LineType: "addition", Content: l, NewLineNumber: new(uint32(i + 1))}
	}
	return DiffFile{
		Path:      relativePath,
		Status:    "added",
		Additions: additions,
		Hunks: []DiffHunk{{
			Header:   fmt.Sprintf("@@ -0,0 +1,%d @@", additions),
			NewStart: 1,
			NewLines: additions,
			Lines:    diffLines,
		}},
	}, true
}

// =============================================================================
// Exported API (the chat package creates and finalizes checkpoints around a run)
// =============================================================================

type CreateCheckpointArgs struct {
	WorktreeID    string
	WorktreePath  string
	SessionID     string
	RunID         *string
	UserMessageID *string
	UserMessage   string
}

// CreateCheckpoint snapshots the working tree before an agent turn.
func CreateCheckpoint(rt *core.Runtime, args CreateCheckpointArgs) (*AiCheckpoint, error) {
	id := core.NewUUID()
	start, startIndex, err := ckptCaptureCommits(args.WorktreePath, "jean-checkpoint:"+id)
	if err != nil {
		return nil, err
	}
	if err := ckptUpdateRef(args.WorktreePath, id, ckptRefStart, start); err != nil {
		return nil, err
	}
	checkpoint := AiCheckpoint{
		ID:                 id,
		WorktreeID:         args.WorktreeID,
		SessionID:          args.SessionID,
		RunID:              args.RunID,
		UserMessageID:      args.UserMessageID,
		UserMessagePreview: ckptTruncatePreview(args.UserMessage),
		CreatedAt:          core.NowSecs(),
		StartCommit:        start,
		StartIndexCommit:   &startIndex,
		HeadCommit:         ckptHeadCommit(args.WorktreePath),
		WorktreePath:       args.WorktreePath,
		Status:             CheckpointOpen,
		FilesChanged:       []CheckpointFileSummary{},
	}
	err = ckptUpdateStore(rt, args.WorktreeID, func(store *ckptStore) error {
		store.Checkpoints = append(store.Checkpoints, checkpoint)
		for len(store.Checkpoints) > ckptMaxPerWorktree {
			removed := store.Checkpoints[0]
			store.Checkpoints = store.Checkpoints[1:]
			ckptDeleteRefs(removed.WorktreePath, removed.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &checkpoint, nil
}

// FinalizeCheckpoint captures the end tree after the agent turn and records
// which files the turn changed. Finalizing twice returns the stored result.
func FinalizeCheckpoint(rt *core.Runtime, worktreeID, checkpointID string) (*AiCheckpoint, error) {
	lock := ckptLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	store, err := ckptLoadStore(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	cp := store.find(checkpointID)
	if cp == nil {
		return nil, ckptNotFound(checkpointID)
	}
	if cp.Status == CheckpointFinalized {
		return cp, nil
	}

	var endCommit *string
	if sha, _, err := ckptCaptureCommits(cp.WorktreePath, "jean-checkpoint-end:"+checkpointID); err != nil {
		log.Printf("[Checkpoint] failed to capture end tree for %s: %v", checkpointID, err)
	} else if err := ckptUpdateRef(cp.WorktreePath, checkpointID, ckptRefEnd, sha); err != nil {
		log.Printf("[Checkpoint] failed to protect end tree for %s: %v", checkpointID, err)
	} else {
		endCommit = &sha
	}

	diff, err := ckptDiffCommits(cp.WorktreePath, cp.StartCommit, deref(endCommit))
	if err != nil {
		log.Printf("[Checkpoint] finalize diff failed for %s: %v", checkpointID, err)
		diff = &GitDiff{Files: []DiffFile{}}
	}

	now := core.NowSecs()
	cp.EndCommit = endCommit
	cp.FilesChanged = make([]CheckpointFileSummary, len(diff.Files))
	for i, f := range diff.Files {
		cp.FilesChanged[i] = CheckpointFileSummary{Path: f.Path, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions}
	}
	cp.TotalAdditions = diff.TotalAdditions
	cp.TotalDeletions = diff.TotalDeletions
	cp.FinalizedAt = &now
	cp.Status = CheckpointFinalized
	result := *cp
	if err := ckptSaveStore(rt, worktreeID, store); err != nil {
		return nil, err
	}
	return &result, nil
}

func ckptGet(rt *core.Runtime, worktreeID, checkpointID string) (*AiCheckpoint, error) {
	store, err := ckptLoadStore(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	if cp := store.find(checkpointID); cp != nil {
		return cp, nil
	}
	return nil, ckptNotFound(checkpointID)
}

// =============================================================================
// Commands
// =============================================================================

type ckptCreateArgs struct {
	WorktreeID    string  `json:"worktreeId"`
	WorktreePath  string  `json:"worktreePath"`
	SessionID     string  `json:"sessionId"`
	RunID         *string `json:"runId"`
	UserMessageID *string `json:"userMessageId"`
	UserMessage   string  `json:"userMessage"`
}

func createAICheckpointCmd(_ context.Context, rt *core.Runtime, a ckptCreateArgs) (*AiCheckpoint, error) {
	return CreateCheckpoint(rt, CreateCheckpointArgs(a))
}

func listAICheckpointsCmd(_ context.Context, rt *core.Runtime, a worktreeIDArgs) ([]AiCheckpoint, error) {
	store, err := ckptLoadStore(rt, a.WorktreeID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(store.Checkpoints, func(i, j int) bool {
		return store.Checkpoints[i].CreatedAt > store.Checkpoints[j].CreatedAt
	})
	return store.Checkpoints, nil
}

type ckptIDArgs struct {
	WorktreeID   string `json:"worktreeId"`
	CheckpointID string `json:"checkpointId"`
}

func getAICheckpointCmd(_ context.Context, rt *core.Runtime, a ckptIDArgs) (*AiCheckpoint, error) {
	return ckptGet(rt, a.WorktreeID, a.CheckpointID)
}

type ckptDiffArgs struct {
	WorktreeID   string  `json:"worktreeId"`
	CheckpointID string  `json:"checkpointId"`
	Scope        *string `json:"scope"`
}

// getAICheckpointDiffCmd diffs start against the working tree, or against
// the end snapshot for scope "turn" once finalized.
func getAICheckpointDiffCmd(_ context.Context, rt *core.Runtime, a ckptDiffArgs) (*GitDiff, error) {
	cp, err := ckptGet(rt, a.WorktreeID, a.CheckpointID)
	if err != nil {
		return nil, err
	}
	to := ""
	if deref(a.Scope) == "turn" {
		to = deref(cp.EndCommit)
	}
	return ckptDiffCommits(cp.WorktreePath, cp.StartCommit, to)
}

// restoreAICheckpointCmd restores the whole worktree and index to the start
// snapshot and removes untracked files created since.
func restoreAICheckpointCmd(_ context.Context, rt *core.Runtime, a ckptIDArgs) (*AiCheckpoint, error) {
	var result AiCheckpoint
	err := ckptUpdateStore(rt, a.WorktreeID, func(store *ckptStore) error {
		cp := store.find(a.CheckpointID)
		if cp == nil {
			return ckptNotFound(a.CheckpointID)
		}
		repo := cp.WorktreePath
		if cp.StartIndexCommit != nil {
			if err := ckptRestoreCommits(repo, cp.StartCommit, *cp.StartIndexCommit); err != nil {
				return err
			}
		} else {
			// Legacy checkpoints lack the index snapshot: restore the tree,
			// then put back the index that exists now.
			currentIndex, err := ckptGit(repo, "", "write-tree")
			if err != nil {
				return err
			}
			if err := ckptRestoreCommits(repo, cp.StartCommit, currentIndex); err != nil {
				return err
			}
		}
		cp.Status = CheckpointRestored
		result = *cp
		return nil
	})
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("git-status")
	return &result, nil
}

// ckptRestoreCommits fills the worktree from its snapshot, cleans files
// created after capture, then resets only the index to its own snapshot.
func ckptRestoreCommits(repoPath, working, index string) error {
	if _, err := ckptGit(repoPath, "", "read-tree", "-u", "--reset", working); err != nil {
		return err
	}
	_, _ = ckptGit(repoPath, "", "clean", "-fd")
	_, err := ckptGit(repoPath, "", "read-tree", "--reset", index)
	return err
}

// ckptValidatedRestorePath joins a relative path onto the worktree and
// rejects anything that could reach outside it, symlinks included.
func ckptValidatedRestorePath(repo, filePath string) (string, error) {
	invalid := fmt.Errorf("Invalid checkpoint file path: %s", filePath)
	if filePath == "" || filepath.IsAbs(filePath) || filepath.VolumeName(filePath) != "" || strings.HasPrefix(filePath, "/") {
		return "", invalid
	}
	parts := strings.FieldsFunc(filepath.ToSlash(filePath), func(r rune) bool { return r == '/' })
	if len(parts) == 0 || parts[0] == "." {
		return "", invalid
	}
	// Rust's Path::components drops interior "." but keeps "..".
	if slices.Contains(parts, "..") {
		return "", invalid
	}
	canonicalRepo, err := canonicalize(repo)
	if err != nil {
		return "", fmt.Errorf("Failed to resolve worktree path: %v", err)
	}
	target := filepath.Join(canonicalRepo, filePath)
	if platform.Exists(target) {
		resolved, err := canonicalize(target)
		if err != nil {
			return "", fmt.Errorf("Failed to resolve checkpoint file path: %v", err)
		}
		if rel, err := filepath.Rel(canonicalRepo, resolved); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("Checkpoint file path escapes the worktree: %s", filePath)
		}
	}
	return target, nil
}

// ckptRestoreFile restores one path from the start snapshot, deleting it when
// the turn created it.
func ckptRestoreFile(rt *core.Runtime, worktreeID, checkpointID, filePath string) error {
	cp, err := ckptGet(rt, worktreeID, checkpointID)
	if err != nil {
		return err
	}
	repo, commit := cp.WorktreePath, cp.StartCommit
	full, err := ckptValidatedRestorePath(repo, filePath)
	if err != nil {
		return err
	}
	if _, err := ckptGit(repo, "", "cat-file", "-e", commit+":"+filePath); err == nil {
		_, err := ckptGit(repo, "", "checkout", commit, "--", filePath)
		return err
	}
	if kind, err := ckptRemovePath(full); err != nil {
		return fmt.Errorf("Failed to remove %s %s: %v", kind, filePath, err)
	}
	_, _ = ckptGit(repo, "", "rm", "-f", "--cached", "--ignore-unmatch", filePath)
	return nil
}

// ckptRemovePath removes a file or a directory tree; a missing path is fine.
// kind is "directory" or "file", for Rust's error wording.
func ckptRemovePath(full string) (kind string, err error) {
	info, statErr := os.Stat(full)
	if statErr != nil {
		return "file", nil
	}
	if info.IsDir() {
		return "directory", os.RemoveAll(full)
	}
	return "file", os.Remove(full)
}

type ckptFileArgs struct {
	WorktreeID   string `json:"worktreeId"`
	CheckpointID string `json:"checkpointId"`
	FilePath     string `json:"filePath"`
}

func restoreAICheckpointFileCmd(_ context.Context, rt *core.Runtime, a ckptFileArgs) (any, error) {
	if err := ckptRestoreFile(rt, a.WorktreeID, a.CheckpointID, a.FilePath); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("git-status")
	return nil, nil
}

func deleteAICheckpointCmd(_ context.Context, rt *core.Runtime, a ckptIDArgs) (any, error) {
	return nil, ckptUpdateStore(rt, a.WorktreeID, func(store *ckptStore) error {
		idx := slices.IndexFunc(store.Checkpoints, func(c AiCheckpoint) bool { return c.ID == a.CheckpointID })
		if idx < 0 {
			return ckptNotFound(a.CheckpointID)
		}
		removed := store.Checkpoints[idx]
		store.Checkpoints = slices.Delete(store.Checkpoints, idx, idx+1)
		ckptDeleteRefs(removed.WorktreePath, removed.ID)
		return nil
	})
}

func finalizeAICheckpointCmd(_ context.Context, rt *core.Runtime, a ckptIDArgs) (*AiCheckpoint, error) {
	return FinalizeCheckpoint(rt, a.WorktreeID, a.CheckpointID)
}
