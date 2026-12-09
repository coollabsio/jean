package projects

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Turn-scoped restore and overlap analysis of checkpoints.

const (
	ckptAIMaxFileChars = 24_000 // runes of each file embedded in the AI restore prompt
	ckptAIMaxFiles     = 8      // conflicted files sent to the model in one prompt
)

// RestorePathStatus classifies a path when restoring one agent turn.
type RestorePathStatus string

const (
	RestoreClean                   RestorePathStatus = "clean"
	RestoreConflictedLaterActivity RestorePathStatus = "conflictedLaterActivity"
	RestoreConflictedWorkingTree   RestorePathStatus = "conflictedWorkingTree"
	RestoreBinaryOrUnreadable      RestorePathStatus = "binaryOrUnreadable"
)

// debugName is the capitalized variant name, used in the AI prompt.
func (s RestorePathStatus) debugName() string {
	return strings.ToUpper(string(s[:1])) + string(s[1:])
}

type RestoreTurnMode string

const (
	RestoreCleanOnly    RestoreTurnMode = "cleanOnly"
	RestoreAllTurnFiles RestoreTurnMode = "allTurnFiles"
)

type RestorePathInfo struct {
	Path            string            `json:"path"`
	Status          RestorePathStatus `json:"status"`
	TurnStatus      *string           `json:"turnStatus,omitempty"`
	LaterSessionIDs []string          `json:"laterSessionIds"`
	Reason          *string           `json:"reason,omitempty"`
}

type CheckpointRestoreAnalysis struct {
	CheckpointID          string            `json:"checkpointId"`
	SessionID             string            `json:"sessionId"`
	WorktreeID            string            `json:"worktreeId"`
	TurnPaths             []string          `json:"turnPaths"`
	Paths                 []RestorePathInfo `json:"paths"`
	CleanCount            uint32            `json:"cleanCount"`
	ConflictCount         uint32            `json:"conflictCount"`
	OverlappingSessionIDs []string          `json:"overlappingSessionIds"`
	OpenCheckpoint        bool              `json:"openCheckpoint"`
}

type RestoreTurnResult struct {
	CheckpointID  string                    `json:"checkpointId"`
	Mode          RestoreTurnMode           `json:"mode"`
	RestoredPaths []string                  `json:"restoredPaths"`
	SkippedPaths  []string                  `json:"skippedPaths"`
	Analysis      CheckpointRestoreAnalysis `json:"analysis"`
}

type RestoreFileAction string

const (
	RestoreWrite  RestoreFileAction = "write"
	RestoreDelete RestoreFileAction = "delete"
	RestoreSkip   RestoreFileAction = "skip"
)

type RestoreFileProposal struct {
	Path    string            `json:"path"`
	Action  RestoreFileAction `json:"action"`
	Content *string           `json:"content,omitempty"` // full file content for write
	Reason  *string           `json:"reason,omitempty"`
}

// UnmarshalJSON requires path and action, and checks the action enum.
func (p *RestoreFileProposal) UnmarshalJSON(data []byte) error {
	var raw struct {
		Path    *string `json:"path"`
		Action  *string `json:"action"`
		Content *string `json:"content"`
		Reason  *string `json:"reason"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Path == nil {
		return errors.New("missing field `path`")
	}
	if raw.Action == nil {
		return errors.New("missing field `action`")
	}
	action := RestoreFileAction(*raw.Action)
	if action != RestoreWrite && action != RestoreDelete && action != RestoreSkip {
		return fmt.Errorf("unknown variant `%s`, expected one of `write`, `delete`, `skip`", *raw.Action)
	}
	*p = RestoreFileProposal{Path: *raw.Path, Action: action, Content: raw.Content, Reason: raw.Reason}
	return nil
}

type CheckpointRestoreProposal struct {
	CheckpointID string                    `json:"checkpointId"`
	Summary      string                    `json:"summary"`
	Files        []RestoreFileProposal     `json:"files"`
	CleanPaths   []string                  `json:"cleanPaths"`
	Analysis     CheckpointRestoreAnalysis `json:"analysis"`
}

type ApplyRestoreProposalResult struct {
	CheckpointID string   `json:"checkpointId"`
	AppliedPaths []string `json:"appliedPaths"`
	SkippedPaths []string `json:"skippedPaths"`
	Errors       []string `json:"errors"`
}

// =============================================================================
// File content helpers
// =============================================================================

// ckptDigest is what restore analysis needs from one version of a file. It
// is read as a stream: a large file is never held in memory. An absent file
// and an empty file have the same digest.
type ckptDigest struct {
	text bool // valid UTF-8
	sum  [sha256.Size]byte
}

var ckptAbsentDigest = ckptDigest{text: true, sum: sha256.Sum256(nil)}

// ckptDigestOf reads r to its end.
func ckptDigestOf(r io.Reader) (ckptDigest, error) {
	h := sha256.New()
	text := true
	buf := make([]byte, 64*1024)
	pending := 0 // bytes of a rune cut by the end of the last read
	for {
		n, err := r.Read(buf[pending:])
		h.Write(buf[pending : pending+n])
		if text {
			chunk := buf[:pending+n]
			end := len(chunk)
			for i := 1; i < utf8.UTFMax && i <= len(chunk); i++ {
				if utf8.RuneStart(chunk[len(chunk)-i]) {
					if !utf8.FullRune(chunk[len(chunk)-i:]) {
						end = len(chunk) - i
					}
					break
				}
			}
			text = utf8.Valid(chunk[:end])
			pending = copy(buf, chunk[end:])
		}
		if !text {
			pending = 0
		}
		if err == io.EOF {
			d := ckptDigest{text: text && pending == 0}
			h.Sum(d.sum[:0])
			return d, nil
		}
		if err != nil {
			return ckptDigest{}, err
		}
	}
}

// ckptBlobDigest digests `git show <commit>:<path>`.
func ckptBlobDigest(repo, commit, path string) ckptDigest {
	cmd := platform.SilentCommand("git", "show", commit+":"+path)
	cmd.Dir = repo
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return ckptAbsentDigest
	}
	d, err := ckptDigestOf(stdout)
	if err != nil {
		platform.KillAndReap(cmd)
		return ckptAbsentDigest
	}
	if cmd.Wait() != nil {
		return ckptAbsentDigest
	}
	return d
}

// ckptWDDigest digests the working-tree file.
func ckptWDDigest(repo, path string) ckptDigest {
	f, err := os.Open(filepath.Join(repo, path))
	if err != nil {
		return ckptAbsentDigest
	}
	defer f.Close()
	d, err := ckptDigestOf(f)
	if err != nil {
		return ckptAbsentDigest
	}
	return d
}

// ckptAIReadBytes is enough bytes for more than ckptAIMaxFileChars runes, so
// ckptTruncateForAI still marks a longer file as truncated.
const ckptAIReadBytes = (ckptAIMaxFileChars + 1) * utf8.UTFMax

// ckptPrefix reads at most ckptAIReadBytes and drops a rune cut by the limit.
func ckptPrefix(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, ckptAIReadBytes))
	if err != nil {
		return nil, err
	}
	if len(b) == ckptAIReadBytes {
		for i := 1; i < utf8.UTFMax; i++ {
			if utf8.RuneStart(b[len(b)-i]) {
				if !utf8.FullRune(b[len(b)-i:]) {
					b = b[:len(b)-i]
				}
				break
			}
		}
	}
	return b, nil
}

// ckptBlobAt is the start of `git show <commit>:<path>` for the AI restore
// prompt, nil when absent.
func ckptBlobAt(repo, commit, path string) []byte {
	cmd := platform.SilentCommand("git", "show", commit+":"+path)
	cmd.Dir = repo
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	b, err := ckptPrefix(stdout)
	// Past the limit git still has output to write: do not wait for it.
	platform.KillAndReap(cmd)
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

// ckptWDBytes is the start of the working-tree file for the AI restore
// prompt, nil when missing or unreadable.
func ckptWDBytes(repo, path string) []byte {
	f, err := os.Open(filepath.Join(repo, path))
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := ckptPrefix(f)
	if err != nil {
		return nil
	}
	return b
}

// ckptText returns UTF-8 text, or nil for missing or non-UTF-8 content.
func ckptText(b []byte) *string {
	if b == nil || !utf8.Valid(b) {
		return nil
	}
	s := string(b)
	return &s
}

func ckptTurnPaths(cp *AiCheckpoint) []string {
	if len(cp.FilesChanged) > 0 {
		paths := make([]string, len(cp.FilesChanged))
		for i, f := range cp.FilesChanged {
			paths[i] = f.Path
		}
		return paths
	}
	// No finalize stats: fall back to start→end (or start→working tree).
	diff, err := ckptDiffCommits(cp.WorktreePath, cp.StartCommit, deref(cp.EndCommit))
	if err != nil {
		return []string{}
	}
	paths := make([]string, len(diff.Files))
	for i, f := range diff.Files {
		paths[i] = f.Path
	}
	return paths
}

func ckptStrPtr(s string) *string { return &s }

// =============================================================================
// Analysis
// =============================================================================

// ckptAnalyze reports whether restoring this turn would collide with later work.
func ckptAnalyze(rt *core.Runtime, worktreeID, checkpointID string) (*CheckpointRestoreAnalysis, error) {
	store, err := ckptLoadStore(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	found := store.find(checkpointID)
	if found == nil {
		return nil, ckptNotFound(checkpointID)
	}
	cp := *found
	turnPaths := ckptTurnPaths(&cp)
	statusOf := map[string]string{}
	for _, f := range cp.FilesChanged {
		statusOf[f.Path] = f.Status
	}

	// path -> sessions of later checkpoints that touched it. Equal timestamps
	// count as later when the id sorts after this one.
	laterTouches := map[string][]string{}
	for i := range store.Checkpoints {
		other := &store.Checkpoints[i]
		if other.ID == cp.ID || other.CreatedAt < cp.CreatedAt || (other.CreatedAt == cp.CreatedAt && other.ID <= cp.ID) {
			continue
		}
		for _, path := range ckptTurnPaths(other) {
			if slices.Contains(turnPaths, path) {
				laterTouches[path] = append(laterTouches[path], other.SessionID)
			}
		}
	}
	for path, sessions := range laterTouches {
		slices.Sort(sessions)
		laterTouches[path] = slices.Compact(sessions)
	}

	repo := cp.WorktreePath
	paths := make([]RestorePathInfo, 0, len(turnPaths))
	overlapping := []string{}
	for _, path := range turnPaths {
		later := laterTouches[path]
		if later == nil {
			later = []string{}
		}
		info := RestorePathInfo{Path: path, LaterSessionIDs: []string{}}
		if s, ok := statusOf[path]; ok {
			info.TurnStatus = &s
		}

		end := ckptAbsentDigest
		if cp.EndCommit != nil {
			end = ckptBlobDigest(repo, *cp.EndCommit, path)
		}
		wd := ckptWDDigest(repo, path)

		switch {
		case !end.text || !wd.text:
			info.Status = RestoreBinaryOrUnreadable
			info.LaterSessionIDs = later
			info.Reason = ckptStrPtr("Binary or non-UTF8 content — use deterministic restore only")
		case len(later) > 0:
			for _, s := range later {
				if s != cp.SessionID {
					overlapping = append(overlapping, s)
				}
			}
			info.Status = RestoreConflictedLaterActivity
			info.LaterSessionIDs = later
			info.Reason = ckptStrPtr("Later agent turn(s) in this worktree also modified this file")
		case cp.EndCommit != nil && end.sum != wd.sum:
			// Missing at both ends compares equal: deleted and still gone.
			info.Status = RestoreConflictedWorkingTree
			info.Reason = ckptStrPtr("Working tree no longer matches this turn's end state")
		default:
			info.Status = RestoreClean
		}
		paths = append(paths, info)
	}
	slices.Sort(overlapping)

	var clean uint32
	for _, p := range paths {
		if p.Status == RestoreClean {
			clean++
		}
	}
	return &CheckpointRestoreAnalysis{
		CheckpointID:          cp.ID,
		SessionID:             cp.SessionID,
		WorktreeID:            cp.WorktreeID,
		TurnPaths:             turnPaths,
		Paths:                 paths,
		CleanCount:            clean,
		ConflictCount:         uint32(len(paths)) - clean,
		OverlappingSessionIDs: slices.Compact(overlapping),
		OpenCheckpoint:        cp.Status == CheckpointOpen,
	}, nil
}

func analyzeAICheckpointRestoreCmd(_ context.Context, rt *core.Runtime, a ckptIDArgs) (*CheckpointRestoreAnalysis, error) {
	return ckptAnalyze(rt, a.WorktreeID, a.CheckpointID)
}

// =============================================================================
// Restore
// =============================================================================

// ckptRestorePaths restores each path from the start snapshot; failures are
// logged and returned as skipped.
func ckptRestorePaths(rt *core.Runtime, worktreeID, checkpointID string, paths []string) (restored, skipped []string) {
	restored, skipped = []string{}, []string{}
	for _, path := range paths {
		if err := ckptRestoreFile(rt, worktreeID, checkpointID, path); err != nil {
			log.Printf("[Checkpoint] turn restore failed for %s: %v", path, err)
			skipped = append(skipped, path)
			continue
		}
		restored = append(restored, path)
	}
	return restored, skipped
}

// ckptMarkRestored sets the status of a checkpoint that still exists.
func ckptMarkRestored(rt *core.Runtime, worktreeID, checkpointID string) error {
	lock := ckptLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	store, err := ckptLoadStore(rt, worktreeID)
	if err != nil {
		return err
	}
	cp := store.find(checkpointID)
	if cp == nil {
		return nil
	}
	cp.Status = CheckpointRestored
	return ckptSaveStore(rt, worktreeID, store)
}

type ckptTurnArgs struct {
	WorktreeID   string  `json:"worktreeId"`
	CheckpointID string  `json:"checkpointId"`
	Mode         *string `json:"mode"`
}

func ckptParseTurnMode(mode string) RestoreTurnMode {
	switch mode {
	case "allTurnFiles", "all_turn_files", "all":
		return RestoreAllTurnFiles
	default:
		return RestoreCleanOnly
	}
}

// restoreAICheckpointTurnCmd restores only the files this turn changed,
// optionally only the clean ones.
func restoreAICheckpointTurnCmd(_ context.Context, rt *core.Runtime, a ckptTurnArgs) (*RestoreTurnResult, error) {
	mode := ckptParseTurnMode(deref(a.Mode))
	analysis, err := ckptAnalyze(rt, a.WorktreeID, a.CheckpointID)
	if err != nil {
		return nil, err
	}
	if len(analysis.TurnPaths) == 0 {
		return nil, errors.New("No turn file list available for this checkpoint (empty or not finalized)")
	}

	toRestore, skipped := analysis.TurnPaths, []string{}
	if mode == RestoreCleanOnly {
		toRestore = []string{}
		for _, p := range analysis.Paths {
			if p.Status == RestoreClean {
				toRestore = append(toRestore, p.Path)
			} else {
				skipped = append(skipped, p.Path)
			}
		}
	}
	restored, failed := ckptRestorePaths(rt, a.WorktreeID, a.CheckpointID, toRestore)
	skipped = append(skipped, failed...)

	if len(restored) > 0 {
		if err := ckptMarkRestored(rt, a.WorktreeID, a.CheckpointID); err != nil {
			return nil, err
		}
	}
	rt.EmitCacheInvalidation("git-status")
	return &RestoreTurnResult{CheckpointID: a.CheckpointID, Mode: mode, RestoredPaths: restored, SkippedPaths: skipped, Analysis: *analysis}, nil
}

type ckptApplyArgs struct {
	WorktreeID            string                `json:"worktreeId"`
	CheckpointID          string                `json:"checkpointId"`
	Files                 []RestoreFileProposal `json:"files"`
	AlsoRestoreCleanPaths []string              `json:"alsoRestoreCleanPaths"`
}

// applyAICheckpointRestoreProposalCmd applies accepted write/delete proposals
// after restoring the listed clean paths from the start snapshot.
func applyAICheckpointRestoreProposalCmd(_ context.Context, rt *core.Runtime, a ckptApplyArgs) (*ApplyRestoreProposalResult, error) {
	cp, err := ckptGet(rt, a.WorktreeID, a.CheckpointID)
	if err != nil {
		return nil, err
	}
	applied, skipped := ckptRestorePaths(rt, a.WorktreeID, a.CheckpointID, a.AlsoRestoreCleanPaths)
	errs := []string{}
	fail := func(path string, err any) { errs = append(errs, fmt.Sprintf("%s: %v", path, err)) }

	for _, file := range a.Files {
		switch file.Action {
		case RestoreSkip:
			skipped = append(skipped, file.Path)
		case RestoreDelete:
			full, err := ckptValidatedRestorePath(cp.WorktreePath, file.Path)
			if err != nil {
				fail(file.Path, err)
				continue
			}
			if _, err := ckptRemovePath(full); err != nil {
				fail(file.Path, err)
				continue
			}
			_, _ = ckptGit(cp.WorktreePath, "", "rm", "-f", "--cached", "--ignore-unmatch", file.Path)
			applied = append(applied, file.Path)
		case RestoreWrite:
			if file.Content == nil {
				fail(file.Path, "write action missing content")
				continue
			}
			full, err := ckptValidatedRestorePath(cp.WorktreePath, file.Path)
			if err != nil {
				fail(file.Path, err)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				fail(file.Path, err)
				continue
			}
			if err := os.WriteFile(full, []byte(*file.Content), 0o644); err != nil {
				fail(file.Path, err)
				continue
			}
			applied = append(applied, file.Path)
		}
	}

	if len(applied) > 0 {
		if err := ckptMarkRestored(rt, a.WorktreeID, a.CheckpointID); err != nil {
			return nil, err
		}
	}
	rt.EmitCacheInvalidation("git-status")
	return &ApplyRestoreProposalResult{CheckpointID: a.CheckpointID, AppliedPaths: applied, SkippedPaths: skipped, Errors: errs}, nil
}

// =============================================================================
// AI restore proposal
// =============================================================================

// CheckpointRestoreSchema is the JSON schema the AI restore answer must match.
const CheckpointRestoreSchema = `{"type":"object","properties":{"summary":{"type":"string","description":"Brief summary of the proposed undo"},"files":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string"},"action":{"type":"string","enum":["write","delete","skip"]},"content":{"type":"string","description":"Full file content when action is write; omit or empty for delete/skip"},"reason":{"type":"string"}},"required":["path","action"],"additionalProperties":false}}},"required":["summary","files"],"additionalProperties":false}`

const ckptRestorePrompt = `You are undoing one AI agent turn in a shared git worktree while preserving later work from other sessions or the user.

For each conflicted file you receive three versions:
- BASE: file content before the agent turn we want to undo
- A_END: file content right after that agent turn
- CURRENT: working tree now (may include later edits we must keep)

Goal: produce the file as if the target agent turn never happened, but keep later intent from CURRENT when it is not part of A_END's changes.

Rules:
1. Prefer surgical undo of the turn's intent over wholesale rewrite.
2. If CURRENT equals A_END, restoring to BASE (or delete if BASE missing) is correct.
3. If later edits clearly layered on top of A_END, keep those later edits while removing the turn's contribution when possible.
4. If you cannot safely merge, action=skip and explain why in reason.
5. action=delete only when the turn added the file and CURRENT should not keep it.
6. action=write requires the COMPLETE file content (not a patch).
7. Only include the conflicted paths listed below. Do not invent paths.
8. Return JSON matching the schema exactly.

User message that started the turn to undo:
{user_message}

Conflicted files:
{files_block}
`

// CheckpointRestoreRequest is one AI restore one-shot.
type CheckpointRestoreRequest struct {
	Prompt          string
	Model           string // "sonnet" when the caller gave none
	Schema          string // CheckpointRestoreSchema
	WorktreeID      string
	WorkingDir      string
	ReasoningEffort *string
}

// GenerateCheckpointRestoreJSON runs the AI one-shot for
// propose_ai_checkpoint_restore and returns the JSON object it answered
// (magic-prompt backend routing, structured output, JSON extraction). The
// chat package installs it; until
// then a proposal with conflicted files fails.
var GenerateCheckpointRestoreJSON func(rt *core.Runtime, req CheckpointRestoreRequest) (string, error)

type ckptConflictContext struct {
	path                                     string
	status                                   RestorePathStatus
	reason                                   string
	base, aEnd, current                      string
	baseMissing, aEndMissing, currentMissing bool
}

func ckptTruncateForAI(text *string) string {
	if text == nil {
		return ""
	}
	if utf8.RuneCountInString(*text) <= ckptAIMaxFileChars {
		return *text
	}
	return string([]rune(*text)[:ckptAIMaxFileChars]) + "\n\n… [truncated for AI restore prompt]"
}

// ckptConflictContexts builds BASE / A_END / CURRENT for conflicted text paths.
func ckptConflictContexts(cp *AiCheckpoint, analysis *CheckpointRestoreAnalysis) []ckptConflictContext {
	repo := cp.WorktreePath
	contexts := []ckptConflictContext{}
	for _, info := range analysis.Paths {
		if info.Status == RestoreClean || info.Status == RestoreBinaryOrUnreadable {
			continue
		}
		if len(contexts) >= ckptAIMaxFiles {
			break
		}
		base := ckptText(ckptBlobAt(repo, cp.StartCommit, info.Path))
		var aEnd *string
		if cp.EndCommit != nil {
			aEnd = ckptText(ckptBlobAt(repo, *cp.EndCommit, info.Path))
		}
		current := ckptText(ckptWDBytes(repo, info.Path))
		contexts = append(contexts, ckptConflictContext{
			path: info.Path, status: info.Status, reason: deref(info.Reason),
			base: ckptTruncateForAI(base), aEnd: ckptTruncateForAI(aEnd), current: ckptTruncateForAI(current),
			baseMissing: base == nil, aEndMissing: aEnd == nil, currentMissing: current == nil,
		})
	}
	return contexts
}

func ckptFormatConflictFiles(contexts []ckptConflictContext) string {
	or := func(missing bool, placeholder, text string) string {
		if missing {
			return placeholder
		}
		return text
	}
	var b strings.Builder
	for i, c := range contexts {
		fmt.Fprintf(&b, "\n### File %d — `%s`\nStatus: %s\nReason: %s\nMissing: base=%t a_end=%t current=%t\n\n<<<<BASE\n%s\nBASE>>>>\n\n<<<<A_END\n%s\nA_END>>>>\n\n<<<<CURRENT\n%s\nCURRENT>>>>\n",
			i+1, c.path, c.status.debugName(), c.reason,
			c.baseMissing, c.aEndMissing, c.currentMissing,
			or(c.baseMissing, "(file did not exist)", c.base),
			or(c.aEndMissing, "(file did not exist at end of turn)", c.aEnd),
			or(c.currentMissing, "(file missing in working tree)", c.current))
	}
	return b.String()
}

type ckptAIRestoreFile struct {
	Path    string  `json:"path"`
	Action  string  `json:"action"`
	Content *string `json:"content"`
	Reason  *string `json:"reason"`
}

// ckptMapAIRestoreFiles keeps only allowed paths; unknown actions become write.
func ckptMapAIRestoreFiles(raw []ckptAIRestoreFile, allowed []string) []RestoreFileProposal {
	out := []RestoreFileProposal{}
	for _, f := range raw {
		if !slices.Contains(allowed, f.Path) {
			continue
		}
		action := RestoreWrite
		switch strings.ToLower(f.Action) {
		case "delete":
			action = RestoreDelete
		case "skip":
			action = RestoreSkip
		}
		out = append(out, RestoreFileProposal{Path: f.Path, Action: action, Content: f.Content, Reason: f.Reason})
	}
	return out
}

type ckptProposeArgs struct {
	WorktreeID      string  `json:"worktreeId"`
	CheckpointID    string  `json:"checkpointId"`
	Model           *string `json:"model"`
	ReasoningEffort *string `json:"reasoningEffort"`
}

// proposeAICheckpointRestoreCmd proposes an AI-assisted restore for the
// conflicted turn paths. It writes nothing.
func proposeAICheckpointRestoreCmd(_ context.Context, rt *core.Runtime, a ckptProposeArgs) (*CheckpointRestoreProposal, error) {
	analysis, err := ckptAnalyze(rt, a.WorktreeID, a.CheckpointID)
	if err != nil {
		return nil, err
	}
	cp, err := ckptGet(rt, a.WorktreeID, a.CheckpointID)
	if err != nil {
		return nil, err
	}
	contexts := ckptConflictContexts(cp, analysis)
	cleanPaths := []string{}
	for _, p := range analysis.Paths {
		if p.Status == RestoreClean {
			cleanPaths = append(cleanPaths, p.Path)
		}
	}
	proposal := &CheckpointRestoreProposal{CheckpointID: a.CheckpointID, Files: []RestoreFileProposal{}, CleanPaths: cleanPaths, Analysis: *analysis}

	if len(contexts) == 0 {
		proposal.Summary = "No files to restore for this turn."
		if analysis.CleanCount > 0 {
			proposal.Summary = "No conflicted files — clean paths can be restored deterministically."
		}
		return proposal, nil
	}

	if GenerateCheckpointRestoreJSON == nil {
		return nil, errors.New("AI checkpoint restore is not available yet")
	}
	model := "sonnet"
	if a.Model != nil {
		model = *a.Model
	}
	prompt := strings.NewReplacer("{user_message}", cp.UserMessagePreview, "{files_block}", ckptFormatConflictFiles(contexts)).Replace(ckptRestorePrompt)
	jsonStr, err := GenerateCheckpointRestoreJSON(rt, CheckpointRestoreRequest{
		Prompt: prompt, Model: model, Schema: CheckpointRestoreSchema,
		WorktreeID: a.WorktreeID, WorkingDir: cp.WorktreePath, ReasoningEffort: a.ReasoningEffort,
	})
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Summary *string              `json:"summary"`
		Files   *[]ckptAIRestoreFile `json:"files"`
	}
	err = json.Unmarshal([]byte(jsonStr), &parsed)
	if err == nil && (parsed.Summary == nil || parsed.Files == nil) {
		err = errors.New("missing field `summary` or `files`")
	}
	if err != nil {
		log.Printf("[Checkpoint] AI restore parse failed: %v; raw=%s", err, jsonStr)
		return nil, fmt.Errorf("Failed to parse AI restore proposal: %v", err)
	}

	allowed := make([]string, len(contexts))
	for i, c := range contexts {
		allowed[i] = c.path
	}
	proposal.Summary = *parsed.Summary
	proposal.Files = ckptMapAIRestoreFiles(*parsed.Files, allowed)
	return proposal, nil
}
