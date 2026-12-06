package search

import (
	"context"
	"log"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// DefaultSearchLimit is the number of sessions returned when the caller
// passes no limit.
const DefaultSearchLimit = 30

// MinQueryLen is the shortest query worth scanning the disk for.
const MinQueryLen = 3

// snippetRadius is the characters of context kept on each side of a match.
const snippetRadius = 70

// SessionSearchHit is one session that contains the query (snake_case, as
// the Rust struct has no rename).
type SessionSearchHit struct {
	SessionID    string  `json:"session_id"`
	SessionName  string  `json:"session_name"`
	ProjectID    string  `json:"project_id"`
	ProjectName  string  `json:"project_name"`
	WorktreeID   string  `json:"worktree_id"`
	WorktreeName string  `json:"worktree_name"`
	WorktreePath string  `json:"worktree_path"`
	Snippet      string  `json:"snippet"`
	MessageID    *string `json:"message_id"`
	MatchCount   uint64  `json:"match_count"`
	UpdatedAt    uint64  `json:"updated_at"`
}

// SessionSearchResponse holds the hits, and whether the limit cut them short.
type SessionSearchResponse struct {
	Hits      []SessionSearchHit `json:"hits"`
	Truncated bool               `json:"truncated"`
}

func init() {
	core.CommandRequired("search_session_messages", []string{"query"}, func(ctx context.Context, rt *core.Runtime, a struct {
		Query string  `json:"query"`
		Limit *uint64 `json:"limit"`
	}) (SessionSearchResponse, error) {
		return SearchSessionMessages(ctx, rt, a.Query, a.Limit)
	})
	core.CommandRequired("get_usage_summary", nil, func(_ context.Context, rt *core.Runtime, a struct {
		Days *uint32 `json:"days"`
	}) ([]UsageSummaryRow, error) {
		return GetUsageSummary(rt, a.Days)
	})
}

type candidate struct {
	project  *projects.Project
	worktree *projects.Worktree
	id       string
	name     string
	at       uint64
}

// SearchSessionMessages searches the message content of every non-archived
// session in every project, newest session first, at most limit sessions
// (nil: DefaultSearchLimit). Rust: search_session_messages.
func SearchSessionMessages(ctx context.Context, rt *core.Runtime, query string, limit *uint64) (SessionSearchResponse, error) {
	empty := SessionSearchResponse{Hits: []SessionSearchHit{}}
	queryLower := strings.ToLower(strings.TrimSpace(query))
	if utf8.RuneCountInString(queryLower) < MinQueryLen {
		return empty, nil
	}
	want := uint64(DefaultSearchLimit)
	if limit != nil {
		want = *limit
	}
	if want == 0 {
		return empty, nil
	}

	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return empty, err
	}
	var candidates []candidate
	for i := range data.Projects {
		project := &data.Projects[i]
		for _, worktree := range data.WorktreesForProject(project.ID) {
			sessions, err := store.LoadSessions(rt, worktree.ID)
			if err != nil {
				log.Printf("[SearchSessions] worktree=%s failed to load sessions: %v", worktree.ID, err)
				continue
			}
			for _, s := range sessions.Sessions {
				if s.ArchivedAt != nil {
					continue
				}
				at := s.UpdatedAt
				if s.LastMessageAt != nil {
					at = *s.LastMessageAt
				}
				candidates = append(candidates, candidate{project, worktree, s.ID, s.Name, at})
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].at > candidates[j].at })

	resp := empty
	for _, c := range candidates {
		if uint64(len(resp.Hits)) >= want {
			resp.Truncated = true
			break
		}
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if hit, ok := searchSession(rt, c, queryLower); ok {
			resp.Hits = append(resp.Hits, hit)
		}
	}
	return resp, nil
}

func searchSession(rt *core.Runtime, c candidate, queryLower string) (SessionSearchHit, bool) {
	metadata, err := store.LoadMetadata(rt, c.id)
	if err != nil || metadata == nil {
		return SessionSearchHit{}, false
	}
	promptHit := false
	for _, run := range metadata.Runs {
		if strings.Contains(strings.ToLower(run.UserMessage), queryLower) {
			promptHit = true
			break
		}
	}
	if !promptHit && !runLogsContain(rt, c.id, metadata.Runs, queryLower) {
		return SessionSearchHit{}, false
	}
	messages, err := store.LoadSessionMessages(rt, c.id)
	if err != nil {
		log.Printf("[SearchSessions] session=%s failed to load messages: %v", c.id, err)
		return SessionSearchHit{}, false
	}
	var first int
	var count uint64
	for i := range messages {
		if strings.Contains(strings.ToLower(messages[i].Content), queryLower) {
			if count == 0 {
				first = i
			}
			count++
		}
	}
	// The raw gate can match inside a tool payload that never renders as
	// message text; such sessions are dropped, not shown as an empty row.
	if count == 0 {
		return SessionSearchHit{}, false
	}
	snippet, ok := BuildSnippet(messages[first].Content, queryLower)
	if !ok {
		return SessionSearchHit{}, false
	}
	messageID := messages[first].ID
	return SessionSearchHit{
		SessionID:    c.id,
		SessionName:  c.name,
		ProjectID:    c.project.ID,
		ProjectName:  c.project.Name,
		WorktreeID:   c.worktree.ID,
		WorktreeName: c.worktree.Name,
		WorktreePath: c.worktree.Path,
		Snippet:      snippet,
		MessageID:    &messageID,
		MatchCount:   count,
		UpdatedAt:    c.at,
	}, true
}

// runLogsContain is the cheap gate: does any raw run log of the session
// contain the query? A hit may be a false positive (inside a tool payload);
// a miss is authoritative. Unreadable or non-UTF-8 logs are skipped.
func runLogsContain(rt *core.Runtime, sessionID string, runs []model.RunEntry, queryLower string) bool {
	for i := range runs {
		path, err := store.RunLogPath(rt, sessionID, runs[i].RunID)
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(raw) {
			continue
		}
		if strings.Contains(strings.ToLower(string(raw)), queryLower) {
			return true
		}
	}
	return false
}

// BuildSnippet returns the content around the first case-insensitive match of
// queryLower (already lowercased), with whitespace collapsed to single spaces
// and an ellipsis at each cut. Rust: build_snippet.
func BuildSnippet(content, queryLower string) (string, bool) {
	var b strings.Builder
	b.Grow(len(content))
	lastWasSpace := false
	for _, r := range content {
		if unicode.IsSpace(r) {
			if !lastWasSpace {
				b.WriteByte(' ')
			}
			lastWasSpace = true
		} else {
			b.WriteRune(r)
			lastWasSpace = false
		}
	}
	collapsed := strings.TrimSpace(b.String())
	lower := strings.ToLower(collapsed)
	byteIndex := strings.Index(lower, queryLower)
	if byteIndex < 0 {
		return "", false
	}
	// Count chars, because lowercasing can change byte length.
	matchChar := utf8.RuneCountInString(lower[:byteIndex])
	queryChars := utf8.RuneCountInString(queryLower)
	chars := []rune(collapsed)
	start := max(matchChar-snippetRadius, 0)
	end := min(matchChar+queryChars+snippetRadius, len(chars))
	// Rust slices chars[start..end] and panics when a lowercase expansion
	// pushes start past end; clamp instead.
	start = min(start, end)

	var out strings.Builder
	if start > 0 {
		out.WriteString("…")
	}
	out.WriteString(string(chars[start:end]))
	if end < len(chars) {
		out.WriteString("…")
	}
	return out.String(), true
}
