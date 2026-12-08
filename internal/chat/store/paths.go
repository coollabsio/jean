package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/coollabsio/jean/internal/core"
)

// Locks: one mutex per worktree index and per
// session metadata file, never removed. Lock order: index, then metadata,
// then pastedFilesMu.
var (
	locksMu       sync.Mutex
	indexLocks    = map[string]*sync.Mutex{}
	metadataLocks = map[string]*sync.Mutex{}

	// pastedFilesMu serializes metadata attachment references with session
	// attachment deletion (PASTED_FILES_LOCK).
	pastedFilesMu sync.Mutex
	// savedContextsMu guards session-context-metadata.json (SAVED_CONTEXTS_LOCK).
	savedContextsMu sync.Mutex
)

func lockFor(locks map[string]*sync.Mutex, id string) *sync.Mutex {
	locksMu.Lock()
	defer locksMu.Unlock()
	m, ok := locks[id]
	if !ok {
		m = &sync.Mutex{}
		locks[id] = m
	}
	return m
}

func indexLock(worktreeID string) *sync.Mutex   { return lockFor(indexLocks, worktreeID) }
func metadataLock(sessionID string) *sync.Mutex { return lockFor(metadataLocks, sessionID) }

// SanitizeFilename keeps alphanumerics (Unicode), '-' and '_', and replaces
// every other character with '-'.
func SanitizeFilename(name string) string {
	out := make([]rune, 0, len(name))
	for _, c := range name {
		// Alphanumeric: a Unicode letter, number, or other alphabetic rune.
		if unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.Is(unicode.Other_Alphabetic, c) || c == '-' || c == '_' {
			out = append(out, c)
		} else {
			out = append(out, '-')
		}
	}
	return string(out)
}

func ensureDir(path, what string) (string, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create %s directory: %v", what, err)
	}
	return path, nil
}

// SessionsDir is <data>/sessions, created if missing.
func SessionsDir(rt *core.Runtime) (string, error) {
	return ensureDir(filepath.Join(rt.DataDir, "sessions"), "sessions")
}

// IndexDir is <data>/sessions/index, created if missing.
func IndexDir(rt *core.Runtime) (string, error) {
	dir, err := SessionsDir(rt)
	if err != nil {
		return "", err
	}
	return ensureDir(filepath.Join(dir, "index"), "index")
}

// DataDir is <data>/sessions/data, created if missing.
func DataDir(rt *core.Runtime) (string, error) {
	dir, err := SessionsDir(rt)
	if err != nil {
		return "", err
	}
	return ensureDir(filepath.Join(dir, "data"), "data")
}

// IndexPath is sessions/index/{worktree_id}.json.
func IndexPath(rt *core.Runtime, worktreeID string) (string, error) {
	dir, err := IndexDir(rt)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, SanitizeFilename(worktreeID)+".json"), nil
}

// CheckSessionID rejects a session id that is not one plain path component.
// Session ids come from WebSocket clients and become directory names;
// unchecked, "../x" or an absolute id would reach outside the data dir
// (and clear_session_history would delete it).
// Jean's ids are UUIDs, so no real id is refused.
func CheckSessionID(sessionID string) error {
	if sessionID == "" || sessionID == "." || sessionID == ".." ||
		strings.ContainsAny(sessionID, "/\\\x00") || filepath.IsAbs(sessionID) || filepath.VolumeName(sessionID) != "" {
		return fmt.Errorf("Invalid session id: %s", sessionID)
	}
	return nil
}

// SessionDir is sessions/data/{session_id}, created if missing. The id must
// pass CheckSessionID.
func SessionDir(rt *core.Runtime, sessionID string) (string, error) {
	if err := CheckSessionID(sessionID); err != nil {
		return "", err
	}
	dir, err := DataDir(rt)
	if err != nil {
		return "", err
	}
	return ensureDir(filepath.Join(dir, sessionID), "session")
}

// MetadataPath is sessions/data/{session_id}/metadata.json.
func MetadataPath(rt *core.Runtime, sessionID string) (string, error) {
	dir, err := SessionDir(rt, sessionID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "metadata.json"), nil
}

// BaseIndexPath is sessions/index/base-{project_id}.json, the index an older
// Jean preserved when it closed a base session.
func BaseIndexPath(rt *core.Runtime, projectID string) (string, error) {
	dir, err := IndexDir(rt)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "base-"+SanitizeFilename(projectID)+".json"), nil
}

// ImagesDir is <data>/pasted-images, created if missing.
func ImagesDir(rt *core.Runtime) (string, error) {
	return ensureDir(filepath.Join(rt.DataDir, "pasted-images"), "images")
}

// PastesDir is <data>/pasted-texts, created if missing.
func PastesDir(rt *core.Runtime) (string, error) {
	return ensureDir(filepath.Join(rt.DataDir, "pasted-texts"), "pastes")
}

// SavedContextsDir is <data>/session-context, created if missing.
func SavedContextsDir(rt *core.Runtime) (string, error) {
	return ensureDir(filepath.Join(rt.DataDir, "session-context"), "session-context")
}

// SavedContextsMetadataPath is session-context/session-context-metadata.json.
func SavedContextsMetadataPath(rt *core.Runtime) (string, error) {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "session-context-metadata.json"), nil
}
