package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
)

const prListJSON = "number,title,body,state,headRefName,baseRefName,isDraft,createdAt,author,labels"

const prDetailJSON = "number,title,body,state,headRefName,baseRefName,isDraft,createdAt,author,url,labels,comments,reviews,additions,deletions,reviewDecision,reviewRequests,statusCheckRollup"

func stampPR(pr PullRequest, source *LinkedRepo) PullRequest {
	pr.Labels = nonNil(pr.Labels)
	if source != nil {
		pr.Repo, pr.Remote = source.Repo, source.Remote
	}
	return pr
}

func parsePRList(stdout string, source *LinkedRepo) ([]PullRequest, error) {
	var prs []PullRequest
	if err := json.Unmarshal([]byte(stdout), &prs); err != nil {
		return nil, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	prs = nonNil(prs)
	for i := range prs {
		prs[i] = stampPR(prs[i], source)
	}
	return prs, nil
}

func listPRsOnce(rt *core.Runtime, projectPath, state string, source *LinkedRepo) ([]PullRequest, error) {
	args := withRepo([]string{"pr", "list", "--json", prListJSON, "-L", "1000", "--state", state}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh pr list", args...)
	if err != nil {
		return nil, err
	}
	if !out.ok {
		return nil, listError(out.stderr, "gh pr list")
	}
	return parsePRList(out.stdout, source)
}

// ListPRs mirrors list_github_prs. state is "open" (default), "closed",
// "merged", or "all".
func ListPRs(rt *core.Runtime, projectPath string, state *string) ([]PullRequest, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.ListPRs(context.Background(), rt, projectPath, state)
	}
	stateArg := "open"
	if state != nil {
		stateArg = *state
	}
	batches, err := collectLinked(projectPath, func(source *LinkedRepo) ([]PullRequest, error) {
		return listPRsOnce(rt, projectPath, stateArg, source)
	})
	if err != nil {
		return nil, err
	}
	return flatten(batches), nil
}

func flatten[T any](batches [][]T) []T {
	out := []T{}
	for _, b := range batches {
		out = append(out, b...)
	}
	return out
}

func searchPRsOnce(rt *core.Runtime, projectPath, query string, source *LinkedRepo) ([]PullRequest, error) {
	args := withRepo([]string{"pr", "list", "--search", query, "--json", prListJSON, "-L", "100", "--state", "all"}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh pr list --search", args...)
	if err != nil {
		return nil, err
	}
	if !out.ok {
		return nil, listError(out.stderr, "gh pr list --search")
	}
	return parsePRList(out.stdout, source)
}

// SearchPRs mirrors search_github_prs.
func SearchPRs(rt *core.Runtime, projectPath, query string) ([]PullRequest, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.SearchPRs(context.Background(), rt, projectPath, query)
	}
	batches, err := collectLinked(projectPath, func(source *LinkedRepo) ([]PullRequest, error) {
		return searchPRsOnce(rt, projectPath, query, source)
	})
	if err != nil {
		return nil, err
	}
	return flatten(batches), nil
}

func viewPROnce(rt *core.Runtime, projectPath string, number uint32, source *LinkedRepo) (PullRequest, error) {
	args := withRepo([]string{"pr", "view", strconv.FormatUint(uint64(number), 10), "--json", prListJSON}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh pr view", args...)
	if err != nil {
		return PullRequest{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return PullRequest{}, errors.New(errGhNotAuthenticated)
		case isMissingGitHubItem(out.stderr):
			return PullRequest{}, fmt.Errorf("PR #%d not found", number)
		}
		return PullRequest{}, fmt.Errorf("gh pr view failed: %s", out.stderr)
	}
	var pr PullRequest
	if err := json.Unmarshal([]byte(out.stdout), &pr); err != nil {
		return PullRequest{}, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	return stampPR(pr, source), nil
}

// GetPRByNumber mirrors get_github_pr_by_number.
func GetPRByNumber(rt *core.Runtime, projectPath string, number uint32) (PullRequest, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.GetPR(context.Background(), rt, projectPath, number)
	}
	prs, err := ListPRsByNumber(rt, projectPath, number)
	if err != nil {
		return PullRequest{}, err
	}
	if len(prs) == 0 {
		return PullRequest{}, fmt.Errorf("PR #%d not found", number)
	}
	return prs[0], nil
}

// ListPRsByNumber mirrors list_github_prs_by_number across linked remotes.
func ListPRsByNumber(rt *core.Runtime, projectPath string, number uint32) ([]PullRequest, error) {
	if f := ForgeFor(projectPath); f != nil {
		pr, err := f.GetPR(context.Background(), rt, projectPath, number)
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				return []PullRequest{}, nil
			}
			return nil, err
		}
		return []PullRequest{pr}, nil
	}
	return byNumber(projectPath, func(source *LinkedRepo) (PullRequest, error) {
		return viewPROnce(rt, projectPath, number, source)
	})
}

// ParsePRDetail decodes `gh pr view --json` output. Null lists decode as empty.
func ParsePRDetail(stdout string) (PullRequestDetail, error) {
	var pr PullRequestDetail
	if err := json.Unmarshal([]byte(stdout), &pr); err != nil {
		return PullRequestDetail{}, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	pr.normalize()
	return pr, nil
}

// GetPR mirrors get_github_pr: the PR with comments, reviews and checks.
func GetPR(rt *core.Runtime, projectPath string, number uint32, repo string) (PullRequestDetail, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.GetPRDetail(context.Background(), rt, projectPath, number)
	}
	args := withRepo([]string{"pr", "view", strconv.FormatUint(uint64(number), 10), "--json", prDetailJSON}, repo)
	out, err := runGh(rt, projectPath, "gh pr view", args...)
	if err != nil {
		return PullRequestDetail{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return PullRequestDetail{}, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "Could not resolve") || strings.Contains(out.stderr, "not found"):
			return PullRequestDetail{}, fmt.Errorf("PR #%d not found", number)
		}
		return PullRequestDetail{}, fmt.Errorf("gh pr view failed: %s", out.stderr)
	}
	return ParsePRDetail(out.stdout)
}

const reviewThreadsQuery = `
query($owner: String!, $repo: String!, $prNumber: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $prNumber) {
      reviewThreads(first: 100) {
        nodes {
          isOutdated
          isResolved
          comments(first: 100) {
            nodes {
              author {
                login
              }
              body
              createdAt
              diffHunk
              path
              startLine
              line
            }
          }
        }
      }
    }
  }
}
`

type reviewThread struct {
	IsOutdated bool `json:"isOutdated"`
	IsResolved bool `json:"isResolved"`
	Comments   struct {
		Nodes []rawReviewComment `json:"nodes"`
	} `json:"comments"`
}

type rawReviewComment struct {
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	Body      string  `json:"body"`
	CreatedAt string  `json:"createdAt"`
	DiffHunk  string  `json:"diffHunk"`
	Path      string  `json:"path"`
	StartLine *uint32 `json:"startLine"`
	Line      *uint32 `json:"line"`
}

// reviewCommentsFromThreads flattens threads, keeping each thread's
// outdated/resolved flags on its comments. The UI filters open threads.
func reviewCommentsFromThreads(threads []reviewThread) []ReviewComment {
	comments := []ReviewComment{}
	for _, t := range threads {
		for _, c := range t.Comments.Nodes {
			login := "unknown"
			if c.Author != nil {
				login = c.Author.Login
			}
			comments = append(comments, ReviewComment{
				Author: Author{Login: login}, Body: c.Body, CreatedAt: c.CreatedAt, DiffHunk: c.DiffHunk,
				Path: c.Path, StartLine: c.StartLine, Line: c.Line, IsOutdated: t.IsOutdated, IsResolved: t.IsResolved,
			})
		}
	}
	return comments
}

func parseReviewThreads(stdout string) ([]reviewThread, error) {
	var resp struct {
		Data *struct {
			Repository *struct {
				PullRequest *struct {
					ReviewThreads *struct {
						Nodes []reviewThread `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		return nil, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	if resp.Data == nil || resp.Data.Repository == nil || resp.Data.Repository.PullRequest == nil || resp.Data.Repository.PullRequest.ReviewThreads == nil {
		return nil, errors.New("Failed to parse gh response: missing review threads")
	}
	return resp.Data.Repository.PullRequest.ReviewThreads.Nodes, nil
}

// GetPRReviewComments mirrors get_pr_review_comments. It reads GraphQL review
// threads, so GitHub computes isOutdated and isResolved.
func GetPRReviewComments(rt *core.Runtime, projectPath string, number uint32) ([]ReviewComment, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.GetPRReviewComments(context.Background(), rt, projectPath, number)
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return nil, err
	}
	out, err := runGh(rt, projectPath, "gh api graphql", "api", "graphql",
		"-f", "owner="+id.Owner, "-f", "repo="+id.Repo, "-F", fmt.Sprintf("prNumber=%d", number), "-f", "query="+reviewThreadsQuery)
	if err != nil {
		return nil, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return nil, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "404") || strings.Contains(out.stderr, "Not Found"):
			return nil, fmt.Errorf("PR #%d not found", number)
		}
		return nil, fmt.Errorf("gh api graphql failed: %s", out.stderr)
	}
	threads, err := parseReviewThreads(out.stdout)
	if err != nil {
		return nil, err
	}
	return reviewCommentsFromThreads(threads), nil
}

// BranchNameFromPR: PR #123 "Fix the login bug" -> "pr-123-fix-the-login-bug".
func BranchNameFromPR(number uint32, title string) string {
	return fmt.Sprintf("pr-%d-%s", number, SlugifyIssueTitle(title))
}

// FormatPRContextMarkdown renders a PR context file.
func FormatPRContextMarkdown(ctx PullRequestContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# GitHub Pull Request #%d: %s\n\n", ctx.Number, ctx.Title)
	fmt.Fprintf(&b, "**Branch:** `%s` → `%s`\n\n", ctx.HeadRefName, ctx.BaseRefName)
	b.WriteString("---\n\n## Description\n\n")
	b.WriteString(descriptionOrPlaceholder(ctx.Body))
	b.WriteString("\n\n")
	if len(ctx.Reviews) > 0 {
		b.WriteString("## Reviews\n\n")
		for _, r := range ctx.Reviews {
			submitted := "Unknown date"
			if r.SubmittedAt != nil {
				submitted = *r.SubmittedAt
			}
			fmt.Fprintf(&b, "### @%s - %s (%s)\n\n", r.Author.Login, r.State, submitted)
			if r.Body != "" {
				b.WriteString(r.Body)
				b.WriteString("\n\n")
			}
			b.WriteString("---\n\n")
		}
	}
	if len(ctx.Comments) > 0 {
		b.WriteString("## Comments\n\n")
		writeComments(&b, ctx.Comments)
	}
	if ctx.Diff != nil && *ctx.Diff != "" {
		b.WriteString("## Changes (Diff)\n\n```diff\n")
		b.WriteString(*ctx.Diff)
		if !strings.HasSuffix(*ctx.Diff, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("```\n\n")
	}
	b.WriteString("---\n\n*Review this pull request and provide feedback or make changes.*\n")
	return b.String()
}

const maxDiffSize = 100_000

// truncateDiff cuts a diff over 100KB after the character that starts
// before the limit, and says how large it was.
func truncateDiff(diff string) string {
	if len(diff) <= maxDiffSize {
		return diff
	}
	end := 0
	for i, r := range diff {
		if i >= maxDiffSize {
			break
		}
		end = i + utf8.RuneLen(r)
	}
	return fmt.Sprintf("%s...\n\n[Diff truncated at 100KB - %d bytes total.]", diff[:end], len(diff))
}

// GetPRDiff mirrors get_pr_diff: `gh pr diff`, truncated to 100KB. A failed
// gh run returns "" (the diff may not be available).
func GetPRDiff(rt *core.Runtime, projectPath string, number uint32, repo string) (string, error) {
	var diff string
	if f := ForgeFor(projectPath); f != nil {
		d, err := f.GetPRDiff(context.Background(), rt, projectPath, number)
		if err != nil {
			return "", err
		}
		diff = d
	} else {
		args := withRepo([]string{"pr", "diff", strconv.FormatUint(uint64(number), 10), "--color", "never"}, repo)
		out, err := runGh(rt, projectPath, "gh pr diff", args...)
		if err != nil {
			return "", err
		}
		if !out.ok {
			return "", nil
		}
		diff = out.stdout
	}
	return truncateDiff(diff), nil
}
