package search

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestSnippetMarksBothCutsAndKeepsTheMatch(t *testing.T) {
	content := strings.Repeat("a", 200) + " NEEDLE " + strings.Repeat("b", 200)
	snippet, ok := BuildSnippet(content, "needle")
	if !ok || !strings.HasPrefix(snippet, "…") || !strings.HasSuffix(snippet, "…") || !strings.Contains(snippet, "NEEDLE") {
		t.Fatalf("snippet = %q", snippet)
	}
	// 70 chars each side plus the match, plus the two ellipses.
	if n := len([]rune(snippet)); n != 70+6+70+2 {
		t.Fatalf("snippet length = %d", n)
	}
}

func TestSnippetDoesNotMarkCutsThatDidNotHappen(t *testing.T) {
	if snippet, _ := BuildSnippet("short needle here", "needle"); snippet != "short needle here" {
		t.Fatalf("snippet = %q", snippet)
	}
}

func TestSnippetCollapsesNewlines(t *testing.T) {
	if snippet, _ := BuildSnippet("first line\n\n\tsecond needle line", "needle"); snippet != "first line second needle line" {
		t.Fatalf("snippet = %q", snippet)
	}
}

func TestSnippetSurvivesMultiByteText(t *testing.T) {
	content := strings.Repeat("日本語テキスト", 30) + " needle " + strings.Repeat("ünïcodé", 30)
	snippet, ok := BuildSnippet(content, "needle")
	if !ok || !strings.Contains(snippet, "needle") {
		t.Fatalf("snippet = %q", snippet)
	}
	// Lowercasing that grows the char count must not panic.
	if _, ok := BuildSnippet(strings.Repeat("İ", 200)+"needle", "needle"); !ok {
		t.Fatal("no match after expanding lowercase")
	}
}

func TestSnippetIsCaseInsensitive(t *testing.T) {
	if snippet, _ := BuildSnippet("The Parser Rewrite", "parser"); snippet != "The Parser Rewrite" {
		t.Fatalf("snippet = %q", snippet)
	}
}

func TestSnippetIsNoneWhenTheContentDoesNotMatch(t *testing.T) {
	if _, ok := BuildSnippet("nothing here", "needle"); ok {
		t.Fatal("matched")
	}
}

// End-to-end search over a temp data dir through the command dispatcher.

type fixture struct {
	t  *testing.T
	rt *core.Runtime
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	must(t, err)
	dir := t.TempDir()
	projects := `{"projects":[{"id":"p1","name":"Proj","path":"` + dir + `","default_branch":"main","added_at":1,"order":0}],` +
		`"worktrees":[{"id":"wt1","project_id":"p1","name":"feature","path":"` + dir + `","branch":"b","created_at":1,"order":0}]}`
	must(t, os.WriteFile(filepath.Join(rt.DataDir, "projects.json"), []byte(projects), 0o644))
	return &fixture{t, rt}
}

// session saves a Claude session with one completed run whose assistant
// reply is reply; the raw log also holds toolPayload, which is not text.
func (f *fixture) session(id string, updatedAt uint64, prompt, reply, toolPayload string, archived bool) {
	f.t.Helper()
	m := model.NewSessionMetadata(id, "wt1", "Session "+id, 0)
	if archived {
		m.ArchivedAt = ptr(uint64(5))
	}
	runID := id + "-run"
	m.Runs = []model.RunEntry{{
		RunID: runID, UserMessageID: id + "-user", UserMessage: prompt,
		StartedAt: updatedAt, EndedAt: ptr(updatedAt), Status: model.RunCompleted,
		AssistantMessageID: ptr(id + "-assistant"),
	}}
	must(f.t, store.SaveMetadata(f.rt, &m))
	must(f.t, store.WithIndexMut(f.rt, "wt1", func(index *model.WorktreeIndex) error {
		index.Sessions = append(index.Sessions, m.ToIndexEntry())
		return nil
	}))
	path, err := store.RunLogPath(f.rt, id, runID)
	must(f.t, err)
	lines := []string{
		`{"_run_meta":true,"session_id":"` + id + `","run_id":"` + runID + `"}`,
		mustJSON(f.t, map[string]any{"type": "assistant", "message": map[string]any{"id": "msg", "content": []any{
			map[string]any{"type": "text", "text": reply},
			map[string]any{"type": "tool_use", "id": "tool1", "name": "Bash", "input": map[string]any{"command": toolPayload}},
		}}}),
		`{"type":"result","subtype":"success","session_id":"c1"}`,
	}
	must(f.t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	must(t, err)
	return string(data)
}

func (f *fixture) search(args string) (SessionSearchResponse, string) {
	f.t.Helper()
	raw, err := core.Dispatch(context.Background(), f.rt, "search_session_messages", json.RawMessage(args))
	must(f.t, err)
	var resp SessionSearchResponse
	must(f.t, json.Unmarshal(raw, &resp))
	return resp, string(raw)
}

func TestSearchFindsMessagesNewestFirstAndSkipsArchivedAndToolOnlyMatches(t *testing.T) {
	f := newFixture(t)
	f.session("old", 100, "fix the Parser please", "The parser is fixed. parser done.", "ls", false)
	f.session("new", 300, "hello", "I rewrote the PARSER module", "ls", false)
	f.session("archived", 400, "parser", "parser", "ls", true)
	f.session("tool-only", 500, "hello", "nothing to see", "grep parser src", false)
	f.session("none", 600, "hello", "nothing", "ls", false)

	resp, raw := f.search(`{"query":"  Parser ","limit":null}`)
	if resp.Truncated || len(resp.Hits) != 2 {
		t.Fatalf("resp = %s", raw)
	}
	newHit, oldHit := resp.Hits[0], resp.Hits[1]
	if newHit.SessionID != "new" || oldHit.SessionID != "old" {
		t.Fatalf("order = %s", raw)
	}
	if newHit.Snippet != "I rewrote the PARSER module" || newHit.MatchCount != 1 {
		t.Fatalf("new hit = %+v", newHit)
	}
	// The prompt and the reply both match: two messages, snippet from the first.
	if oldHit.MatchCount != 2 || oldHit.Snippet != "fix the Parser please" || oldHit.MessageID == nil || *oldHit.MessageID != "old-user" {
		t.Fatalf("old hit = %+v", oldHit)
	}
	if oldHit.ProjectID != "p1" || oldHit.ProjectName != "Proj" || oldHit.WorktreeID != "wt1" || oldHit.WorktreeName != "feature" || oldHit.WorktreePath == "" || oldHit.UpdatedAt != 100 || oldHit.SessionName != "Session old" {
		t.Fatalf("old hit = %+v", oldHit)
	}
	for _, key := range []string{`"session_id"`, `"message_id"`, `"match_count"`, `"worktree_path"`, `"truncated":false`} {
		if !strings.Contains(raw, key) {
			t.Errorf("result lacks %s: %s", key, raw)
		}
	}
}

func TestSearchLimitAndShortQueries(t *testing.T) {
	f := newFixture(t)
	f.session("a", 100, "parser one", "x", "ls", false)
	f.session("b", 200, "parser two", "x", "ls", false)

	resp, _ := f.search(`{"query":"parser","limit":1}`)
	if !resp.Truncated || len(resp.Hits) != 1 || resp.Hits[0].SessionID != "b" {
		t.Fatalf("limit 1 = %+v", resp)
	}
	for _, args := range []string{`{"query":"pa"}`, `{"query":"parser","limit":0}`, `{"query":"  é  "}`} {
		if resp, raw := f.search(args); len(resp.Hits) != 0 || resp.Truncated || raw != `{"hits":[],"truncated":false}` {
			t.Fatalf("%s = %s", args, raw)
		}
	}
	if _, err := core.Dispatch(context.Background(), f.rt, "search_session_messages", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: query" {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchWithoutProjectsFile(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	must(t, err)
	resp, err := SearchSessionMessages(context.Background(), rt, "parser", nil)
	if err != nil || len(resp.Hits) != 0 {
		t.Fatalf("resp = %+v err = %v", resp, err)
	}
}

// A run log is scanned in chunks: a match that lies across a chunk border,
// or right after a rune that the border cuts, is still found.
func TestSearchFindsAMatchAcrossTheRunLogChunkBorder(t *testing.T) {
	for _, c := range []struct {
		id, reply, query string
		before           int // bytes of the reply that lie before the border
	}{
		{"ascii", "QUUXBORDER", "quuxborder", 3},
		{"rune", "ÉCLAIRBORDER", "éclairborder", 1},
	} {
		f := newFixture(t)
		f.session(c.id, 100, "hello", c.reply, "ls", false)
		path, err := store.RunLogPath(f.rt, c.id, c.id+"-run")
		must(t, err)
		log, err := os.ReadFile(path)
		must(t, err)
		pad := strings.Repeat("a", searchChunkSize-c.before-bytes.Index(log, []byte(c.reply)))
		log = bytes.Replace(log, []byte(c.reply), []byte(pad+c.reply), 1)
		if at := bytes.Index(log, []byte(c.reply)); at+c.before != searchChunkSize {
			t.Fatalf("%s: reply at %d, not across the border", c.id, at)
		}
		must(t, os.WriteFile(path, log, 0o644))

		if resp, raw := f.search(`{"query":"` + c.query + `"}`); len(resp.Hits) != 1 || resp.Hits[0].SessionID != c.id {
			t.Errorf("%s: resp = %.300s", c.id, raw)
		}
	}
}
