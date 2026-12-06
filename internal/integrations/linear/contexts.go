package linear

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
)

// =============================================================================
// Context images
// =============================================================================

var (
	markdownImageRe = regexp.MustCompile(`!\[([^\]]*)\]\(\s*<?([^)\s>]+)>?\s*\)`)
	htmlImageRe     = regexp.MustCompile(`(<img\b[^>]*\bsrc\s*=\s*["'])([^"']+)(["'][^>]*>)`)
)

func isTrustedImageURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "uploads.linear.app" || strings.HasSuffix(host, ".uploads.linear.app")
}

// extractImageURLs lists the trusted Linear upload URLs of markdown and HTML
// images, markdown images first, without repeats.
func extractImageURLs(markdown string) []string {
	var urls []string
	add := func(u string) {
		if isTrustedImageURL(u) && !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	for _, m := range markdownImageRe.FindAllStringSubmatch(markdown, -1) {
		add(m[2])
	}
	for _, m := range htmlImageRe.FindAllStringSubmatch(markdown, -1) {
		add(m[2])
	}
	return urls
}

// replaceSubmatches is regex replace_all with a closure over the capture groups.
func replaceSubmatches(re *regexp.Regexp, s string, fn func(groups []string) string) string {
	var b strings.Builder
	last := 0
	for _, idx := range re.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:idx[0]])
		groups := make([]string, len(idx)/2)
		for i := range groups {
			if idx[2*i] >= 0 {
				groups[i] = s[idx[2*i]:idx[2*i+1]]
			}
		}
		b.WriteString(fn(groups))
		last = idx[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// rewriteImageURLs points cached images at their local files.
func rewriteImageURLs(markdown string, replacements map[string]string) string {
	rewritten := replaceSubmatches(markdownImageRe, markdown, func(g []string) string {
		if p, ok := replacements[g[2]]; ok {
			return fmt.Sprintf("![%s](<%s>)", g[1], p)
		}
		return g[0]
	})
	return replaceSubmatches(htmlImageRe, rewritten, func(g []string) string {
		if p, ok := replacements[g[2]]; ok {
			return g[1] + p + g[3]
		}
		return g[0]
	})
}

func imageExtension(rawURL, contentType string) string {
	ct, _, _ := strings.Cut(contentType, ";")
	switch ct {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	case "image/svg+xml":
		return "svg"
	}
	lower := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lower, ".png"):
		return "png"
	case strings.Contains(lower, ".jpg"), strings.Contains(lower, ".jpeg"):
		return "jpg"
	case strings.Contains(lower, ".gif"):
		return "gif"
	case strings.Contains(lower, ".webp"):
		return "webp"
	case strings.Contains(lower, ".svg"):
		return "svg"
	}
	return "bin"
}

func downloadContextImage(ctx context.Context, apiKey, rawURL, cacheDir string) (string, error) {
	if !isTrustedImageURL(rawURL) {
		return "", fmt.Errorf("Refusing untrusted Linear image URL: %s", rawURL)
	}
	sum := sha256.Sum256([]byte(rawURL))
	hash := hex.EncodeToString(sum[:])

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("Failed to download Linear image: %v", err)
	}
	req.Header.Set("Authorization", apiKey)
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("Failed to download Linear image: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("Linear image download failed with status %s", statusText(resp.StatusCode))
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType != "" && !strings.HasPrefix(contentType, "image/") {
		return "", fmt.Errorf("Linear image URL returned non-image content type: %s", contentType)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxContextImageBytes+1))
	if err != nil {
		return "", fmt.Errorf("Failed to read Linear image bytes: %v", err)
	}
	if len(data) > maxContextImageBytes {
		return "", errors.New("Linear image is too large to cache")
	}

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Linear image cache directory: %v", err)
	}
	file := filepath.Join(cacheDir, hash+"."+imageExtension(rawURL, contentType))
	if _, err := os.Stat(file); err != nil {
		if err := os.WriteFile(file, data, 0o644); err != nil {
			return "", fmt.Errorf("Failed to write Linear image cache file: %v", err)
		}
	}
	return file, nil
}

func cacheMarkdownImages(ctx context.Context, markdown, apiKey, cacheDir string, replacements map[string]string) string {
	for _, u := range extractImageURLs(markdown) {
		if _, done := replacements[u]; done {
			continue
		}
		p, err := downloadContextImage(ctx, apiKey, u, cacheDir)
		if err != nil {
			log.Printf("Failed to cache Linear context image: %v", err)
			continue
		}
		replacements[u] = p
	}
	return rewriteImageURLs(markdown, replacements)
}

// cacheContextImages downloads the Linear upload images of the description and
// comments and points the markdown at the cached files, so agents can read them.
func cacheContextImages(ctx context.Context, detail *IssueDetail, apiKey, cacheDir string) {
	replacements := map[string]string{}
	if detail.Description != nil {
		d := cacheMarkdownImages(ctx, *detail.Description, apiKey, cacheDir, replacements)
		detail.Description = &d
	}
	for i := range detail.Comments {
		detail.Comments[i].Body = cacheMarkdownImages(ctx, detail.Comments[i].Body, apiKey, cacheDir, replacements)
	}
}

// =============================================================================
// Context files
// =============================================================================

func contextFile(rt *core.Runtime, projectName, identifier string) string {
	return filepath.Join(github.ContextsDir(rt), fmt.Sprintf("%s-linear-%s.md", projectName, strings.ToLower(identifier)))
}

// LoadIssueContext mirrors load_linear_issue_context: it fetches the issue,
// writes its context file and references it from the session.
func LoadIssueContext(ctx context.Context, rt *core.Runtime, sessionID, projectID, issueID string) (LoadedIssueContext, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return LoadedIssueContext{}, err
	}
	detail, err := GetIssue(ctx, rt, projectID, issueID)
	if err != nil {
		return LoadedIssueContext{}, err
	}
	dir := github.ContextsDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return LoadedIssueContext{}, fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	identifierLower := strings.ToLower(detail.Identifier)
	cacheDir := filepath.Join(dir, "linear-context-images", cfg.projectName, identifierLower)
	cacheContextImages(ctx, &detail, cfg.apiKey, cacheDir)

	if err := os.WriteFile(contextFile(rt, cfg.projectName, detail.Identifier), []byte(FormatIssueContextMarkdown(detail)), 0o644); err != nil {
		return LoadedIssueContext{}, fmt.Errorf("Failed to write Linear issue context file: %v", err)
	}
	if err := AddReference(rt, cfg.projectName, detail.Identifier, sessionID); err != nil {
		return LoadedIssueContext{}, err
	}
	u := detail.URL
	return LoadedIssueContext{
		Identifier:   detail.Identifier,
		Title:        detail.Title,
		CommentCount: len(detail.Comments),
		ProjectName:  cfg.projectName,
		URL:          &u,
	}, nil
}

// sessionKeys is the session's Linear keys plus its worktree's, deduplicated.
func sessionKeys(rt *core.Runtime, sessionID string, worktreeID *string) ([]string, error) {
	keys, err := SessionRefs(rt, sessionID)
	if err != nil {
		return nil, err
	}
	if worktreeID != nil {
		if more, err := SessionRefs(rt, *worktreeID); err == nil {
			for _, key := range more {
				if !slices.Contains(keys, key) {
					keys = append(keys, key)
				}
			}
		}
	}
	return keys, nil
}

type loadedFile struct {
	identifier, title, content string
}

// loadedFiles reads the context files of the project's Linear keys.
func loadedFiles(rt *core.Runtime, projectName string, keys []string) []loadedFile {
	var files []loadedFile
	for _, key := range keys {
		identifier, ok := strings.CutPrefix(key, projectName+"-")
		if !ok {
			continue
		}
		content, err := os.ReadFile(contextFile(rt, projectName, identifier))
		if err != nil {
			continue
		}
		files = append(files, loadedFile{identifier, titleFromMarkdown(string(content), identifier), string(content)})
	}
	return files
}

// lines splits like Rust's str::lines: on \n, dropping a trailing \r.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range out {
		out[i] = strings.TrimSuffix(l, "\r")
	}
	return out
}

func titleFromMarkdown(content, identifier string) string {
	if ls := lines(content); len(ls) > 0 {
		if rest, ok := strings.CutPrefix(ls[0], "# Linear Issue "); ok {
			if _, title, ok := strings.Cut(rest, ": "); ok {
				return title
			}
		}
	}
	return "Issue " + identifier
}

func commentCount(content string) int {
	parts := strings.Split(content, "## Comments")
	if len(parts) < 2 {
		return 0
	}
	n := 0
	for _, l := range lines(parts[1]) {
		if strings.HasPrefix(l, "### ") {
			n++
		}
	}
	return n
}

func urlFromMarkdown(content string) *string {
	for _, l := range lines(content) {
		if u, ok := strings.CutPrefix(l, "- **URL**: "); ok {
			return &u
		}
	}
	return nil
}

// ListLoadedIssueContexts mirrors list_loaded_linear_issue_contexts.
func ListLoadedIssueContexts(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]LoadedIssueContext, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return nil, err
	}
	keys, err := sessionKeys(rt, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contexts := []LoadedIssueContext{}
	for _, f := range loadedFiles(rt, cfg.projectName, keys) {
		contexts = append(contexts, LoadedIssueContext{
			Identifier:   f.identifier,
			Title:        f.title,
			CommentCount: commentCount(f.content),
			ProjectName:  cfg.projectName,
			URL:          urlFromMarkdown(f.content),
		})
	}
	return contexts, nil
}

// GetIssueContextContents mirrors get_linear_issue_context_contents: the full
// markdown of each loaded context, for prompts that cannot reach Linear.
func GetIssueContextContents(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]IssueContextContent, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return nil, err
	}
	keys, err := sessionKeys(rt, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contents := []IssueContextContent{}
	for _, f := range loadedFiles(rt, cfg.projectName, keys) {
		contents = append(contents, IssueContextContent{Identifier: f.identifier, Title: f.title, Content: f.content})
	}
	return contents, nil
}

// RemoveIssueContext mirrors remove_linear_issue_context: it drops the
// session's reference and deletes the file once nothing references it.
func RemoveIssueContext(rt *core.Runtime, sessionID, projectID, identifier string) error {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return err
	}
	orphaned, err := RemoveReference(rt, cfg.projectName, identifier, sessionID)
	if err != nil {
		return err
	}
	if orphaned {
		_ = os.Remove(contextFile(rt, cfg.projectName, identifier))
	}
	return nil
}

// =============================================================================
// Reference tracking (references.json "linear", key "{project}-{identifier}")
// =============================================================================

// AddReference mirrors add_linear_reference.
func AddReference(rt *core.Runtime, projectName, identifier, sessionID string) error {
	return github.AddReference(rt, github.RefLinear, projectName+"-"+identifier, sessionID)
}

// RemoveReference mirrors remove_linear_reference. It reports whether the
// context just became orphaned.
func RemoveReference(rt *core.Runtime, projectName, identifier, sessionID string) (bool, error) {
	return github.RemoveReference(rt, github.RefLinear, projectName+"-"+identifier, sessionID)
}

// SessionRefs mirrors get_session_linear_refs: the Linear keys a session (or
// worktree) references, sorted.
func SessionRefs(rt *core.Runtime, sessionID string) ([]string, error) {
	return github.SessionRefs(rt, github.RefLinear, sessionID)
}

// SessionIdentifiers mirrors get_session_linear_identifiers: the identifiers
// ("ENG-123") a session references in one project.
func SessionIdentifiers(rt *core.Runtime, sessionID, projectName string) ([]string, error) {
	keys, err := SessionRefs(rt, sessionID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, key := range keys {
		if id, ok := strings.CutPrefix(key, projectName+"-"); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
