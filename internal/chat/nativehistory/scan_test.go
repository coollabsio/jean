package nativehistory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fixtures

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeJSONL writes one JSON value per line; a string value is written raw.
func writeJSONL(t *testing.T, path string, lines ...any) string {
	t.Helper()
	var b strings.Builder
	for _, line := range lines {
		if s, ok := line.(string); ok {
			b.WriteString(s)
		} else {
			data, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(data)
		}
		b.WriteByte('\n')
	}
	return writeFile(t, path, b.String())
}

func setMtime(t *testing.T, path string, unix int64) {
	t.Helper()
	if err := os.Chtimes(path, time.Unix(unix, 0), time.Unix(unix, 0)); err != nil {
		t.Fatal(err)
	}
}

type obj = map[string]any

func codexMeta(id, cwd, originator, source string) obj {
	return obj{"type": "session_meta", "payload": obj{"id": id, "cwd": cwd, "originator": originator, "source": source}}
}

func codexUserEvent(message string) obj {
	return obj{"type": "event_msg", "payload": obj{"type": "user_message", "message": message}}
}

const wt = "/tmp/worktree"

// Codex

func TestCodexTitleReadsEventUserMessage(t *testing.T) {
	title, ok := codexTitle(obj{"type": "event_msg", "payload": obj{"type": "user_message", "message": "hello from codex"}})
	if !ok || title != "hello from codex" {
		t.Fatalf("got %q %v", title, ok)
	}
}

func TestCodexParserKeepsJeanSessions(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-jean.jsonl"),
		codexMeta("jean-session", wt, "jean", "vscode"), codexUserEvent("name a session"))
	s, ok := parseCodexSession(path, newWorktree(wt))
	if !ok || s.ID != "jean-session" || s.Title != "name a session" || strings.Join(s.ResumeArgs, " ") != "resume jean-session" {
		t.Fatalf("got %+v %v", s, ok)
	}
	if id, ok := parseCodexIdentity(path, newWorktree(wt)); !ok || id != "jean-session" {
		t.Fatalf("identity %q %v", id, ok)
	}
}

func TestCodexParserIgnoresExecSessions(t *testing.T) {
	for _, meta := range []obj{
		codexMeta("exec-session", wt, "codex_exec", "exec"),
		codexMeta("exec-session", wt, "codex-tui", "exec"),
		codexMeta("exec-session", wt, "codex_exec", "cli"),
	} {
		path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-exec.jsonl"), meta, codexUserEvent("one shot task"))
		if s, ok := parseCodexSession(path, newWorktree(wt)); ok {
			t.Fatalf("exec session listed: %+v", s)
		}
		if _, ok := parseCodexIdentity(path, newWorktree(wt)); ok {
			t.Fatal("exec session tracked")
		}
	}
}

func TestCodexParserKeepsCLISessions(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-cli.jsonl"),
		codexMeta("cli-session", wt, "codex-tui", "cli"),
		codexUserEvent("real cli task"),
		obj{"type": "response_item", "payload": obj{"type": "message", "role": "assistant", "content": []any{obj{"type": "output_text", "text": "done"}}}})
	s, ok := parseCodexSession(path, newWorktree(wt))
	if !ok || s.ID != "cli-session" || s.Title != "real cli task" || strings.Join(s.ResumeArgs, " ") != "resume cli-session" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

func TestCodexParserSkipsContextTitlesAndUsesRealPrompt(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-context.jsonl"),
		codexMeta("context-session", wt, "codex-tui", "cli"),
		obj{"type": "response_item", "payload": obj{"type": "message", "role": "user", "content": []any{
			obj{"type": "input_text", "text": "# AGENTS.md instructions for /tmp/worktree\n\n<INSTRUCTIONS>\nx\n</INSTRUCTIONS>"},
			obj{"type": "input_text", "text": "<environment_context>\n  <cwd>/tmp/worktree</cwd>\n</environment_context>"},
		}}},
		codexUserEvent("hello"),
		obj{"type": "event_msg", "payload": obj{"type": "agent_message", "message": "hello back"}})
	if s, ok := parseCodexSession(path, newWorktree(wt)); !ok || s.Title != "hello" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

func TestCodexParserDropsContextOnlySessionsButTracksThem(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-context-only.jsonl"),
		codexMeta("context-only-session", wt, "codex-tui", "cli"),
		obj{"type": "response_item", "payload": obj{"type": "message", "role": "user", "content": []any{
			obj{"type": "input_text", "text": "# AGENTS.md instructions for /tmp/worktree"},
		}}})
	if s, ok := parseCodexSession(path, newWorktree(wt)); ok {
		t.Fatalf("context-only session listed: %+v", s)
	}
	if id, ok := parseCodexIdentity(path, newWorktree(wt)); !ok || id != "context-only-session" {
		t.Fatalf("identity %q %v", id, ok)
	}
}

func TestCodexParserKeepsPromptOnlyTUISessions(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-prompt-only.jsonl"),
		codexMeta("aborted-session", wt, "codex-tui", "cli"),
		codexUserEvent("ps -ef"),
		obj{"type": "event_msg", "payload": obj{"type": "turn_aborted"}})
	if s, ok := parseCodexSession(path, newWorktree(wt)); !ok || s.ID != "aborted-session" || s.Title != "ps -ef" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

func TestCodexParserGivesUpOnAnInvalidLine(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "rollout-bad.jsonl"),
		codexMeta("s", wt, "codex-tui", "cli"), "not json", codexUserEvent("hello"))
	if s, ok := parseCodexSession(path, newWorktree(wt)); ok {
		t.Fatalf("got %+v", s)
	}
}

// OpenCode

func TestOpencodeIdentityIsAvailableBeforeATitleExists(t *testing.T) {
	home := t.TempDir()
	path := writeFile(t, filepath.Join(under(home, opencodeStorageDir), "session", "proj", "ses.json"),
		`{"id":"opencode-session","directory":"/tmp/worktree"}`)
	if s, ok := parseOpencodeSession(home, path, newWorktree(wt)); ok {
		t.Fatalf("untitled session listed: %+v", s)
	}
	if ids, _ := opencodeIDs(home, newWorktree(wt)); len(ids) != 1 || ids[0] != "opencode-session" {
		t.Fatalf("ids %v", ids)
	}
}

// PI

func TestPiParserReadsSessionIdentityAndFirstUserPrompt(t *testing.T) {
	path := writeJSONL(t, filepath.Join(t.TempDir(), "pi-session.jsonl"),
		obj{"type": "session", "version": 3, "id": "pi-session", "timestamp": "2026-08-09T15:00:45.489Z", "cwd": wt},
		obj{"type": "message", "id": "message-1", "message": obj{"role": "user", "content": []any{obj{"type": "text", "text": "resume this PI task"}}}})
	s, ok := parsePiSession(path, newWorktree(wt))
	if !ok || s.Backend != "pi" || s.ID != "pi-session" || s.Title != "resume this PI task" || strings.Join(s.ResumeArgs, " ") != "--session pi-session" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

// Claude

func TestEscapesClaudeProjectPaths(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/heyandras/devel/coolify.io":  "-Users-heyandras-devel-coolify-io",
		`C:\Users\me\repo`:                   "C--Users-me-repo",
		"/Users/me/repo":                     "-Users-me-repo",
		`C:\Users\me\repo\`:                  "C--Users-me-repo",
		"/root/.local/pr-914-fix_session":    "-root--local-pr-914-fix-session",
		"/home/me/caf\u00e9/\U0001F600-repo": "-home-me-caf-----repo",
	} {
		if got := escapeClaudeProjectDir(in); got != want {
			t.Errorf("escapeClaudeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindsTruncatedLongClaudeProjectDir(t *testing.T) {
	root := t.TempDir()
	long := "/work/" + strings.Repeat("a", 250)
	name := escapeClaudeProjectDir(long)[:claudeProjectDirMaxLen] + "-1x2y3z"
	if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if found, ok := claudeProjectDir(root, long); !ok || filepath.Base(found) != name {
		t.Fatalf("got %q %v", found, ok)
	}
}

func TestFindsClaudeProjectDirIgnoringDriveCase(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "d--work-repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if found, ok := claudeProjectDir(root, `D:\work\repo`); !ok || !strings.EqualFold(filepath.Base(found), "d--work-repo") {
		t.Fatalf("got %q %v", found, ok)
	}
}

func TestClaudeParserReadsMetadataPastInvalidLines(t *testing.T) {
	lines := []any{"not json", `{"sessionId":"s1","cwd":"/tmp/worktree","type":"user","message":{"content":"hello"}}`}
	for range 500 {
		lines = append(lines, "not json")
	}
	path := writeJSONL(t, filepath.Join(t.TempDir(), "session.jsonl"), lines...)
	if s, ok := parseClaudeSession(path, newWorktree(wt)); !ok || s.ID != "s1" || s.Title != "hello" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

func TestClaudeParserReadsOnlyTheHead(t *testing.T) {
	lines := []any{obj{"cwd": wt, "slug": "happy-purple-cat"}}
	for range 250 {
		lines = append(lines, "not json")
	}
	lines = append(lines, obj{"type": "user", "message": obj{"content": "too late"}})
	path := writeJSONL(t, filepath.Join(t.TempDir(), "file-stem-id.jsonl"), lines...)
	s, ok := parseClaudeSession(path, newWorktree(wt))
	if !ok || s.ID != "file-stem-id" || s.Title != "Happy Purple Cat" {
		t.Fatalf("got %+v %v", s, ok)
	}
}

// Cursor

func writeCursorMeta(t *testing.T, chatsRoot, workspace, chatID string, meta obj) {
	t.Helper()
	data, _ := json.Marshal(meta)
	writeFile(t, filepath.Join(chatsRoot, workspace, chatID, "meta.json"), string(data))
}

func TestCursorCLIChatsMatchWorktreeAndSkipEmptyChats(t *testing.T) {
	temp := t.TempDir()
	worktree := filepath.Join(temp, "gpanel")
	other := filepath.Join(temp, "other")
	for _, dir := range []string{worktree, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	chats := filepath.Join(temp, "chats")
	writeCursorMeta(t, chats, "hash-a", "chat-1", obj{
		"schemaVersion": 1, "createdAtMs": 1795196051297, "hasConversation": true,
		"title": "G Panel Parity", "updatedAtMs": 1795231089543, "cwd": worktree,
	})
	writeCursorMeta(t, chats, "hash-a", "chat-empty", obj{"hasConversation": false, "cwd": worktree})
	writeCursorMeta(t, chats, "hash-b", "chat-other", obj{"hasConversation": true, "title": "x", "cwd": other})

	sessions := cursorCLIChats(chats, newWorktree(worktree))
	if len(sessions) != 1 {
		t.Fatalf("got %+v", sessions)
	}
	s := sessions[0]
	if s.ID != "chat-1" || s.Title != "G Panel Parity" || s.UpdatedAt != 1795231089 || strings.Join(s.ResumeArgs, " ") != "--resume chat-1" {
		t.Fatalf("got %+v", s)
	}
}

func TestEscapesCursorProjectPaths(t *testing.T) {
	for in, want := range map[string]string{
		"/home/u/app":       "home-u-app",
		`D:\gpanel`:         "D-gpanel",
		`C:\Users\me\app`:   "C-Users-me-app",
		"/home//u/app/":     "home-u-app",
		"/home/u/my.app:v2": "home-u-my.appv2",
	} {
		if got := escapeCursorProjectDir(in); got != want {
			t.Errorf("escapeCursorProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindsCursorProjectDirIgnoringCase(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "d-gpanel"), 0o755); err != nil {
		t.Fatal(err)
	}
	if found, ok := cursorProjectDir(root, `D:\gpanel`); !ok || !strings.EqualFold(filepath.Base(found), "d-gpanel") {
		t.Fatalf("got %q %v", found, ok)
	}
}

// Titles and paths

func TestTrimTitle(t *testing.T) {
	if _, ok := trimTitle(" \n\t "); ok {
		t.Fatal("blank title accepted")
	}
	if got, _ := trimTitle("  fix\n\nthe   bug\u00a0now "); got != "fix the bug now" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("é", 97)
	if got, _ := trimTitle(long); got != strings.Repeat("é", 93)+"…" {
		t.Fatalf("got %q", got)
	}
	if got, _ := trimTitle(strings.Repeat("é", 96)); got != strings.Repeat("é", 96) {
		t.Fatalf("96 characters cut: %q", got)
	}
}

func TestCursorTitleStripsUserQueryTag(t *testing.T) {
	if got, ok := trimCursorTitle("  <user_query>\n fix it \n</user_query> "); !ok || got != "fix it" {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := trimCursorTitle("<local-command-caveat>x"); ok {
		t.Fatal("context accepted as title")
	}
}

func TestSamePathIgnoresTrailingSlashAndResolvesSymlinks(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	w := newWorktree(dir)
	for _, cwd := range []string{dir, dir + "/", link, filepath.Join(dir, ".")} {
		if !w.matches(cwd) {
			t.Errorf("%q should match %q", cwd, dir)
		}
	}
	missing := newWorktree("/no/such/dir")
	for cwd, want := range map[string]bool{"/no/such/dir/": true, "/no//such/./dir": true, "/no/such/x/../dir": false, "/no/such": false} {
		if got := missing.matches(cwd); got != want {
			t.Errorf("matches(%q) = %v, want %v", cwd, got, want)
		}
	}
}

func TestTruncateBytesKeepsCharacters(t *testing.T) {
	if got := truncateBytes("abcdefgh-ijk", 8); got != "abcdefgh" {
		t.Fatalf("got %q", got)
	}
	if got := truncateBytes("abcdefgé", 8); got != "abcdefg" {
		t.Fatalf("got %q", got)
	}
}
