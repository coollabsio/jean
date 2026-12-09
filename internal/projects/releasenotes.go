package projects

import (
	"fmt"
	"log"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Release notes data without gh or AI: git commit loading, PR/commit
// matching, issue-reference parsing and prompt formatting. The GitHub calls
// sit behind PullRequestSource, which internal/projects/aiops implements with
// gh; list_github_releases and generate_release_notes live there too.

var (
	rnPRNumberInSubject = regexp.MustCompile(`\(#(\d+)\)`)
	rnIssueKeyword      = regexp.MustCompile(`(?i)\b(close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved)\s+((?:(?:#\d+|https?://github\.com/[^\s/]+/[^\s/]+/issues/\d+))(?:[\s,]*(?:and\s+)?(?:(?:#\d+|https?://github\.com/[^\s/]+/[^\s/]+/issues/\d+)))*)`)
	rnIssueNumber       = regexp.MustCompile(`(?:#|/issues/)(\d+)`)
)

// IssueGroups maps a closing keyword ("closes", "fixes", "resolves") to its
// issue numbers, ascending and unique.
type IssueGroups map[string][]uint32

// PRIssueRefsMap maps a PR number to its grouped issue references.
type PRIssueRefsMap map[uint32]IssueGroups

// ReleaseNotesPromptContext is the PR section of a release-notes or PR prompt.
type ReleaseNotesPromptContext struct {
	PullRequests string
	PRIssueRefs  PRIssueRefsMap
}

// GitCommitRecord is one commit from `git log`.
type GitCommitRecord struct {
	OID     string
	Subject string
	Body    string
}

// GitHubIssueRef, GitHubCommitRef, GitHubPullRequestCommit and
// GitHubPullRequestCandidate decode `gh pr list/view --json` output.
type GitHubIssueRef struct {
	Number uint32 `json:"number"`
}

type GitHubCommitRef struct {
	OID string `json:"oid"`
}

type GitHubPullRequestCommit struct {
	OID             string `json:"oid"`
	MessageHeadline string `json:"messageHeadline"`
	MessageBody     string `json:"messageBody"`
}

type GitHubPullRequestCandidate struct {
	Number                  uint32           `json:"number"`
	Title                   string           `json:"title"`
	Body                    string           `json:"body"`
	ClosingIssuesReferences []GitHubIssueRef `json:"closingIssuesReferences"`
	MergeCommit             *GitHubCommitRef `json:"mergeCommit"`
}

// PullRequestSource is the GitHub side (gh CLI) of release-notes context.
type PullRequestSource interface {
	// MergedPullRequests lists PRs merged at or after tagDate (gh pr list).
	MergedPullRequests(tagDate string) ([]GitHubPullRequestCandidate, error)
	// PullRequestCommits lists a PR's commits (gh pr view --json commits).
	PullRequestCommits(number uint32) ([]GitHubPullRequestCommit, error)
	// PullRequestDetail loads a PR and its commits; MergeCommit stays nil.
	PullRequestDetail(number uint32) (GitHubPullRequestCandidate, []GitHubPullRequestCommit, error)
}

type rnIssueRef struct {
	number  uint32
	keyword string
}

type rnMatchedPR struct {
	number         uint32
	title          string
	matchedCommits []GitCommitRecord
	issueRefs      []rnIssueRef
}

// BuildReleaseNotesPromptContext matches the commits since tag to merged PRs
// and their linked issues.
func BuildReleaseNotesPromptContext(projectPath, tag string, src PullRequestSource) (*ReleaseNotesPromptContext, error) {
	commits, err := rnGitLog(projectPath, tag+"..HEAD", "Failed to get commits since "+tag)
	if err != nil {
		return nil, err
	}
	if len(commits) == 0 {
		return nil, fmt.Errorf("No changes found since %s", tag)
	}
	tagDate, err := rnTagDate(projectPath, tag)
	if err != nil {
		return nil, err
	}
	shas := rnShaSet(commits)
	subjectPRs := rnPRNumbersFromSubjects(commits)
	candidates, err := src.MergedPullRequests(tagDate)
	if err != nil {
		return nil, err
	}

	var matched []rnMatchedPR
	var unresolved []GitHubPullRequestCandidate
	for _, pr := range candidates {
		if !rnMergeCommitMatches(pr, shas) && !subjectPRs[pr.Number] {
			unresolved = append(unresolved, pr)
			continue
		}
		prCommits, _ := src.PullRequestCommits(pr.Number)
		mc := rnMatchedCommits(prCommits, commits, shas)
		matched = append(matched, rnMatchedPR{pr.Number, pr.Title, mc, rnCollectIssueRefs(pr, prCommits, mc)})
	}
	for _, pr := range unresolved {
		prCommits, err := src.PullRequestCommits(pr.Number)
		if err != nil {
			return nil, err
		}
		mc := rnMatchedCommits(prCommits, commits, shas)
		if len(mc) == 0 {
			continue
		}
		matched = append(matched, rnMatchedPR{pr.Number, pr.Title, mc, rnCollectIssueRefs(pr, prCommits, mc)})
	}
	return &ReleaseNotesPromptContext{PullRequests: rnFormatPullRequests(matched), PRIssueRefs: rnIssueRefsMap(matched)}, nil
}

// BuildPRPromptContextFromRevisionRange is the PR section for the commits in
// revisionRange, from the PRs their subjects reference ("(#42)").
func BuildPRPromptContextFromRevisionRange(projectPath, revisionRange string, src PullRequestSource) (*ReleaseNotesPromptContext, error) {
	commits, err := rnGitLog(projectPath, revisionRange, "Failed to get commits for range "+revisionRange)
	if err != nil {
		return nil, err
	}
	var prs []GitHubPullRequestCandidate
	prCommits := map[uint32][]GitHubPullRequestCommit{}
	for _, n := range rnSortedKeys(rnPRNumbersFromSubjects(commits)) {
		pr, c, err := src.PullRequestDetail(n)
		if err != nil {
			return nil, err
		}
		prs = append(prs, pr)
		prCommits[n] = c
	}
	ctx := BuildPRPromptContextFromCommitRecords(commits, prs, prCommits)
	return &ctx, nil
}

// BuildPRPromptContextFromCommitRecords keeps the PRs that match the commits
// by subject, merge commit or PR commit, and formats them.
func BuildPRPromptContextFromCommitRecords(commits []GitCommitRecord, prs []GitHubPullRequestCandidate, prCommitsByNumber map[uint32][]GitHubPullRequestCommit) ReleaseNotesPromptContext {
	shas := map[string]bool{}
	for _, c := range commits {
		if c.OID != "" {
			shas[c.OID] = true
		}
	}
	subjectPRs := rnPRNumbersFromSubjects(commits)
	var matched []rnMatchedPR
	for _, pr := range prs {
		prCommits := prCommitsByNumber[pr.Number]
		mc := rnMatchedCommits(prCommits, commits, shas)
		if !subjectPRs[pr.Number] && !rnMergeCommitMatches(pr, shas) && len(mc) == 0 {
			continue
		}
		matched = append(matched, rnMatchedPR{pr.Number, pr.Title, mc, rnCollectIssueRefs(pr, prCommits, mc)})
	}
	return ReleaseNotesPromptContext{PullRequests: rnFormatPullRequests(matched), PRIssueRefs: rnIssueRefsMap(matched)}
}

// BuildPRIssueRefsFromCommitRange is the issue references of the PRs the
// subjects in revisionRange name.
func BuildPRIssueRefsFromCommitRange(projectPath, revisionRange string, src PullRequestSource) (PRIssueRefsMap, error) {
	commits, err := rnGitLog(projectPath, revisionRange, "Failed to get commits for range "+revisionRange)
	if err != nil {
		return nil, err
	}
	return rnIssueRefsForPRs(rnPRNumbersFromSubjects(commits), src)
}

// BuildPRIssueRefsFromCommitSubjects is the issue references of the PRs the
// commit subjects name.
func BuildPRIssueRefsFromCommitSubjects(subjects []string, src PullRequestSource) (PRIssueRefsMap, error) {
	commits := make([]GitCommitRecord, len(subjects))
	for i, s := range subjects {
		commits[i] = GitCommitRecord{Subject: s}
	}
	return rnIssueRefsForPRs(rnPRNumbersFromSubjects(commits), src)
}

func rnIssueRefsForPRs(numbers map[uint32]bool, src PullRequestSource) (PRIssueRefsMap, error) {
	result := PRIssueRefsMap{}
	for _, n := range rnSortedKeys(numbers) {
		pr, prCommits, err := src.PullRequestDetail(n)
		if err != nil {
			return nil, err
		}
		if refs := rnCollectIssueRefs(pr, prCommits, nil); len(refs) > 0 {
			result[n] = rnGroupIssueRefs(refs)
		}
	}
	return result, nil
}

// FormatIssueGroups renders groups as "closes #12, fixes #99, resolves #13".
func FormatIssueGroups(groups IssueGroups) string {
	keywords := make([]string, 0, len(groups))
	for k := range groups {
		keywords = append(keywords, k)
	}
	sort.Strings(keywords)
	parts := make([]string, 0, len(keywords))
	for _, k := range keywords {
		numbers := make([]string, len(groups[k]))
		for i, n := range groups[k] {
			numbers[i] = fmt.Sprintf("#%d", n)
		}
		parts = append(parts, k+" "+strings.Join(numbers, ", "))
	}
	return strings.Join(parts, ", ")
}

// =============================================================================
// git
// =============================================================================

// ReleaseNotesMaxCommits caps the commits one release-notes or PR-context
// `git log` reads. Commit bodies have no size limit.
const ReleaseNotesMaxCommits = 2000

func rnGitLog(projectPath, revisionRange, failure string) ([]GitCommitRecord, error) {
	r, err := runGit(projectPath, "log", fmt.Sprintf("--max-count=%d", ReleaseNotesMaxCommits), revisionRange, "--format=%H%x1f%s%x1f%b%x1e")
	if err != nil {
		return nil, fmt.Errorf("Failed to get commit metadata: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("%s: %s", failure, r.stderr)
	}
	commits := rnParseGitLog(r.stdout)
	if len(commits) == ReleaseNotesMaxCommits {
		log.Printf("git log %s: stopped at %d commits", revisionRange, ReleaseNotesMaxCommits)
	}
	return commits, nil
}

func rnTagDate(projectPath, tag string) (string, error) {
	r, err := runGit(projectPath, "show", "-s", "--format=%cI", tag)
	if err != nil {
		return "", fmt.Errorf("Failed to get tag date: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get tag date for %s: %s", tag, r.stderr)
	}
	date := strings.TrimSpace(r.stdout)
	if date == "" {
		return "", fmt.Errorf("Tag %s has no commit date", tag)
	}
	return date, nil
}

// rnParseGitLog parses records of "%H\x1f%s\x1f%b\x1e".
func rnParseGitLog(raw string) []GitCommitRecord {
	var out []GitCommitRecord
	for _, entry := range strings.Split(raw, "\x1e") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "\x1f", 3)
		if len(parts) < 2 {
			continue
		}
		record := GitCommitRecord{OID: strings.TrimSpace(parts[0]), Subject: strings.TrimSpace(parts[1])}
		if len(parts) == 3 {
			record.Body = strings.TrimSpace(parts[2])
		}
		out = append(out, record)
	}
	return out
}

// =============================================================================
// Matching and issue references
// =============================================================================

func rnShaSet(commits []GitCommitRecord) map[string]bool {
	shas := make(map[string]bool, len(commits))
	for _, c := range commits {
		shas[c.OID] = true
	}
	return shas
}

func rnMergeCommitMatches(pr GitHubPullRequestCandidate, shas map[string]bool) bool {
	return pr.MergeCommit != nil && shas[pr.MergeCommit.OID]
}

// rnPRNumbersFromSubjects collects "(#N)" from squash-merge subjects.
func rnPRNumbersFromSubjects(commits []GitCommitRecord) map[uint32]bool {
	numbers := map[uint32]bool{}
	for _, c := range commits {
		for _, m := range rnPRNumberInSubject.FindAllStringSubmatch(c.Subject, -1) {
			if n, err := strconv.ParseUint(m[1], 10, 32); err == nil {
				numbers[uint32(n)] = true
			}
		}
	}
	return numbers
}

// rnMatchedCommits is the release commits that are also commits of the PR.
func rnMatchedCommits(prCommits []GitHubPullRequestCommit, all []GitCommitRecord, shas map[string]bool) []GitCommitRecord {
	prOIDs := map[string]bool{}
	for _, c := range prCommits {
		if shas[c.OID] {
			prOIDs[c.OID] = true
		}
	}
	var out []GitCommitRecord
	for _, c := range all {
		if prOIDs[c.OID] {
			out = append(out, c)
		}
	}
	return out
}

// rnCollectIssueRefs reads closing keywords from the PR title and body, its
// commits and the matched commits; the first keyword seen for an issue wins.
// GitHub's closing references fill in the rest as "fixes".
func rnCollectIssueRefs(pr GitHubPullRequestCandidate, prCommits []GitHubPullRequestCommit, matched []GitCommitRecord) []rnIssueRef {
	keywords := map[uint32]string{}
	merge := func(refs []rnIssueRef) {
		for _, r := range refs {
			if _, ok := keywords[r.number]; !ok {
				keywords[r.number] = r.keyword
			}
		}
	}
	merge(rnParseIssueKeywords(pr.Title))
	merge(rnParseIssueKeywords(pr.Body))
	for _, c := range prCommits {
		merge(rnParseIssueKeywords(rnJoinMessage(c.MessageHeadline, c.MessageBody)))
	}
	for _, c := range matched {
		merge(rnParseIssueKeywords(rnJoinMessage(c.Subject, c.Body)))
	}
	for _, issue := range pr.ClosingIssuesReferences {
		if _, ok := keywords[issue.Number]; !ok {
			keywords[issue.Number] = "fixes"
		}
	}
	return rnSortedRefs(keywords)
}

// rnParseIssueKeywords finds "fixes #1, #2", "Closes https://github.com/o/r/issues/3", ...
func rnParseIssueKeywords(text string) []rnIssueRef {
	found := map[uint32]string{}
	for _, m := range rnIssueKeyword.FindAllStringSubmatch(text, -1) {
		keyword := rnNormalizeKeyword(m[1])
		for _, im := range rnIssueNumber.FindAllStringSubmatch(m[2], -1) {
			if n, err := strconv.ParseUint(im[1], 10, 32); err == nil {
				if _, ok := found[uint32(n)]; !ok {
					found[uint32(n)] = keyword
				}
			}
		}
	}
	return rnSortedRefs(found)
}

func rnSortedRefs(keywords map[uint32]string) []rnIssueRef {
	refs := make([]rnIssueRef, 0, len(keywords))
	for n, k := range keywords {
		refs = append(refs, rnIssueRef{n, k})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].number < refs[j].number })
	return refs
}

func rnNormalizeKeyword(keyword string) string {
	switch asciiLower(keyword) {
	case "close", "closes", "closed":
		return "closes"
	case "fix", "fixes", "fixed":
		return "fixes"
	}
	return "resolves"
}

func rnJoinMessage(headline, body string) string {
	if strings.TrimSpace(body) == "" {
		return strings.TrimSpace(headline)
	}
	return strings.TrimSpace(headline) + "\n" + strings.TrimSpace(body)
}

// =============================================================================
// Formatting
// =============================================================================

func rnFormatPullRequests(prs []rnMatchedPR) string {
	if len(prs) == 0 {
		return "No merged pull request metadata matched the commits in this release window. Use commit history only."
	}
	sorted := slices.Clone(prs)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].number < sorted[j].number })
	var lines []string
	for _, pr := range sorted {
		lines = append(lines, fmt.Sprintf("- PR #%d: %s", pr.number, pr.title))
		if len(pr.issueRefs) == 0 {
			lines = append(lines, "  - Related issues: none detected")
		} else {
			lines = append(lines, "  - Related issues: "+FormatIssueGroups(rnGroupIssueRefs(pr.issueRefs)))
		}
		if len(pr.matchedCommits) == 0 {
			lines = append(lines, "  - Matched commits: none directly matched; PR number inferred from commit subjects")
			continue
		}
		lines = append(lines, "  - Matched commits:")
		for _, c := range pr.matchedCommits {
			lines = append(lines, fmt.Sprintf("    - %s %s", rnShortOID(c.OID), c.Subject))
		}
	}
	return strings.Join(lines, "\n")
}

func rnIssueRefsMap(prs []rnMatchedPR) PRIssueRefsMap {
	out := PRIssueRefsMap{}
	for _, pr := range prs {
		if len(pr.issueRefs) > 0 {
			out[pr.number] = rnGroupIssueRefs(pr.issueRefs)
		}
	}
	return out
}

func rnGroupIssueRefs(refs []rnIssueRef) IssueGroups {
	groups := IssueGroups{}
	for _, r := range refs {
		if !slices.Contains(groups[r.keyword], r.number) {
			groups[r.keyword] = append(groups[r.keyword], r.number)
		}
	}
	for _, numbers := range groups {
		slices.Sort(numbers)
	}
	return groups
}

func rnShortOID(oid string) string {
	if len(oid) < 7 {
		return oid
	}
	return oid[:7]
}

func rnSortedKeys(set map[uint32]bool) []uint32 {
	keys := make([]uint32, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
