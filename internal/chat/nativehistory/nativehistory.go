package nativehistory

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

const (
	maxHistoryFiles   = 10_000
	maxCacheRows      = 500
	maxResults        = 100
	defaultResults    = 5
	cacheTTL          = 30 * time.Second
	fastTrackAttempts = 90
	maxTrackAttempts  = 261
)

// Session is one conversation a CLI stored itself. Rust:
// NativeCliHistorySession.
type Session struct {
	Backend    string   `json:"backend"`
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Cwd        string   `json:"cwd"`
	UpdatedAt  uint64   `json:"updatedAt"`
	ResumeArgs []string `json:"resumeArgs"`
	SourcePath string   `json:"sourcePath"`
}

// nativeBackend is what Jean can do with one CLI's own history.
type nativeBackend struct {
	jean model.Backend
	// list returns the sessions for the worktree, newest first, at most
	// maxCacheRows.
	list func(home string, wt worktree) ([]Session, error)
	// trackIDs returns the ids a new terminal run is diffed against; nil when
	// tracking is unsupported.
	trackIDs func(home string, wt worktree) ([]string, error)
	// resumeID is the metadata field a bound id goes to; nil when binding is
	// unsupported.
	resumeID func(*model.SessionMetadata) **string
}

var backends = map[string]nativeBackend{
	"claude": {
		jean:     model.BackendClaude,
		list:     listClaude,
		resumeID: func(m *model.SessionMetadata) **string { return &m.ClaudeSessionID },
	},
	"codex": {
		jean:     model.BackendCodex,
		list:     listCodex,
		trackIDs: codexIDs,
		resumeID: func(m *model.SessionMetadata) **string { return &m.CodexThreadID },
	},
	"opencode": {
		jean:     model.BackendOpencode,
		list:     listOpencode,
		trackIDs: opencodeIDs,
		resumeID: func(m *model.SessionMetadata) **string { return &m.OpencodeSessionID },
	},
	"cursor": {
		jean:     model.BackendCursor,
		list:     listCursor,
		trackIDs: cursorIDs,
		resumeID: func(m *model.SessionMetadata) **string { return &m.CursorChatID },
	},
	"antigravity": {
		jean:     model.BackendAntigravity,
		list:     listAntigravity,
		trackIDs: antigravityIDs,
		resumeID: func(m *model.SessionMetadata) **string { return &m.AntigravitySessionID },
	},
	"pi": {
		jean:     model.BackendPi,
		list:     listPi,
		resumeID: func(m *model.SessionMetadata) **string { return &m.PiSessionID },
	},
	"commandcode": {
		jean: model.BackendCommandcode,
		list: func(string, worktree) ([]Session, error) { return nil, nil },
	},
}

func init() {
	core.CommandRequired("list_native_cli_sessions", []string{"worktree_path", "backend"}, listCmd)
	core.CommandRequired("bind_native_cli_session", []string{"session_id", "backend", "native_session_id"}, bindCmd)
	core.CommandRequired("track_native_cli_session", []string{"worktree_path", "session_id", "backend"}, trackCmd)
}

type listArgs struct {
	WorktreePath string  `json:"worktreePath"`
	Backend      string  `json:"backend"`
	SearchQuery  *string `json:"searchQuery"`
	ResultLimit  *uint64 `json:"resultLimit"`
}

func listCmd(_ context.Context, _ *core.Runtime, a listArgs) ([]Session, error) {
	query := ""
	if a.SearchQuery != nil {
		query = strings.ToLower(strings.TrimSpace(*a.SearchQuery))
	}
	limit := uint64(defaultResults)
	if query != "" {
		limit = maxResults
	}
	if a.ResultLimit != nil {
		limit = min(max(*a.ResultLimit, 1), maxResults)
	}
	sessions, err := cachedSessions(newWorktree(a.WorktreePath), a.Backend)
	if err != nil {
		return nil, err
	}
	return filterSessions(sessions, query, int(limit)), nil
}

type bindArgs struct {
	SessionID       string `json:"sessionId"`
	Backend         string `json:"backend"`
	NativeSessionID string `json:"nativeSessionId"`
}

func bindCmd(_ context.Context, rt *core.Runtime, a bindArgs) (any, error) {
	if !isSessionFileName(a.SessionID) {
		return nil, fmt.Errorf("Session %s not found", a.SessionID)
	}
	return nil, persistNativeID(rt, a.SessionID, a.Backend, a.NativeSessionID)
}

type trackArgs struct {
	WorktreePath string `json:"worktreePath"`
	SessionID    string `json:"sessionId"`
	Backend      string `json:"backend"`
}

// trackCmd snapshots the CLI's history before a new terminal run starts, then
// binds the one conversation that appears to the Jean session. It never
// guesses between several new ones.
func trackCmd(_ context.Context, rt *core.Runtime, a trackArgs) (any, error) {
	b, ok := backends[a.Backend]
	if !ok || b.trackIDs == nil {
		return nil, fmt.Errorf("Native CLI tracking is not supported for backend %s", a.Backend)
	}
	if !isSessionFileName(a.SessionID) {
		return nil, fmt.Errorf("Session %s not found", a.SessionID)
	}
	metadata, err := store.LoadMetadata(rt, a.SessionID)
	if err != nil {
		return nil, err
	}
	if metadata == nil {
		return nil, fmt.Errorf("Session %s not found", a.SessionID)
	}
	if !isTerminal(metadata) {
		return nil, fmt.Errorf("Session %s is not a terminal session", metadata.ID)
	}
	if b.jean != metadata.Backend {
		return nil, fmt.Errorf("Backend %s does not match session %s", a.Backend, metadata.ID)
	}

	wt := newWorktree(a.WorktreePath)
	known, err := sessionIDs(b, wt)
	if err != nil {
		return nil, err
	}
	if !trackers.claim(a.SessionID) {
		return nil, nil
	}
	go func() {
		defer trackers.release(a.SessionID)
		pollForNewSession(rt, wt, a.SessionID, a.Backend, b, known)
	}()
	return nil, nil
}

// pollDelay is the wait after each tracking attempt: every second for 90
// attempts, then every 10 seconds (about 30 minutes in all).
var pollDelay = func(attempt int) time.Duration {
	if attempt < fastTrackAttempts {
		return time.Second
	}
	return 10 * time.Second
}

func pollForNewSession(rt *core.Runtime, wt worktree, sessionID, backendName string, b nativeBackend, known []string) {
	for attempt := range maxTrackAttempts {
		if current, err := sessionIDs(b, wt); err == nil {
			switch id, state := findNewSession(known, current); state {
			case newFound:
				if err := persistNativeID(rt, sessionID, backendName, id); err != nil {
					log.Printf("Failed to bind Jean terminal session %s: %v", sessionID, err)
				} else {
					log.Printf("Bound Jean terminal session %s to %s session %s", sessionID, backendName, id)
				}
				return
			case newAmbiguous:
				log.Printf("Refusing to guess native %s session for Jean session %s: multiple new sessions appeared", backendName, sessionID)
				return
			}
		}
		time.Sleep(pollDelay(attempt))
	}
}

type newSessionState int

const (
	newPending newSessionState = iota
	newFound
	newAmbiguous
)

// findNewSession returns the one id in current that is not in known.
func findNewSession(known, current []string) (string, newSessionState) {
	var fresh []string
	for _, id := range current {
		if !slices.Contains(known, id) && !slices.Contains(fresh, id) {
			fresh = append(fresh, id)
		}
	}
	switch len(fresh) {
	case 0:
		return "", newPending
	case 1:
		return fresh[0], newFound
	default:
		return "", newAmbiguous
	}
}

// persistNativeID stores the CLI's own session id on a Jean terminal
// session, so the terminal resumes that conversation.
func persistNativeID(rt *core.Runtime, sessionID, backendName, nativeID string) error {
	var bindErr error
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		if !isTerminal(m) {
			bindErr = fmt.Errorf("Session %s is not a terminal session", sessionID)
			return
		}
		b, ok := backends[backendName]
		if !ok || b.resumeID == nil || b.jean != m.Backend {
			bindErr = fmt.Errorf("Backend %s does not match session %s", backendName, sessionID)
			return
		}
		*b.resumeID(m) = &nativeID
	})
	if err != nil {
		return err
	}
	if bindErr != nil {
		return bindErr
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

func isTerminal(m *model.SessionMetadata) bool {
	return m.PrimarySurface != nil && *m.PrimarySurface == "terminal"
}

// isSessionFileName rejects session ids that would leave the sessions data
// directory once store joins them into a path. Jean session ids are UUIDs;
// Rust has no such check.
func isSessionFileName(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}

// sessionIDs lists the ids tracking diffs, sorted and without duplicates.
func sessionIDs(b nativeBackend, wt worktree) ([]string, error) {
	home, ok := homeDir()
	if !ok {
		return nil, nil
	}
	ids, err := b.trackIDs(home, wt)
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

type trackerSet struct {
	mu     sync.Mutex
	active map[string]bool
}

var trackers = trackerSet{active: map[string]bool{}}

// claim reports whether no tracker runs for the session yet, and marks one.
func (t *trackerSet) claim(sessionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active[sessionID] {
		return false
	}
	t.active[sessionID] = true
	return true
}

func (t *trackerSet) release(sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.active, sessionID)
}

type cacheKey struct {
	backend  string
	worktree string
}

type cacheEntry struct {
	expires  time.Time
	sessions []Session
}

var cache = struct {
	sync.Mutex
	entries map[cacheKey]cacheEntry
}{entries: map[cacheKey]cacheEntry{}}

// cachedSessions keeps each backend and worktree listing for cacheTTL, so the
// picker can search as the user types without rescanning the home directory.
func cachedSessions(wt worktree, backendName string) ([]Session, error) {
	key := cacheKey{backend: backendName, worktree: wt.key}
	now := time.Now()
	cache.Lock()
	entry, ok := cache.entries[key]
	cache.Unlock()
	if ok && entry.expires.After(now) {
		return entry.sessions, nil
	}

	b, ok := backends[backendName]
	if !ok {
		return nil, fmt.Errorf("Unsupported native CLI history backend: %s", backendName)
	}
	var sessions []Session
	if home, ok := homeDir(); ok {
		var err error
		if sessions, err = b.list(home, wt); err != nil {
			return nil, err
		}
	}

	cache.Lock()
	defer cache.Unlock()
	// Expired entries go, so clients sending many paths cannot grow the map
	// without bound (Rust never evicts).
	for k, e := range cache.entries {
		if !e.expires.After(now) {
			delete(cache.entries, k)
		}
	}
	cache.entries[key] = cacheEntry{expires: now.Add(cacheTTL), sessions: sessions}
	return sessions, nil
}

func filterSessions(sessions []Session, query string, limit int) []Session {
	out := make([]Session, 0, min(len(sessions), limit))
	for _, s := range sessions {
		if len(out) == limit {
			break
		}
		if matchesQuery(s, query) {
			out = append(out, s)
		}
	}
	return out
}

// matchesQuery is a substring match on every field; query is already
// trimmed and lowercased, and "" matches everything.
func matchesQuery(s Session, query string) bool {
	if query == "" {
		return true
	}
	haystack := strings.Join([]string{
		s.Backend, s.ID, s.Title, s.Cwd, s.SourcePath, strings.Join(s.ResumeArgs, " "),
	}, " ")
	return strings.Contains(strings.ToLower(haystack), query)
}
