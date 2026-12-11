package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	core.CommandRequired("list_github_releases", []string{"project_path"}, listGitHubReleases)
	core.CommandRequired("generate_release_notes", []string{"project_path", "tag", "release_name"}, generateReleaseNotes)
}

// GitHubRelease is one entry of `gh release list`.
type GitHubRelease struct {
	TagName      string `json:"tagName"`
	Name         string `json:"name"`
	PublishedAt  string `json:"publishedAt"`
	IsLatest     bool   `json:"isLatest"`
	IsDraft      bool   `json:"isDraft"`
	IsPrerelease bool   `json:"isPrerelease"`
}

type listReleasesArgs struct {
	ProjectPath string `json:"projectPath"`
}

func listGitHubReleases(_ context.Context, rt *core.Runtime, a listReleasesArgs) ([]GitHubRelease, error) {
	r, err := runGh(rt, a.ProjectPath, "release", "list", "--json", "tagName,name,publishedAt,isLatest,isDraft,isPrerelease", "--limit", "30")
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh CLI: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to list releases: %s", r.stderr)
	}
	var raw []struct {
		TagName      *string `json:"tagName"`
		Name         *string `json:"name"`
		PublishedAt  *string `json:"publishedAt"`
		IsLatest     *bool   `json:"isLatest"`
		IsDraft      *bool   `json:"isDraft"`
		IsPrerelease *bool   `json:"isPrerelease"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		return nil, fmt.Errorf("Failed to parse releases: %v", err)
	}
	releases := make([]GitHubRelease, len(raw))
	for i, x := range raw {
		// Every field is required (no defaults).
		if x.TagName == nil || x.Name == nil || x.PublishedAt == nil || x.IsLatest == nil || x.IsDraft == nil || x.IsPrerelease == nil {
			return nil, errors.New("Failed to parse releases: missing field")
		}
		releases[i] = GitHubRelease{*x.TagName, *x.Name, *x.PublishedAt, *x.IsLatest, *x.IsDraft, *x.IsPrerelease}
	}
	return releases, nil
}

// ReleaseNotesResponse is the result of generate_release_notes.
type ReleaseNotesResponse struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

const releaseNotesSchema = `{
    "type": "object",
    "properties": {
        "title": {
            "type": "string",
            "description": "A concise release title (e.g. 'v1.2.0 - Dark Mode & Performance')"
        },
        "body": {
            "type": "string",
            "description": "Release notes in markdown format, grouped by category"
        }
    },
    "required": ["title", "body"],
    "additionalProperties": false
}`

const releaseNotesPrompt = "Generate release notes for changes since the `{tag}` release ({previous_release_name}).\n" +
	"\n" +
	"## Merged pull requests and detected issue references\n" +
	"\n" +
	"{pull_requests}\n" +
	"\n" +
	"## Required PR/issue reference formats\n" +
	"\n" +
	"{related_pull_requests}\n" +
	"\n" +
	"## Commits since {tag}\n" +
	"\n" +
	"{commits}\n" +
	"\n" +
	"## Instructions\n" +
	"\n" +
	"- Use only the release version as the release title and prefix the release version with `v` (for example, `v0.1.74`); do not add the app name, other words, or a second `v` if the version already has one.\n" +
	"- Do not repeat the app name or release version at the top of the release notes body; start directly with the release content or first category heading.\n" +
	"- Group changes into categories: Features, Fixes, Improvements, Breaking Changes (only include categories that have entries).\n" +
	"- Explicitly use the merged pull request metadata above as the primary source, then use commits as fallback context.\n" +
	"- Inspect PR titles, PR bodies, and PR commit messages for GitHub closing keywords: close/closes/closed, fix/fixes/fixed, resolve/resolves/resolved.\n" +
	"- Always normalize closing keywords to lowercase final forms: closes, fixes, resolves.\n" +
	"- Reference the PR number for each bullet when known: `(#123)`.\n" +
	"- If a PR closes/fixes/resolves issues, include the issue refs after the PR using the detected keyword: `(#123, fixes #456, #789)`.\n" +
	"- Do not invent PR numbers or issue references; only use the detected metadata above.\n" +
	"- Skip merge commits and trivial changes (typos, formatting).\n" +
	"- Write in past tense (\"Added\", \"Fixed\", \"Improved\").\n" +
	"- Keep it concise and user-facing (skip internal implementation details)."

type releaseNotesArgs struct {
	ProjectPath       string  `json:"projectPath"`
	Tag               string  `json:"tag"`
	ReleaseName       string  `json:"releaseName"`
	CustomPrompt      *string `json:"customPrompt"`
	Model             *string `json:"model"`
	CustomProfileName *string `json:"customProfileName"`
	ReasoningEffort   *string `json:"reasoningEffort"`
}

const maxReleaseNotesCommitChars = 50_000

func generateReleaseNotes(ctx context.Context, rt *core.Runtime, a releaseNotesArgs) (*ReleaseNotesResponse, error) {
	ctx = context.WithoutCancel(ctx)
	// The tag becomes a `git log <tag>..HEAD` revision. Passed as is,
	// "--output=<path>" would make git write a file; refuse option-like tags.
	if strings.HasPrefix(a.Tag, "-") {
		return nil, fmt.Errorf("Invalid tag: %s", a.Tag)
	}
	path := a.ProjectPath
	if r, err := runGit(path, "fetch", "--tags", "--force"); err != nil {
		return nil, fmt.Errorf("Failed to fetch tags: %v", err)
	} else if !r.ok {
		log.Printf("git fetch --tags warning: %s", r.stderr)
	}

	r, err := runGit(path, "log", fmt.Sprintf("--max-count=%d", projects.ReleaseNotesMaxCommits), a.Tag+"..HEAD", "--format=%h %s%n%b---", "--no-merges")
	if err != nil {
		return nil, fmt.Errorf("Failed to get commits: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to get commits since %s: %s", a.Tag, r.stderr)
	}
	commits := r.stdout
	if strings.TrimSpace(commits) == "" {
		return nil, fmt.Errorf("No changes found since %s", a.Tag)
	}
	commits = truncateReleaseCommits(commits)
	if n, err := runGit(path, "rev-list", "--count", "--no-merges", a.Tag+"..HEAD"); err == nil && n.ok {
		if total, _ := strconv.Atoi(strings.TrimSpace(n.stdout)); total > projects.ReleaseNotesMaxCommits {
			commits += fmt.Sprintf("\n[... only the newest %d of %d commits are listed]", projects.ReleaseNotesMaxCommits, total)
		}
	}

	notesCtx, err := projects.BuildReleaseNotesPromptContext(path, a.Tag, ghPullRequestSource{rt, path})
	if err != nil {
		return nil, err
	}

	template := releaseNotesPrompt
	if a.CustomPrompt != nil && strings.TrimSpace(*a.CustomPrompt) != "" {
		template = *a.CustomPrompt
	}
	// Placeholders are replaced one after another, in this order.
	prompt := template
	for _, kv := range [][2]string{
		{"{tag}", a.Tag},
		{"{previous_release_name}", a.ReleaseName},
		{"{commits}", commits},
		{"{pull_requests}", notesCtx.PullRequests},
		{"{related_pull_requests}", formatRelatedPullRequests(notesCtx.PRIssueRefs)},
	} {
		prompt = strings.ReplaceAll(prompt, kv[0], kv[1])
	}

	modelName := "sonnet"
	if a.Model != nil {
		modelName = *a.Model
	}
	// Per-operation backend (project-aware), else the global default (no worktree here).
	releaseBackend := magicBackendPref(rt, "", projectIDForPath(rt, a.ProjectPath), func(m preferences.MagicPromptBackends) *string { return m.ReleaseNotesBackend })
	b := backend.ResolveMagicPromptBackend(rt, releaseBackend, nil)
	text, err := runMagicJSON(ctx, rt, magicRequest{
		backend:       b,
		prompt:        prompt,
		model:         modelName,
		schema:        releaseNotesSchema,
		dir:           path,
		effort:        deref(a.ReasoningEffort),
		customProfile: deref(a.CustomProfileName),
		claude:        backend.ClaudeOneShotOptions{Tools: noTools(), MaxTurns: 3},
	})
	if err != nil {
		return nil, err
	}
	var response *ReleaseNotesResponse
	if b == model.BackendGrok {
		response, err = parseGrokReleaseNotesResponse(text)
	} else {
		response, err = parseReleaseNotesResponse(text)
	}
	if err != nil {
		log.Printf("Failed to parse release notes JSON: %v, content: %s", err, text)
		return nil, fmt.Errorf("Failed to parse release notes: %v", err)
	}
	response.Body = augmentPRReferencesInBody(response.Body, notesCtx.PRIssueRefs)
	return response, nil
}

// truncateReleaseCommits keeps the first 50,000 characters of a commit log
// longer than 50,000 bytes. The length check counts bytes; the cut counts
// characters.
func truncateReleaseCommits(commits string) string {
	if len(commits) <= maxReleaseNotesCommitChars {
		return commits
	}
	end, count := len(commits), 0
	for i := range commits {
		if count == maxReleaseNotesCommitChars {
			end = i
			break
		}
		count++
	}
	return fmt.Sprintf("%s\n\n[... truncated, %d total characters]", commits[:end], len(commits))
}

// parseReleaseNotesResponse decodes {title, body}; both are required.
func parseReleaseNotesResponse(text string) (*ReleaseNotesResponse, error) {
	var raw struct {
		Title *string `json:"title"`
		Body  *string `json:"body"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, err
	}
	if raw.Title == nil {
		return nil, errors.New("missing field `title`")
	}
	if raw.Body == nil {
		return nil, errors.New("missing field `body`")
	}
	return &ReleaseNotesResponse{Title: *raw.Title, Body: *raw.Body}, nil
}

// parseGrokReleaseNotesResponse accepts Grok's categorized shape
// ({title, features, fixes, improvements, breaking_changes}) as well and
// renders it as a markdown body.
func parseGrokReleaseNotesResponse(text string) (*ReleaseNotesResponse, error) {
	response, directErr := parseReleaseNotesResponse(text)
	if directErr == nil {
		return response, nil
	}
	var categorized struct {
		Title             *string  `json:"title"`
		Features          []string `json:"features"`
		Fixes             []string `json:"fixes"`
		Improvements      []string `json:"improvements"`
		BreakingChanges   []string `json:"breaking_changes"`
		BreakingChangesV2 []string `json:"breakingChanges"`
	}
	if json.Unmarshal([]byte(text), &categorized) != nil || categorized.Title == nil {
		return nil, directErr
	}
	breaking := categorized.BreakingChanges
	if breaking == nil {
		breaking = categorized.BreakingChangesV2
	}
	var sections []string
	for _, s := range []struct {
		heading string
		items   []string
	}{
		{"Features", categorized.Features},
		{"Fixes", categorized.Fixes},
		{"Improvements", categorized.Improvements},
		{"Breaking Changes", breaking},
	} {
		var bullets []string
		for _, item := range s.items {
			if item = strings.TrimSpace(item); item != "" {
				bullets = append(bullets, "- "+item)
			}
		}
		if len(bullets) > 0 {
			sections = append(sections, "## "+s.heading+"\n\n"+strings.Join(bullets, "\n"))
		}
	}
	if len(sections) == 0 {
		return nil, directErr
	}
	return &ReleaseNotesResponse{Title: *categorized.Title, Body: strings.Join(sections, "\n\n")}, nil
}
