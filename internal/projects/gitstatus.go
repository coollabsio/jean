package projects

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/projects/git_status.rs plus the get_worktree_changes,
// fetch_worktrees_status and get_git_diff commands.

func init() {
	core.CommandRequired("get_worktree_changes", []string{"worktree_id"}, getWorktreeChanges)
	core.CommandRequired("fetch_worktrees_status", []string{"project_id"}, fetchWorktreesStatus)
	core.CommandRequired("get_git_diff", []string{"worktree_path", "diff_type"}, getGitDiffCmd)
}

// Untracked files larger than this count as one added line in the poll stats.
const gsUntrackedLineCountMaxBytes = 1024 * 1024

// gsNoQuotePathArgs force raw UTF-8 paths instead of C-quoted octal escapes
// (issue #631).
var gsNoQuotePathArgs = []string{"-c", "core.quotePath=false"}

// ActiveWorktreeInfo is the worktree a status calculation runs for.
type ActiveWorktreeInfo struct {
	WorktreeID   string
	WorktreePath string
	BaseBranch   string
	// BaseRemote is the remote the base branch lives on when it was picked
	// explicitly (e.g. "fork"); nil means origin.
	BaseRemote   *string
	PRNumber     *uint32
	PRURL        *string
	PRPushRemote *string
	PRPushBranch *string
}

// GitBranchStatus is a worktree's status relative to its base branch.
type GitBranchStatus struct {
	WorktreeID            string  `json:"worktree_id"`
	CurrentBranch         string  `json:"current_branch"`
	BaseBranch            string  `json:"base_branch"`
	BaseRemote            *string `json:"base_remote,omitempty"`
	BehindCount           uint32  `json:"behind_count"`
	AheadCount            uint32  `json:"ahead_count"`
	HasUpdates            bool    `json:"has_updates"`
	CheckedAt             uint64  `json:"checked_at"`
	UncommittedAdded      uint32  `json:"uncommitted_added"`
	UncommittedRemoved    uint32  `json:"uncommitted_removed"`
	BranchDiffAdded       uint32  `json:"branch_diff_added"`
	BranchDiffRemoved     uint32  `json:"branch_diff_removed"`
	BaseBranchAheadCount  uint32  `json:"base_branch_ahead_count"`
	BaseBranchBehindCount uint32  `json:"base_branch_behind_count"`
	WorktreeAheadCount    uint32  `json:"worktree_ahead_count"`
	UnpushedCount         uint32  `json:"unpushed_count"`
}

// infoForWorktree builds the status input for a stored worktree.
func infoForWorktree(w *Worktree, baseBranch string) ActiveWorktreeInfo {
	return ActiveWorktreeInfo{
		WorktreeID:   w.ID,
		WorktreePath: w.Path,
		BaseBranch:   baseBranch,
		BaseRemote:   w.BaseRemote,
		PRNumber:     w.PRNumber,
		PRURL:        w.PRURL,
		PRPushRemote: w.PRPushRemote,
		PRPushBranch: w.PRPushBranch,
	}
}

// =============================================================================
// In-flight coalescing and fetch throttling
// =============================================================================

// gsInFlight holds worktree ids currently running a status calculation, so the
// pollers and project bootstrap do not launch duplicate git trees.
var gsInFlight = struct {
	sync.Mutex
	ids map[string]bool
}{ids: map[string]bool{}}

// gsAcquireStatusSlot returns a release func, or nil when the worktree is busy.
func gsAcquireStatusSlot(worktreeID string) func() {
	gsInFlight.Lock()
	defer gsInFlight.Unlock()
	if gsInFlight.ids[worktreeID] {
		return nil
	}
	gsInFlight.ids[worktreeID] = true
	return func() {
		gsInFlight.Lock()
		delete(gsInFlight.ids, worktreeID)
		gsInFlight.Unlock()
	}
}

// Background fetches of one remote branch within gsFetchTTL are skipped.
// Worktrees of one repository share refs, so one fetch serves all of them.
const (
	gsFetchTTL     = 25 * time.Second
	gsFetchTimeout = 30 * time.Second
)

type gsFetchKey struct{ commonDir, remote, branch string }

var (
	gsMu            sync.Mutex
	gsRecentFetches = map[gsFetchKey]time.Time{}
	gsCommonDirs    = map[string]string{}  // worktree path -> shared git dir
	gsGitDirs       = map[string]*string{} // worktree path -> own git dir (nil: none)
)

func gsGitCommonDir(repoPath string) string {
	gsMu.Lock()
	dir, ok := gsCommonDirs[repoPath]
	gsMu.Unlock()
	if ok {
		return dir
	}
	r, err := runGit(repoPath, "rev-parse", "--git-common-dir")
	if err != nil || !r.ok {
		return repoPath
	}
	// Relative for the main checkout (".git"); absolute for linked worktrees.
	dir = strings.TrimSpace(r.stdout)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repoPath, dir)
	}
	// Canonicalize so every worktree of a repository gets one key.
	if c, err := canonicalize(dir); err == nil {
		dir = c
	}
	gsMu.Lock()
	gsCommonDirs[repoPath] = dir
	gsMu.Unlock()
	return dir
}

func gsGitDir(repoPath string) *string {
	gsMu.Lock()
	dir, ok := gsGitDirs[repoPath]
	gsMu.Unlock()
	if ok {
		return dir
	}
	if r, err := runGit(repoPath, "rev-parse", "--absolute-git-dir"); err == nil && r.ok {
		s := strings.TrimSpace(r.stdout)
		dir = &s
	}
	gsMu.Lock()
	gsGitDirs[repoPath] = dir
	gsMu.Unlock()
	return dir
}

// FileStamp is the size and mtime of one git metadata file; Present is false
// when the file is missing.
type FileStamp struct {
	Present bool
	Size    int64
	ModTime int64 // UnixNano
}

// LocalChangeFingerprint stamps HEAD (checkout), index (stage, commit) and
// logs/HEAD (commit, reset, rebase, merge, pull). A change means the status
// must be recomputed. Working-tree edits do not show here. Compare with ==.
type LocalChangeFingerprint [3]FileStamp

// GetLocalChangeFingerprint is Rust's local_change_fingerprint. A path that is
// not a repository gives the zero fingerprint.
func GetLocalChangeFingerprint(repoPath string) LocalChangeFingerprint {
	var fp LocalChangeFingerprint
	dir := gsGitDir(repoPath)
	if dir == nil {
		return fp
	}
	for i, name := range []string{"HEAD", "index", "logs/HEAD"} {
		if info, err := os.Stat(filepath.Join(*dir, name)); err == nil {
			fp[i] = FileStamp{Present: true, Size: info.Size(), ModTime: info.ModTime().UnixNano()}
		}
	}
	return fp
}

// gsClaimFetch reports whether no fetch of this branch ran in the repository
// within gsFetchTTL. Failed fetches count too, so an offline remote is not
// retried on every poll.
func gsClaimFetch(repoPath, remote, branch string) bool {
	key := gsFetchKey{gsGitCommonDir(repoPath), remote, branch}
	gsMu.Lock()
	defer gsMu.Unlock()
	now := time.Now()
	if last, ok := gsRecentFetches[key]; ok && now.Sub(last) < gsFetchTTL {
		return false
	}
	for k, last := range gsRecentFetches {
		if now.Sub(last) >= gsFetchTTL {
			delete(gsRecentFetches, k)
		}
	}
	gsRecentFetches[key] = now
	return true
}

// gsFetchRemoteBranch is a best-effort fetch of one branch, at most once per
// gsFetchTTL per repository. It returns true when a fetch ran (even a failed one).
func gsFetchRemoteBranch(repoPath, remote, branch string) bool {
	if !gsClaimFetch(repoPath, remote, branch) {
		return false
	}
	cmd := platform.SilentCommand("git", "fetch", remote, branch)
	cmd.Dir = repoPath
	// A background fetch must never wait for credentials it cannot get.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := platform.OutputWithTimeout(cmd, gsFetchTimeout)
	switch {
	case err != nil:
		log.Printf("Failed to run git fetch: %v", err)
	case out.TimedOut:
		log.Printf("git fetch %s %s timed out after %ds", remote, branch, int(gsFetchTimeout.Seconds()))
	case !cmd.ProcessState.Success():
		stderr := platform.Lossy(out.Stderr)
		if !strings.Contains(stderr, "does not appear to be a git repository") &&
			!strings.Contains(stderr, "Could not read from remote") &&
			!strings.Contains(stderr, "couldn't find remote ref") {
			log.Printf("Failed to fetch %s/%s: %s", remote, branch, stderr)
		}
	}
	return true
}

// =============================================================================
// Local git queries
// =============================================================================

// gsUpstream is the upstream a local branch tracks.
type gsUpstream struct {
	trackingRef string // e.g. "fork/feature"
	remote      string // "." when the upstream is another local branch
	branch      string // branch name on the remote
}

func gsGetUpstream(repoPath, branch string) *gsUpstream {
	r, err := runGit(repoPath, "for-each-ref",
		"--format=%(upstream:short)%00%(upstream:remotename)%00%(upstream:remoteref)",
		"refs/heads/"+branch)
	if err != nil || !r.ok {
		return nil
	}
	return gsParseUpstream(r.stdout)
}

func gsParseUpstream(line string) *gsUpstream {
	fields := strings.Split(strings.TrimRight(line, "\r\n"), "\x00")
	if len(fields) < 3 || fields[0] == "" || fields[1] == "" {
		return nil
	}
	return &gsUpstream{trackingRef: fields[0], remote: fields[1], branch: strings.TrimPrefix(fields[2], "refs/heads/")}
}

// gsCheckoutBranchLabel is the branch name, or the short commit id when HEAD
// is detached (git.rs checkout_branch_label).
func gsCheckoutBranchLabel(repoPath string) (string, error) {
	branch, err := currentBranch(repoPath)
	if err != nil || branch != "HEAD" {
		return branch, err
	}
	r, err := runGit(repoPath, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to read HEAD: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to read detached HEAD: %s", strings.TrimSpace(r.stderr))
	}
	oid := strings.TrimSpace(r.stdout)
	if oid == "" {
		return "", fmt.Errorf("Failed to read detached HEAD")
	}
	if len(oid) > 7 {
		oid = oid[:7]
	}
	return oid, nil
}

// gsLines is Rust's str::lines: split on \n, drop one trailing \r per line,
// no trailing empty line.
func gsLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func gsParseU32(s string) uint32 {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

// gsSumNumstat totals `git diff --numstat` output. Binary files show "-".
func gsSumNumstat(out string) (added, removed uint32) {
	for _, line := range gsLines(out) {
		parts := strings.Split(line, "\t")
		if len(parts) >= 2 {
			added += gsParseU32(parts[0])
			removed += gsParseU32(parts[1])
		}
	}
	return added, removed
}

// gsUntrackedFiles lists untracked, non-ignored files with raw UTF-8 paths.
func gsUntrackedFiles(repoPath string) []string {
	r, err := runGit(repoPath, append(gsNoQuotePathArgs, "ls-files", "--others", "--exclude-standard")...)
	if err != nil || !r.ok {
		return nil
	}
	var files []string
	for _, f := range gsLines(r.stdout) {
		if f != "" {
			files = append(files, f)
		}
	}
	return files
}

// gsReadText is Rust's fs::read_to_string: it fails on invalid UTF-8.
func gsReadText(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// gsUncommittedDiffStats counts lines added and removed in tracked changes
// (staged + unstaged vs HEAD, the same comparison get_git_diff uses) plus
// untracked files.
func gsUncommittedDiffStats(repoPath string) (added, removed uint32) {
	base := emptyTreeOID
	if gitHasHead(repoPath) {
		base = "HEAD"
	}
	if r, err := runGit(repoPath, "diff", base, "--numstat"); err == nil && r.ok {
		added, removed = gsSumNumstat(r.stdout)
	}
	for _, file := range gsUntrackedFiles(repoPath) {
		full := filepath.Join(repoPath, file)
		// This runs on every poll: do not read large files again and again.
		if info, err := os.Stat(full); err == nil && info.Size() > gsUntrackedLineCountMaxBytes {
			added++
		} else if content, ok := gsReadText(full); ok {
			added += max(uint32(len(gsLines(content))), 1)
		} else {
			added++
		}
	}
	return added, removed
}

// gsUntrackedFilesDiff renders untracked files as added DiffFiles and their
// unified-diff patch text.
func gsUntrackedFilesDiff(repoPath string) ([]DiffFile, string) {
	var files []DiffFile
	var patch strings.Builder
	for _, file := range gsUntrackedFiles(repoPath) {
		content, ok := gsReadText(filepath.Join(repoPath, file))
		if !ok {
			// Binary file or read error.
			files = append(files, DiffFile{Path: file, Status: "untracked", IsBinary: true, Hunks: []DiffHunk{}})
			continue
		}
		lines := gsLines(content)
		count := uint32(len(lines))
		diffLines := make([]DiffLine, len(lines))
		fmt.Fprintf(&patch, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", file, file, file, count)
		for i, l := range lines {
			n := uint32(i + 1)
			diffLines[i] = DiffLine{LineType: "addition", Content: l, NewLineNumber: &n}
			patch.WriteString("+" + l + "\n")
		}
		files = append(files, DiffFile{
			Path:      file,
			Status:    "untracked",
			Additions: count,
			Hunks: []DiffHunk{{
				Header:   fmt.Sprintf("@@ -0,0 +1,%d @@", count),
				NewStart: 1,
				NewLines: count,
				Lines:    diffLines,
			}},
		})
	}
	return files, patch.String()
}

// gsBaseRef is Rust's git_status::base_ref: "<remote>/<branch>", origin by default.
func gsBaseRef(baseRemote *string, baseBranch string) string {
	if baseRemote == nil {
		return "origin/" + baseBranch
	}
	return *baseRemote + "/" + baseBranch
}

func gsRefExists(repoPath, ref string) bool {
	return gitSucceeds(repoPath, "rev-parse", "--verify", "--quiet", ref)
}

// gsCountCommitsBetween counts from..to; 0 when either ref is missing.
func gsCountCommitsBetween(repoPath, from, to string) uint32 {
	r, err := runGit(repoPath, "rev-list", "--count", from+".."+to)
	if err != nil || !r.ok {
		return 0
	}
	return gsParseU32(strings.TrimSpace(r.stdout))
}

// gsBehindAhead is (behind, ahead) of local against upstream in one rev-list.
func gsBehindAhead(repoPath, upstream, local string) (behind, ahead uint32) {
	r, err := runGit(repoPath, "rev-list", "--left-right", "--count", upstream+"..."+local)
	if err != nil || !r.ok {
		return 0, 0
	}
	f := strings.Fields(r.stdout)
	if len(f) > 0 {
		behind = gsParseU32(f[0])
	}
	if len(f) > 1 {
		ahead = gsParseU32(f[1])
	}
	return behind, ahead
}

// =============================================================================
// Diff types and parsing
// =============================================================================

// DiffLine is one line of a hunk. LineType is "context", "addition" or "deletion".
type DiffLine struct {
	LineType      string  `json:"line_type"`
	Content       string  `json:"content"`
	OldLineNumber *uint32 `json:"old_line_number"`
	NewLineNumber *uint32 `json:"new_line_number"`
}

type DiffHunk struct {
	Header   string     `json:"header"`
	OldStart uint32     `json:"old_start"`
	OldLines uint32     `json:"old_lines"`
	NewStart uint32     `json:"new_start"`
	NewLines uint32     `json:"new_lines"`
	Lines    []DiffLine `json:"lines"`
}

// DiffFile is one file of a diff. Status is "added", "modified", "deleted",
// "renamed" or "untracked".
type DiffFile struct {
	Path      string     `json:"path"`
	OldPath   *string    `json:"old_path"`
	Status    string     `json:"status"`
	Additions uint32     `json:"additions"`
	Deletions uint32     `json:"deletions"`
	IsBinary  bool       `json:"is_binary"`
	Hunks     []DiffHunk `json:"hunks"`
}

// GitDiff is the get_git_diff and get_commit_diff response.
type GitDiff struct {
	DiffType       string     `json:"diff_type"`
	BaseRef        string     `json:"base_ref"`
	TargetRef      string     `json:"target_ref"`
	TotalAdditions uint32     `json:"total_additions"`
	TotalDeletions uint32     `json:"total_deletions"`
	Files          []DiffFile `json:"files"`
	RawPatch       string     `json:"raw_patch"`
}

func newGitDiff(diffType, baseRef, targetRef string, files []DiffFile, rawPatch string) *GitDiff {
	d := &GitDiff{DiffType: diffType, BaseRef: baseRef, TargetRef: targetRef, Files: files, RawPatch: rawPatch}
	if d.Files == nil {
		d.Files = []DiffFile{}
	}
	for _, f := range d.Files {
		d.TotalAdditions += f.Additions
		d.TotalDeletions += f.Deletions
	}
	return d
}

// gsUnescapeCStyle decodes git's C-style quoting (the text between quotes):
// \\, \", \n, \t, \r, \a, \b, \f, \v and 1-3 digit octal byte escapes.
func gsUnescapeCStyle(escaped string) string {
	b := []byte(escaped)
	out := make([]byte, 0, len(b))
	isOctal := func(c byte) bool { return c >= '0' && c <= '7' }
	for i := 0; i < len(b); {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			i++
			continue
		}
		c := b[i+1]
		i += 2
		switch c {
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case 'a':
			out = append(out, 0x07)
		case 'b':
			out = append(out, 0x08)
		case 'f':
			out = append(out, 0x0c)
		case 'v':
			out = append(out, 0x0b)
		default:
			if !isOctal(c) {
				out = append(out, c) // covers \\ and \"
				continue
			}
			val := c - '0'
			for count := 1; count < 3 && i < len(b) && isOctal(b[i]); count++ {
				val = val*8 + (b[i] - '0')
				i++
			}
			out = append(out, val)
		}
	}
	return platform.Lossy(out)
}

// gsUnquotePath strips surrounding quotes and C-unescapes, or returns the
// trimmed token as is.
func gsUnquotePath(token string) string {
	token = strings.TrimSpace(token)
	if len(token) >= 2 && token[0] == '"' && token[len(token)-1] == '"' {
		return gsUnescapeCStyle(token[1 : len(token)-1])
	}
	return token
}

func gsStripABPrefix(path string) string {
	if p, ok := strings.CutPrefix(path, "a/"); ok {
		return p
	}
	if p, ok := strings.CutPrefix(path, "b/"); ok {
		return p
	}
	return path
}

// gsTakeQuotedToken splits a leading C-quoted token (quotes included) off s.
func gsTakeQuotedToken(s string) (token, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t\n\r\f\v")
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	for i := 1; i < len(s); {
		switch s[i] {
		case '\\':
			i++
			if i >= len(s) {
				return "", "", false
			}
			if s[i] >= '0' && s[i] <= '7' {
				for count := 0; count < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7'; count++ {
					i++
				}
			} else {
				i++
			}
		case '"':
			return s[:i+1], s[i+1:], true
		default:
			i++
		}
	}
	return "", "", false
}

// gsParseDiffGitNewPath takes the new-side path from `diff --git a/<old> b/<new>`,
// with quoted paths, unquoted paths containing spaces, and renames.
func gsParseDiffGitNewPath(line string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "diff --git "))

	if strings.HasPrefix(rest, `"`) {
		if aTok, afterA, ok := gsTakeQuotedToken(rest); ok {
			if bTok, _, ok := gsTakeQuotedToken(afterA); ok {
				return gsStripABPrefix(gsUnquotePath(bTok))
			}
			return gsStripABPrefix(gsUnquotePath(aTok))
		}
	}

	if afterA, ok := strings.CutPrefix(rest, "a/"); ok {
		// Prefer an equal-path split (common for modifications).
		for searchAt := 0; ; {
			rel := strings.Index(afterA[searchAt:], " b/")
			if rel < 0 {
				break
			}
			idx := searchAt + rel
			if afterA[:idx] == afterA[idx+3:] {
				return afterA[:idx]
			}
			searchAt = idx + 1
		}
		// Rename: the first " b/" is the separator (best effort).
		if idx := strings.Index(afterA, " b/"); idx >= 0 {
			return afterA[idx+3:]
		}
		return afterA
	}

	parts := strings.Fields(rest)
	if len(parts) == 0 {
		return "unknown"
	}
	return gsStripABPrefix(parts[len(parts)-1])
}

// gsParseHunkHeader parses "@@ -a,b +c,d @@"; a missing count is 1.
func gsParseHunkHeader(header string) (oldStart, oldLines, newStart, newLines uint32, ok bool) {
	parts := strings.Fields(header)
	if len(parts) < 3 {
		return 0, 0, 0, 0, false
	}
	parseRange := func(s string) (uint32, uint32) {
		if start, count, found := strings.Cut(s, ","); found {
			return gsParseU32(start), gsParseU32(count)
		}
		return gsParseU32(s), 1
	}
	oldStart, oldLines = parseRange(strings.TrimLeft(parts[1], "-"))
	newStart, newLines = parseRange(strings.TrimLeft(parts[2], "+"))
	return oldStart, oldLines, newStart, newLines, true
}

// ParseUnifiedDiff parses git's unified diff output into files. Shared by
// get_git_diff and get_commit_diff.
func ParseUnifiedDiff(raw string) []DiffFile {
	files := []DiffFile{}
	var file *DiffFile
	var hunk *DiffHunk
	var oldNum, newNum uint32

	flushHunk := func() {
		if hunk != nil && file != nil {
			file.Hunks = append(file.Hunks, *hunk)
		}
		hunk = nil
	}
	flushFile := func() {
		flushHunk()
		if file != nil {
			files = append(files, *file)
		}
		file = nil
	}

	for _, line := range gsLines(raw) {
		switch {
		case strings.HasPrefix(line, "diff --git"):
			flushFile()
			file = &DiffFile{Path: gsParseDiffGitNewPath(line), Status: "modified", Hunks: []DiffHunk{}}
		case strings.HasPrefix(line, "new file mode"):
			if file != nil {
				file.Status = "added"
			}
		case strings.HasPrefix(line, "deleted file mode"):
			if file != nil {
				file.Status = "deleted"
			}
		case strings.HasPrefix(line, "rename from "):
			if file != nil {
				old := gsUnquotePath(strings.TrimPrefix(line, "rename from "))
				file.OldPath = &old
				file.Status = "renamed"
			}
		case strings.HasPrefix(line, "rename to "):
			if file != nil {
				file.Path = gsUnquotePath(strings.TrimPrefix(line, "rename to "))
			}
		case strings.HasPrefix(line, "Binary files"):
			if file != nil {
				file.IsBinary = true
			}
		case strings.HasPrefix(line, "@@"):
			flushHunk()
			if oStart, oLines, nStart, nLines, ok := gsParseHunkHeader(line); ok {
				oldNum, newNum = oStart, nStart
				hunk = &DiffHunk{Header: line, OldStart: oStart, OldLines: oLines, NewStart: nStart, NewLines: nLines, Lines: []DiffLine{}}
			}
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			if hunk != nil {
				n := newNum
				hunk.Lines = append(hunk.Lines, DiffLine{LineType: "addition", Content: line[1:], NewLineNumber: &n})
				newNum++
				if file != nil {
					file.Additions++
				}
			}
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			if hunk != nil {
				o := oldNum
				hunk.Lines = append(hunk.Lines, DiffLine{LineType: "deletion", Content: line[1:], OldLineNumber: &o})
				oldNum++
				if file != nil {
					file.Deletions++
				}
			}
		case strings.HasPrefix(line, " "):
			if hunk != nil {
				o, n := oldNum, newNum
				hunk.Lines = append(hunk.Lines, DiffLine{LineType: "context", Content: line[1:], OldLineNumber: &o, NewLineNumber: &n})
				oldNum++
				newNum++
			}
		}
	}
	flushFile()
	return files
}

// GetGitDiff returns the "uncommitted" (working directory vs HEAD, untracked
// files included) or "branch" (<base>...HEAD) diff of a repository.
func GetGitDiff(repoPath, diffType string, baseBranch, baseRemote *string) (*GitDiff, error) {
	base := "main"
	if baseBranch != nil {
		base = *baseBranch
	}
	qualifiedBase := gsBaseRef(baseRemote, base)
	hasHead := gitHasHead(repoPath)

	var baseRef, targetRef string
	var args []string
	switch diffType {
	case "uncommitted":
		baseRef, args = "empty tree", []string{"diff", emptyTreeOID, "--unified=3"}
		if hasHead {
			baseRef, args = "HEAD", []string{"diff", "HEAD", "--unified=3"}
		}
		targetRef = "working directory"
	case "branch":
		baseRef, targetRef = qualifiedBase, "HEAD"
		args = []string{"diff", "--unified=3", qualifiedBase + "...HEAD"}
	default:
		return nil, fmt.Errorf("Invalid diff_type: %s", diffType)
	}

	r, err := runGit(repoPath, append(append([]string{}, gsNoQuotePathArgs...), args...)...)
	if err != nil {
		return nil, fmt.Errorf("Failed to run git diff: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Git diff failed: %s", r.stderr)
	}
	files := ParseUnifiedDiff(r.stdout)
	rawPatch := r.stdout
	if diffType == "uncommitted" {
		untracked, patch := gsUntrackedFilesDiff(repoPath)
		files = append(files, untracked...)
		rawPatch += patch
	}
	return newGitDiff(diffType, baseRef, targetRef, files, rawPatch), nil
}

// =============================================================================
// Branch status
// =============================================================================

// gsPushTarget resolves where unpushed commits are counted against. It prefers
// the remembered PR push target (fork PRs), then the configured upstream,
// then origin/<branch>. Exactly one of the results is set.
func gsPushTarget(info ActiveWorktreeInfo, symbolicBranch string) (remote, branch string, upstream *gsUpstream) {
	if info.PRPushRemote != nil && info.PRPushBranch != nil {
		return *info.PRPushRemote, *info.PRPushBranch, nil
	}
	if up := gsGetUpstream(info.WorktreePath, symbolicBranch); up != nil {
		return "", "", up
	}
	return "origin", symbolicBranch, nil
}

// FetchBranchRemotes fetches the remote branches GetBranchStatus compares
// against: the base branch and the push target. Network work, so callers
// that only need local state must not wait for it. True when a fetch ran.
func FetchBranchRemotes(info ActiveWorktreeInfo) bool {
	remote := "origin"
	if info.BaseRemote != nil {
		remote = *info.BaseRemote
	}
	fetched := gsFetchRemoteBranch(info.WorktreePath, remote, info.BaseBranch)
	symbolic, err := currentBranch(info.WorktreePath)
	if err != nil || symbolic == info.BaseBranch {
		return fetched
	}
	pushRemote, pushBranch, upstream := gsPushTarget(info, symbolic)
	switch {
	case upstream == nil:
		fetched = gsFetchRemoteBranch(info.WorktreePath, pushRemote, pushBranch) || fetched
	case upstream.remote != ".":
		fetched = gsFetchRemoteBranch(info.WorktreePath, upstream.remote, upstream.branch) || fetched
	}
	return fetched
}

// GetBranchStatus computes a worktree's status from local git state only (the
// remote-tracking refs as they are). Call FetchBranchRemotes first to refresh them.
func GetBranchStatus(info ActiveWorktreeInfo) (*GitBranchStatus, error) {
	repo := info.WorktreePath
	base := info.BaseBranch

	// The symbolic name is "HEAD" when detached; the displayed branch is the
	// short commit id then, while unpushed lookups keep the symbolic name.
	symbolic, err := currentBranch(repo)
	if err != nil {
		return nil, err
	}
	current := symbolic
	if symbolic == "HEAD" {
		if label, err := gsCheckoutBranchLabel(repo); err == nil {
			current = label
		}
	}

	originRef := gsBaseRef(info.BaseRemote, base)
	behind, ahead := gsBehindAhead(repo, originRef, "HEAD")
	uncommittedAdded, uncommittedRemoved := gsUncommittedDiffStats(repo)
	var branchAdded, branchRemoved uint32
	if r, err := runGit(repo, "diff", "--numstat", originRef+"...HEAD"); err == nil && r.ok {
		branchAdded, branchRemoved = gsSumNumstat(r.stdout)
	}
	baseBehind, baseAhead := gsBehindAhead(repo, originRef, base)

	// An explicit remote base uses its qualified ref so the remote's own
	// commits do not count as worktree work.
	worktreeBase := base
	if info.BaseRemote != nil {
		worktreeBase = originRef
	}
	worktreeAhead := gsCountCommitsBetween(repo, worktreeBase, "HEAD")

	unpushed := baseAhead // on the base branch itself
	if symbolic != base {
		remote, branch, upstream := gsPushTarget(info, symbolic)
		switch {
		case upstream != nil:
			unpushed = gsCountCommitsBetween(repo, upstream.trackingRef, "HEAD")
		case gsRefExists(repo, remote+"/"+branch):
			unpushed = gsCountCommitsBetween(repo, remote+"/"+branch, "HEAD")
		default:
			unpushed = worktreeAhead // never pushed
		}
	}

	return &GitBranchStatus{
		WorktreeID:            info.WorktreeID,
		CurrentBranch:         current,
		BaseBranch:            base,
		BaseRemote:            info.BaseRemote,
		BehindCount:           behind,
		AheadCount:            ahead,
		HasUpdates:            behind > 0,
		CheckedAt:             core.NowSecs(),
		UncommittedAdded:      uncommittedAdded,
		UncommittedRemoved:    uncommittedRemoved,
		BranchDiffAdded:       branchAdded,
		BranchDiffRemoved:     branchRemoved,
		BaseBranchAheadCount:  baseAhead,
		BaseBranchBehindCount: baseBehind,
		WorktreeAheadCount:    worktreeAhead,
		UnpushedCount:         unpushed,
	}, nil
}

// TryGetBranchStatus is GetBranchStatus unless another path is already
// computing this worktree's status; then it returns (nil, nil) and the caller
// skips, because the in-flight calculation publishes the next status itself.
func TryGetBranchStatus(info ActiveWorktreeInfo) (*GitBranchStatus, error) {
	release := gsAcquireStatusSlot(info.WorktreeID)
	if release == nil {
		return nil, nil
	}
	defer release()
	return GetBranchStatus(info)
}

// =============================================================================
// Commands
// =============================================================================

type gsWorktreeChangesArgs struct {
	WorktreeID string `json:"worktreeId"`
	MaxFiles   *uint  `json:"maxFiles"`
}

func getWorktreeChanges(_ context.Context, rt *core.Runtime, a gsWorktreeChangesArgs) (map[string]any, error) {
	maxFiles := uint(100)
	if a.MaxFiles != nil {
		maxFiles = min(max(*a.MaxFiles, 1), 500)
	}
	worktree, projectDefault, err := resolveWorktreeAndProjectDefault(rt, a.WorktreeID)
	if err != nil {
		return nil, err
	}
	baseBranch := projectDefault
	if worktree.BaseBranch != nil {
		baseBranch = *worktree.BaseBranch
	}
	status, _ := TryGetBranchStatus(infoForWorktree(&worktree, baseBranch))
	porcelain, err := gitOutput(worktree.Path, "status", "--porcelain=v1")
	if err != nil {
		return nil, err
	}
	all := gsParsePorcelainFiles(porcelain)
	truncated := uint(len(all)) > maxFiles
	if truncated {
		all = all[:maxFiles]
	}
	files := make([]map[string]string, len(all))
	for i, f := range all {
		files[i] = map[string]string{"status": f[0], "path": f[1]}
	}
	return map[string]any{
		"worktreeId":     worktree.ID,
		"worktreePath":   worktree.Path,
		"branch":         worktree.Branch,
		"baseBranch":     baseBranch,
		"status":         status,
		"files":          files,
		"filesTruncated": truncated,
		"porcelain":      porcelain,
	}, nil
}

// gsParsePorcelainFiles turns `git status --porcelain=v1` into (status, path)
// pairs; a rename keeps its new path.
func gsParsePorcelainFiles(porcelain string) [][2]string {
	var out [][2]string
	for _, line := range gsLines(porcelain) {
		if len(line) < 4 {
			continue
		}
		path := line[3:]
		if i := strings.LastIndex(path, " -> "); i >= 0 {
			path = path[i+4:]
		}
		out = append(out, [2]string{strings.TrimSpace(line[:2]), strings.Trim(path, `"`)})
	}
	return out
}

type gsGitDiffArgs struct {
	WorktreePath string  `json:"worktreePath"`
	DiffType     string  `json:"diffType"`
	BaseBranch   *string `json:"baseBranch"`
	BaseRemote   *string `json:"baseRemote"`
}

func getGitDiffCmd(_ context.Context, _ *core.Runtime, a gsGitDiffArgs) (*GitDiff, error) {
	return GetGitDiff(a.WorktreePath, a.DiffType, a.BaseBranch, a.BaseRemote)
}

// gsStatusBase is the branch status compares a worktree against: its stored
// base (e.g. v4.x) over the project default (resolve_worktree_status_base).
func gsStatusBase(w *Worktree, projectDefault string) string {
	if w.BaseBranch != nil {
		if b := strings.TrimSpace(*w.BaseBranch); b != "" {
			return b
		}
	}
	return projectDefault
}

// gsStatusUpdateEvent is the git:status-update payload.
type gsStatusUpdateEvent struct {
	*GitBranchStatus
	CachePersisted bool `json:"cache_persisted"`
}

// gsStatusWorkers bounds concurrent status calculations: each runs about ten
// git processes, and one per worktree would exhaust file descriptors.
const gsStatusWorkers = 8

// fetchWorktreesStatus starts a status pass over the project's worktrees and
// returns at once. Each status is emitted as git:status-update when ready.
func fetchWorktreesStatus(_ context.Context, rt *core.Runtime, a projectIDArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	var worktrees []Worktree
	for _, w := range data.WorktreesForProject(a.ProjectID) {
		if w.ArchivedAt == nil {
			worktrees = append(worktrees, *w)
		}
	}
	if len(worktrees) > 0 {
		go gsRefreshStatuses(rt, worktrees, project.DefaultBranch)
	}
	return nil, nil
}

// gsRefreshStatuses computes every worktree's status with a bounded pool,
// emits each as it completes, then persists the changed cached values in one
// projects.json write.
func gsRefreshStatuses(rt *core.Runtime, worktrees []Worktree, projectDefault string) {
	jobs := make(chan *Worktree)
	results := make(chan *GitBranchStatus)
	var wg sync.WaitGroup
	for range min(gsStatusWorkers, len(worktrees)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for w := range jobs {
				status, err := TryGetBranchStatus(infoForWorktree(w, gsStatusBase(w, projectDefault)))
				if err != nil {
					log.Printf("Failed to get git status for worktree %s: %v", w.ID, err)
					continue
				}
				if status == nil {
					continue // overlapping calculation
				}
				if err := rt.Emit("git:status-update", gsStatusUpdateEvent{status, true}); err != nil {
					log.Printf("Failed to emit git status for worktree %s: %v", w.ID, err)
				}
				results <- status
			}
		}()
	}
	go func() {
		for i := range worktrees {
			jobs <- &worktrees[i]
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	var statuses []*GitBranchStatus
	for s := range results {
		statuses = append(statuses, s)
	}
	if len(statuses) == 0 {
		return
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		log.Printf("Failed to load projects while batching git status cache updates")
		return
	}
	changed := false
	for _, s := range statuses {
		if w := data.FindWorktree(s.WorktreeID); w != nil && gsApplyCachedStatus(w, s) {
			changed = true
		}
	}
	if changed {
		if err := SaveProjectsData(rt, data); err != nil {
			log.Printf("Failed to save batched git status cache updates: %v", err)
		}
	}
}

// gsApplyCachedStatus stores s on w and reports whether anything changed.
func gsApplyCachedStatus(w *Worktree, s *GitBranchStatus) bool {
	fields := []struct {
		stored **uint32
		value  uint32
	}{
		{&w.CachedBehindCount, s.BehindCount},
		{&w.CachedAheadCount, s.AheadCount},
		{&w.CachedUncommittedAdded, s.UncommittedAdded},
		{&w.CachedUncommittedRemoved, s.UncommittedRemoved},
		{&w.CachedBranchDiffAdded, s.BranchDiffAdded},
		{&w.CachedBranchDiffRemoved, s.BranchDiffRemoved},
		{&w.CachedBaseBranchAheadCount, s.BaseBranchAheadCount},
		{&w.CachedBaseBranchBehindCount, s.BaseBranchBehindCount},
		{&w.CachedWorktreeAheadCount, s.WorktreeAheadCount},
		{&w.CachedUnpushedCount, s.UnpushedCount},
	}
	changed := s.CurrentBranch != w.Branch
	for _, f := range fields {
		changed = changed || providedValueChanged(&f.value, *f.stored)
	}
	if !changed {
		return false
	}
	if s.CurrentBranch != w.Branch {
		w.Branch = s.CurrentBranch
		if w.SessionType == SessionBase {
			w.Name = s.CurrentBranch
		}
	}
	for _, f := range fields {
		v := f.value
		*f.stored = &v
	}
	checkedAt := s.CheckedAt
	w.CachedStatusAt = &checkedAt
	return true
}
