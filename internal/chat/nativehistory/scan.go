package nativehistory

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Where each CLI keeps its history, relative to the home directory.
var (
	codexSessionsDir     = []string{".codex", "sessions"}
	claudeProjectsDir    = []string{".claude", "projects"}
	opencodeStorageDir   = []string{".local", "share", "opencode", "storage"}
	piSessionsDir        = []string{".pi", "agent", "sessions"}
	cursorDir            = []string{".cursor"}
	antigravityCacheFile = []string{".gemini", "antigravity-cli", "cache", "last_conversations.json"}
)

func under(home string, parts []string) string {
	return filepath.Join(append([]string{home}, parts...)...)
}

// ---- Codex: ~/.codex/sessions/**/rollout-*.jsonl

func listCodex(home string, wt worktree) ([]Session, error) {
	var out []Session
	for _, path := range codexRollouts(home) {
		if s, ok := parseCodexSession(path, wt); ok {
			out = append(out, s)
		}
	}
	return newestFirst(out), nil
}

func codexIDs(home string, wt worktree) ([]string, error) {
	var ids []string
	for _, path := range codexRollouts(home) {
		if id, ok := parseCodexIdentity(path, wt); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func codexRollouts(home string) []string {
	return collectFiles(under(home, codexSessionsDir), func(name string) bool {
		_, ext, ok := splitExt(name)
		return ok && ext == "jsonl" && utf8.ValidString(name) && strings.HasPrefix(name, "rollout-")
	})
}

func parseCodexSession(path string, wt worktree) (Session, bool) {
	lines, ok := readLines(path, 500)
	if !ok {
		return Session{}, false
	}
	var id, cwd, title, source, originator *string
	for _, line := range lines {
		v, ok := parseJSON(line)
		if !ok {
			return Session{}, false
		}
		if isStr(v, "type", "session_meta") {
			payload, ok := field(v, "payload")
			if !ok {
				return Session{}, false
			}
			id, cwd = optStr(payload, "id"), optStr(payload, "cwd")
			source, originator = optStr(payload, "source"), optStr(payload, "originator")
		}
		if title == nil {
			if t, ok := codexTitle(v); ok {
				title = &t
			}
		}
		if id != nil && cwd != nil && title != nil {
			break
		}
	}
	if id == nil || cwd == nil {
		return Session{}, false
	}
	// Like Codex's own resume picker: saved sessions for the cwd, Jean's
	// included, but not one-shot `codex exec` runs.
	if isCodexExec(source, originator) || !wt.matches(*cwd) || title == nil {
		return Session{}, false
	}
	return Session{
		Backend:    "codex",
		ID:         *id,
		Title:      *title,
		Cwd:        *cwd,
		UpdatedAt:  fileUpdatedAt(path),
		ResumeArgs: []string{"resume", *id},
		SourcePath: path,
	}, true
}

// parseCodexIdentity reads only the session id, so tracking sees a session
// before its first prompt gives it a title.
func parseCodexIdentity(path string, wt worktree) (string, bool) {
	lines, ok := readLines(path, 100)
	if !ok {
		return "", false
	}
	for _, line := range lines {
		v, ok := parseJSON(line)
		if !ok {
			return "", false
		}
		if !isStr(v, "type", "session_meta") {
			continue
		}
		payload, ok := field(v, "payload")
		if !ok || isCodexExec(optStr(payload, "source"), optStr(payload, "originator")) {
			return "", false
		}
		cwd, ok := strField(payload, "cwd")
		if !ok || !wt.matches(cwd) {
			return "", false
		}
		return strField(payload, "id")
	}
	return "", false
}

func isCodexExec(source, originator *string) bool {
	return (source != nil && *source == "exec") || (originator != nil && *originator == "codex_exec")
}

// codexTitle is the first real user prompt on a rollout line: an event_msg
// user_message, or an input_text of a user response_item.
func codexTitle(v any) (string, bool) {
	if isStr(v, "type", "event_msg") {
		payload, ok := field(v, "payload")
		if !ok {
			return "", false
		}
		if isStr(payload, "type", "user_message") {
			message, ok := strField(payload, "message")
			if !ok {
				return "", false
			}
			return trimUserTitle(message, codexContextPrefixes)
		}
	}
	if isStr(v, "type", "response_item") {
		payload, ok := field(v, "payload")
		if !ok {
			return "", false
		}
		if isStr(payload, "type", "message") && isStr(payload, "role", "user") {
			if items, ok := get(payload, "content").([]any); ok {
				return titleFromItems(items, "input_text", func(text string) (string, bool) {
					return trimUserTitle(text, codexContextPrefixes)
				})
			}
		}
	}
	return "", false
}

// ---- Claude: ~/.claude/projects/<encoded worktree>/*.jsonl

func listClaude(home string, wt worktree) ([]Session, error) {
	// Only this project's directory: scanning every project parsed
	// thousands of unrelated transcripts.
	dir, ok := claudeProjectDir(under(home, claudeProjectsDir), wt.path)
	if !ok {
		return nil, nil
	}
	var out []Session
	for _, path := range collectFiles(dir, isJSONL) {
		if s, ok := parseClaudeSession(path, wt); ok {
			out = append(out, s)
		}
	}
	return newestFirst(out), nil
}

// parseClaudeSession reads only the first 200 lines: transcripts inline tool
// output and reach tens of MB, and every field needed is near the top.
func parseClaudeSession(path string, wt worktree) (Session, bool) {
	id, _, _ := splitExt(filepath.Base(path))
	if !utf8.ValidString(id) {
		return Session{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return Session{}, false
	}
	defer f.Close()

	var cwd, title, slug *string
	lines := newLineReader(f)
	for range 200 {
		line, ok := lines.next()
		if !ok {
			break
		}
		v, ok := parseJSON(line)
		if !ok {
			continue
		}
		if s, ok := strField(v, "sessionId"); ok {
			id = s
		}
		if cwd == nil {
			cwd = optStr(v, "cwd")
		}
		if slug == nil {
			if s, ok := strField(v, "slug"); ok {
				h := humanizeSlug(s)
				slug = &h
			}
		}
		if title == nil && isStr(v, "type", "user") && !isTrue(v, "isSidechain") {
			message := get(v, "message")
			if content, ok := field(message, "content"); ok {
				if t, ok := titleFromContent(content, trimClaudeTitle); ok {
					title = &t
				}
			}
		}
		if cwd != nil && title != nil {
			break
		}
	}
	if cwd == nil || !wt.matches(*cwd) {
		return Session{}, false
	}
	name := "Claude session"
	if title != nil {
		name = *title
	} else if slug != nil {
		name = *slug
	}
	return Session{
		Backend:    "claude",
		ID:         id,
		Title:      name,
		Cwd:        *cwd,
		UpdatedAt:  fileUpdatedAt(path),
		ResumeArgs: []string{"--resume", id},
		SourcePath: path,
	}, true
}

func trimClaudeTitle(text string) (string, bool) { return trimUserTitle(text, nativeContextPrefixes) }

// claudeProjectDirMaxLen is the length past which Claude Code truncates an
// encoded project name and appends a hash of the full path.
const claudeProjectDirMaxLen = 200

// escapeClaudeProjectDir encodes a path as Claude Code names its project
// directory: every non-alphanumeric UTF-16 unit becomes "-".
//
//	C:\Users\me\repo      -> C--Users-me-repo
//	/Users/me/coolify.io  -> -Users-me-coolify-io
//	/root/.local/my_repo  -> -root--local-my-repo
func escapeClaudeProjectDir(path string) string {
	var b strings.Builder
	for _, r := range strings.TrimRight(path, `/\`) {
		switch {
		case r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r >= 0x10000:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// claudeProjectDir finds the worktree's directory under projectsRoot. An
// exact miss is retried ignoring case (Windows drive letters: d--… vs D--…),
// and a name over the length limit matches on its truncated prefix.
func claudeProjectDir(projectsRoot, worktreePath string) (string, bool) {
	escaped := escapeClaudeProjectDir(worktreePath)
	if exact := filepath.Join(projectsRoot, escaped); isDir(exact) {
		return exact, true
	}
	wanted := strings.ToLower(escaped)
	return findChildDir(projectsRoot, func(name string) bool {
		if len(wanted) > claudeProjectDirMaxLen {
			return strings.HasPrefix(name, wanted[:claudeProjectDirMaxLen]+"-")
		}
		return name == wanted
	})
}

// ---- Cursor: CLI chats in ~/.cursor/chats/<workspace>/<chat>/meta.json,
// IDE Composer transcripts in ~/.cursor/projects/<encoded>/agent-transcripts.

func listCursor(home string, wt worktree) ([]Session, error) {
	root := under(home, cursorDir)
	out := cursorCLIChats(filepath.Join(root, "chats"), wt)
	seen := map[string]bool{}
	for _, s := range out {
		seen[s.ID] = true
	}
	if dir, ok := cursorProjectDir(filepath.Join(root, "projects"), wt.path); ok {
		transcripts := filepath.Join(dir, "agent-transcripts")
		if isDir(transcripts) {
			for _, path := range collectFiles(transcripts, isJSONL) {
				if s, ok := parseCursorTranscript(path, wt); ok && !seen[s.ID] {
					seen[s.ID] = true
					out = append(out, s)
				}
			}
		}
	}
	return newestFirst(out), nil
}

func cursorIDs(home string, wt worktree) ([]string, error) {
	var ids []string
	for _, s := range cursorCLIChats(filepath.Join(under(home, cursorDir), "chats"), wt) {
		ids = append(ids, s.ID)
	}
	return ids, nil
}

func cursorCLIChats(chatsRoot string, wt worktree) []Session {
	var out []Session
	workspaces, _ := os.ReadDir(chatsRoot)
	for _, workspace := range workspaces {
		chats, _ := os.ReadDir(filepath.Join(chatsRoot, workspace.Name()))
		for _, chat := range chats {
			if s, ok := parseCursorChatMeta(filepath.Join(chatsRoot, workspace.Name(), chat.Name(), "meta.json"), wt); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func parseCursorChatMeta(path string, wt worktree) (Session, bool) {
	v, ok := readJSONFile(path)
	if !ok {
		return Session{}, false
	}
	if has, ok := boolField(v, "hasConversation"); ok && !has {
		return Session{}, false
	}
	cwd, ok := strField(v, "cwd")
	if !ok || !wt.matches(cwd) {
		return Session{}, false
	}
	id := filepath.Base(filepath.Dir(path))
	if !utf8.ValidString(id) {
		return Session{}, false
	}
	title := "Untitled Cursor chat"
	if t, ok := strField(v, "title"); ok {
		if t, ok := trimTitle(t); ok {
			title = t
		}
	}
	updatedAt := fileUpdatedAt(path)
	if ms, ok := firstPresent(v, "updatedAtMs", "createdAtMs"); ok {
		if ms, ok := u64Value(ms); ok {
			updatedAt = ms / 1000
		}
	}
	return Session{
		Backend:    "cursor",
		ID:         id,
		Title:      title,
		Cwd:        cwd,
		UpdatedAt:  updatedAt,
		ResumeArgs: []string{"--resume", id},
		SourcePath: path,
	}, true
}

func parseCursorTranscript(path string, wt worktree) (Session, bool) {
	lines, ok := readLines(path, 500)
	if !ok {
		return Session{}, false
	}
	id, _, _ := splitExt(filepath.Base(path))
	if !utf8.ValidString(id) {
		return Session{}, false
	}
	var title *string
	for _, line := range lines {
		v, ok := parseJSON(line)
		if !ok {
			return Session{}, false
		}
		if isStr(v, "role", "user") && !isTrue(v, "isSidechain") {
			message := get(v, "message")
			if content, ok := field(message, "content"); ok {
				if t, ok := titleFromContent(content, trimCursorTitle); ok {
					title = &t
					break
				}
			}
		}
	}
	if title == nil {
		return Session{}, false
	}
	return Session{
		Backend:    "cursor",
		ID:         id,
		Title:      *title,
		Cwd:        wt.path,
		UpdatedAt:  fileUpdatedAt(path),
		ResumeArgs: []string{"--resume", id},
		SourcePath: path,
	}, true
}

func trimCursorTitle(text string) (string, bool) {
	if hasContextPrefix(text, nativeContextPrefixes) {
		return "", false
	}
	return trimTitle(stripWrappingTag(text, "user_query"))
}

// escapeCursorProjectDir encodes a path as Cursor names its project folder:
// /home/u/app -> home-u-app, D:\gpanel -> D-gpanel.
func escapeCursorProjectDir(path string) string {
	parts := strings.FieldsFunc(strings.ReplaceAll(path, ":", ""), func(r rune) bool { return r == '/' || r == '\\' })
	return strings.Join(parts, "-")
}

func cursorProjectDir(projectsRoot, worktreePath string) (string, bool) {
	escaped := escapeCursorProjectDir(worktreePath)
	if exact := filepath.Join(projectsRoot, escaped); isDir(exact) {
		return exact, true
	}
	wanted := strings.ToLower(escaped)
	return findChildDir(projectsRoot, func(name string) bool { return name == wanted })
}

// ---- OpenCode 1.x: ~/.local/share/opencode/storage/session/**/*.json

func listOpencode(home string, wt worktree) ([]Session, error) {
	var out []Session
	for _, path := range opencodeSessionFiles(home) {
		if s, ok := parseOpencodeSession(home, path, wt); ok {
			out = append(out, s)
		}
	}
	return newestFirst(out), nil
}

func opencodeIDs(home string, wt worktree) ([]string, error) {
	var ids []string
	for _, path := range opencodeSessionFiles(home) {
		v, ok := readJSONFile(path)
		if !ok {
			continue
		}
		if cwd, ok := opencodeCwd(home, path, v); ok && wt.matches(cwd) {
			if id, ok := strField(v, "id"); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func opencodeSessionFiles(home string) []string {
	return collectFiles(filepath.Join(under(home, opencodeStorageDir), "session"), func(name string) bool {
		_, ext, ok := splitExt(name)
		return ok && ext == "json"
	})
}

func parseOpencodeSession(home, path string, wt worktree) (Session, bool) {
	v, ok := readJSONFile(path)
	if !ok {
		return Session{}, false
	}
	id, ok := strField(v, "id")
	if !ok {
		return Session{}, false
	}
	cwd, ok := opencodeCwd(home, path, v)
	if !ok || !wt.matches(cwd) {
		return Session{}, false
	}
	rawTitle, ok := strField(v, "title")
	if !ok {
		return Session{}, false
	}
	title, ok := trimTitle(rawTitle)
	if !ok {
		return Session{}, false
	}
	updatedAt := fileUpdatedAt(path)
	timeField := get(v, "time")
	if ms, ok := firstPresent(timeField, "updated", "created"); ok {
		if ms, ok := u64Value(ms); ok {
			updatedAt = ms / 1000
		}
	}
	return Session{
		Backend:    "opencode",
		ID:         id,
		Title:      title,
		Cwd:        cwd,
		UpdatedAt:  updatedAt,
		ResumeArgs: []string{"--session", id},
		SourcePath: path,
	}, true
}

// opencodeCwd is the session's "directory" (or legacy "path"), else the
// worktree of the project its folder names.
func opencodeCwd(home, path string, v any) (string, bool) {
	if dir, ok := firstPresent(v, "directory", "path"); ok {
		if s, ok := dir.(string); ok {
			return s, true
		}
	}
	projectID := filepath.Base(filepath.Dir(path))
	if !utf8.ValidString(projectID) {
		return "", false
	}
	project, ok := readJSONFile(filepath.Join(under(home, opencodeStorageDir), "project", projectID+".json"))
	if !ok {
		return "", false
	}
	return strField(project, "worktree")
}

// ---- Antigravity: ~/.gemini/antigravity-cli/cache/last_conversations.json,
// one conversation id per cwd.

func listAntigravity(home string, wt worktree) ([]Session, error) {
	path := under(home, antigravityCacheFile)
	data, ok := readUTF8(path)
	if !ok {
		return nil, nil
	}
	v, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse Antigravity conversation cache: %v", err)
	}
	entries, ok := v.(map[string]any)
	if !ok {
		return nil, nil
	}
	// serde_json without preserve_order iterates keys sorted.
	cwds := make([]string, 0, len(entries))
	for cwd := range entries {
		cwds = append(cwds, cwd)
	}
	slices.Sort(cwds)
	i := slices.IndexFunc(cwds, wt.matches)
	if i < 0 {
		return nil, nil
	}
	id, ok := entries[cwds[i]].(string)
	if !ok {
		return nil, nil
	}
	return []Session{{
		Backend:    "antigravity",
		ID:         id,
		Title:      "Antigravity " + truncateBytes(id, 8),
		Cwd:        wt.path,
		UpdatedAt:  fileUpdatedAt(path),
		ResumeArgs: []string{"--conversation", id},
		SourcePath: path,
	}}, nil
}

func antigravityIDs(home string, wt worktree) ([]string, error) {
	sessions, err := listAntigravity(home, wt)
	var ids []string
	for _, s := range sessions {
		ids = append(ids, s.ID)
	}
	return ids, err
}

// ---- PI: ~/.pi/agent/sessions/**/*.jsonl

func listPi(home string, wt worktree) ([]Session, error) {
	var out []Session
	for _, path := range collectFiles(under(home, piSessionsDir), isJSONL) {
		if s, ok := parsePiSession(path, wt); ok {
			out = append(out, s)
		}
	}
	return newestFirst(out), nil
}

func parsePiSession(path string, wt worktree) (Session, bool) {
	lines, ok := readLines(path, 500)
	if !ok {
		return Session{}, false
	}
	var id, cwd, title *string
	for _, line := range lines {
		v, ok := parseJSON(line)
		if !ok {
			return Session{}, false
		}
		if isStr(v, "type", "session") {
			id, cwd = optStr(v, "id"), optStr(v, "cwd")
		}
		message := get(v, "message")
		if title == nil && isStr(v, "type", "message") && isStr(message, "role", "user") {
			if t, ok := titleFromContent(get(message, "content"), trimTitle); ok {
				title = &t
			}
		}
		if id != nil && cwd != nil && title != nil {
			break
		}
	}
	if id == nil || cwd == nil || !wt.matches(*cwd) {
		return Session{}, false
	}
	name := "PI session"
	if title != nil {
		name = *title
	}
	return Session{
		Backend:    "pi",
		ID:         *id,
		Title:      name,
		Cwd:        *cwd,
		UpdatedAt:  fileUpdatedAt(path),
		ResumeArgs: []string{"--session", *id},
		SourcePath: path,
	}, true
}

// ---- Shared

// newestFirst sorts by updatedAt, newest first, and keeps maxCacheRows.
func newestFirst(sessions []Session) []Session {
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].UpdatedAt > sessions[j].UpdatedAt })
	if len(sessions) > maxCacheRows {
		sessions = sessions[:maxCacheRows]
	}
	return sessions
}

func isJSONL(name string) bool {
	_, ext, ok := splitExt(name)
	return ok && ext == "jsonl"
}

// collectFiles walks root, following directory symlinks as Rust's
// Path::is_dir does, and returns the files keep accepts by name, at most
// maxHistoryFiles. A missing or unreadable directory yields nothing.
func collectFiles(root string, keep func(name string) bool) []string {
	var files []string
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if len(files) >= maxHistoryFiles {
				return
			}
			path := filepath.Join(dir, entry.Name())
			if isDir(path) {
				walk(path)
			} else if keep(entry.Name()) {
				files = append(files, path)
			}
		}
	}
	walk(root)
	return files
}

// findChildDir returns the first real (not symlinked) directory under root
// whose lowercased name matches.
func findChildDir(root string, match func(lowerName string) bool) (string, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() && match(strings.ToLower(entry.Name())) {
			return filepath.Join(root, entry.Name()), true
		}
	}
	return "", false
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// fileUpdatedAt is the file's mtime in Unix seconds, 0 when unknown.
func fileUpdatedAt(path string) uint64 {
	info, err := os.Stat(path)
	if err != nil || info.ModTime().Unix() < 0 {
		return 0
	}
	return uint64(info.ModTime().Unix())
}
