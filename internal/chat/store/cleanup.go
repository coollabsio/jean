package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// DeleteSessionData deletes a session's data directory and the pasted
// images and texts only it references. Pasted files outside the app's
// pasted-images and pasted-texts folders are never touched.
func DeleteSessionData(rt *core.Runtime, sessionID string) error {
	return removeSessionData(rt, sessionID, false)
}

// ClearSessionHistory keeps the session's screenshot files until permanent deletion.
func ClearSessionHistory(rt *core.Runtime, sessionID string) error {
	return removeSessionData(rt, sessionID, true)
}

func removeSessionData(rt *core.Runtime, sessionID string, keepScreenshots bool) error {
	if err := CheckSessionID(sessionID); err != nil {
		return err
	}
	lock := metadataLock(sessionID)
	lock.Lock()
	defer lock.Unlock()
	pastedFilesMu.Lock()
	defer pastedFilesMu.Unlock()

	metadata, err := loadMetadataLocked(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata != nil {
		if err := deleteSessionPastedFiles(rt, metadata); err != nil {
			return err
		}
	}

	dataDir, err := DataDir(rt)
	if err != nil {
		return err
	}
	sessionDir := filepath.Join(dataDir, sessionID)
	var removeErr error
	if keepScreenshots {
		root, err := os.OpenRoot(dataDir)
		if err != nil {
			return err
		}
		defer root.Close()
		entries, err := fs.ReadDir(root.FS(), sessionID)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == "screenshots" && entry.IsDir() {
				continue
			}
			if err := root.RemoveAll(filepath.Join(sessionID, entry.Name())); err != nil {
				removeErr = err
				break
			}
		}
	} else if platform.Exists(sessionDir) {
		if err := os.RemoveAll(sessionDir); err != nil {
			removeErr = fmt.Errorf("Failed to delete session directory: %v", err)
		}
	}
	// A failed removal may still have deleted the metadata file.
	if !platform.Exists(filepath.Join(sessionDir, "metadata.json")) {
		RunStateIndexFor(rt).forget(sessionID)
	}
	return removeErr
}

func deleteSessionPastedFiles(rt *core.Runtime, metadata *model.SessionMetadata) error {
	ids, err := ListAllSessionIDs(rt)
	if err != nil {
		return err
	}
	var others []*model.SessionMetadata
	for _, id := range ids {
		if id == metadata.ID {
			continue
		}
		other, err := loadMetadataLocked(rt, id)
		if err != nil {
			return err
		}
		if other != nil {
			others = append(others, other)
		}
	}

	allowed := []string{
		filepath.Join(rt.DataDir, "pasted-images"),
		filepath.Join(rt.DataDir, "pasted-texts"),
	}
	var failures []string
	for _, path := range sessionPastedPathsSafeToDelete(metadata, others) {
		parent := filepath.Dir(path)
		if parent != filepath.Clean(allowed[0]) && parent != filepath.Clean(allowed[1]) {
			log.Printf("Skipping pasted file outside app data: %s", path)
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Sprintf("%s: %v", path, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("Failed to delete session pasted files: %s", strings.Join(failures, ", "))
	}
	return nil
}

// collectSessionPastedPaths lists the pasted files a session references: in
// every run's prompt (cancelled ones included) and in queued messages.
func collectSessionPastedPaths(metadata *model.SessionMetadata) []string {
	var paths []string
	for i := range metadata.Runs {
		paths = append(paths, ExtractImagePaths(metadata.Runs[i].UserMessage)...)
		paths = append(paths, ExtractTextFilePaths(metadata.Runs[i].UserMessage)...)
	}
	for _, queued := range metadata.QueuedMessages {
		message, _ := queued.Any().(map[string]any)
		for _, key := range []string{"pendingImages", "pendingTextFiles"} {
			attachments, _ := message[key].([]any)
			for _, a := range attachments {
				if path, ok := jsonStr(a, "path"); ok {
					paths = append(paths, path)
				}
			}
		}
	}
	sort.Strings(paths)
	out := paths[:0]
	for i, p := range paths {
		if i == 0 || p != paths[i-1] {
			out = append(out, p)
		}
	}
	return out
}

func sessionPastedPathsSafeToDelete(metadata *model.SessionMetadata, others []*model.SessionMetadata) []string {
	referenced := map[string]bool{}
	for _, other := range others {
		for _, p := range collectSessionPastedPaths(other) {
			referenced[p] = true
		}
	}
	var out []string
	for _, p := range collectSessionPastedPaths(metadata) {
		if !referenced[p] {
			out = append(out, p)
		}
	}
	return out
}

// pathExtension and pathStem split a file name at its last dot: a leading
// dot alone does not start an extension.
func pathExtension(name string) (string, bool) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return "", false
	}
	return name[i+1:], true
}

func pathStem(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}

func isJSONFile(name string) bool {
	ext, ok := pathExtension(name)
	return ok && ext == "json"
}

// FindSessionWorktreeID finds a session's worktree in the index files. New
// sessions have no metadata until their first run, so callers that only have
// a session ID (Jean MCP) use this as a fallback.
func FindSessionWorktreeID(rt *core.Runtime, sessionID string) (*string, error) {
	dir, err := IndexDir(rt)
	if err != nil {
		return nil, err
	}
	return findSessionWorktreeIDInDir(dir, sessionID)
}

func findSessionWorktreeIDInDir(indexDir, sessionID string) (*string, error) {
	entries, err := os.ReadDir(indexDir)
	if err != nil {
		return nil, fmt.Errorf("Failed to read session index directory: %v", err)
	}
	for _, e := range entries {
		if !isJSONFile(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(indexDir, e.Name()))
		if err != nil || !utf8.Valid(data) || !strings.Contains(string(data), sessionID) {
			continue // the substring test is a cheap filter before parsing
		}
		index, err := decodeJSONValue(data)
		if err != nil {
			continue
		}
		sessions, _ := jsonField(index, "sessions").([]any)
		for _, s := range sessions {
			if id, ok := jsonStr(s, "id"); ok && id == sessionID {
				if wt, ok := jsonStr(index, "worktree_id"); ok {
					return &wt, nil
				}
				return nil, nil
			}
		}
	}
	return nil, nil
}

// A partial index scan cannot prove a session is orphaned. Skip cleanup
// until every index can be read.
func referencedSessionIDs(rt *core.Runtime) (map[string]bool, error) {
	dir, err := IndexDir(rt)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !isJSONFile(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var index model.WorktreeIndex
		if !utf8.Valid(data) || json.Unmarshal(data, &index) != nil || index.WorktreeID == "" {
			return nil, fmt.Errorf("invalid session index %q", e.Name())
		}
		for _, s := range index.Sessions {
			ids[s.ID] = true
		}
	}
	return ids, nil
}

// CleanupOrphanedSessionData deletes session data directories no index file
// references and returns how many it deleted.
func CleanupOrphanedSessionData(rt *core.Runtime) (uint32, error) {
	referenced, err := referencedSessionIDs(rt)
	if err != nil {
		return 0, err
	}
	onDisk, err := ListAllSessionIDs(rt)
	if err != nil {
		return 0, err
	}
	var deleted uint32
	for _, id := range onDisk {
		if referenced[id] {
			continue
		}
		if err := DeleteSessionData(rt, id); err != nil {
			log.Printf("Failed to delete orphaned session data %s: %v", id, err)
		} else {
			deleted++
		}
	}
	return deleted, nil
}

// CleanupOrphanedSessionIndexes deletes index files that belong to no known
// worktree and are no preserved base index of a known project.
func CleanupOrphanedSessionIndexes(rt *core.Runtime) (uint32, error) {
	dir, err := IndexDir(rt)
	if err != nil {
		return 0, err
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return 0, err
	}
	valid := map[string]bool{}
	for _, w := range data.Worktrees {
		valid[SanitizeFilename(w.ID)] = true
	}
	for _, p := range data.Projects {
		valid["base-"+SanitizeFilename(p.ID)] = true
	}
	return cleanupOrphanedSessionIndexesInDir(dir, valid)
}

func cleanupOrphanedSessionIndexesInDir(indexDir string, validStems map[string]bool) (uint32, error) {
	if !platform.Exists(indexDir) {
		return 0, nil
	}
	entries, err := os.ReadDir(indexDir)
	if err != nil {
		return 0, fmt.Errorf("Failed to read session index directory: %v", err)
	}
	var deleted uint32
	for _, e := range entries {
		path := filepath.Join(indexDir, e.Name())
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || !isJSONFile(e.Name()) {
			continue
		}
		stem := pathStem(e.Name())
		if !utf8.ValidString(stem) || validStems[stem] {
			continue
		}
		if err := os.Remove(path); err != nil {
			log.Printf("Failed to delete orphaned session index %q: %v", path, err)
		} else {
			deleted++
		}
	}
	return deleted, nil
}

// CleanupCombinedContextFiles deletes a session's combined-context files.
// Best effort: failures are logged.
func CleanupCombinedContextFiles(rt *core.Runtime, sessionID string) {
	if CheckSessionID(sessionID) != nil {
		return
	}
	dir := filepath.Join(rt.DataDir, "combined-contexts")
	for _, suffix := range []string{"combined.md", "codex-combined.md"} {
		path := filepath.Join(dir, sessionID+"-"+suffix)
		if platform.Exists(path) {
			if err := os.Remove(path); err != nil {
				log.Printf("Failed to delete combined-context file %s: %v", path, err)
			}
		}
	}
}

// CleanupOrphanedCombinedContexts deletes combined-context files
// ({id}-combined.md, {id}-codex-combined.md) whose session no index file
// references, and returns how many it deleted.
func CleanupOrphanedCombinedContexts(rt *core.Runtime) (uint32, error) {
	referenced, err := referencedSessionIDs(rt)
	if err != nil {
		return 0, err
	}
	dir := filepath.Join(rt.DataDir, "combined-contexts")
	if !platform.Exists(dir) {
		return 0, nil
	}
	var deleted uint32
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if !utf8.ValidString(name) {
			continue
		}
		// -codex-combined.md first: it also ends in -combined.md.
		id, ok := strings.CutSuffix(name, "-codex-combined.md")
		if !ok {
			id, ok = strings.CutSuffix(name, "-combined.md")
		}
		if !ok || referenced[id] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			log.Printf("Failed to delete orphaned combined-context file %s: %v", name, err)
		} else {
			deleted++
		}
	}
	return deleted, nil
}

// LoadSavedContextsMetadata reads session-context-metadata.json; a missing
// or corrupt file reads as empty.
func LoadSavedContextsMetadata(rt *core.Runtime) model.SavedContextsMetadata {
	var metadata model.SavedContextsMetadata
	path, err := SavedContextsMetadataPath(rt)
	if err != nil {
		return metadata
	}
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) {
		return metadata
	}
	if json.Unmarshal(data, &metadata) != nil {
		return model.SavedContextsMetadata{}
	}
	return metadata
}

// SaveSavedContextsMetadata writes session-context-metadata.json atomically
// under its lock.
func SaveSavedContextsMetadata(rt *core.Runtime, metadata *model.SavedContextsMetadata) error {
	savedContextsMu.Lock()
	defer savedContextsMu.Unlock()
	path, err := SavedContextsMetadataPath(rt)
	if err != nil {
		return err
	}
	data, err := model.MarshalPretty(metadata)
	if err != nil {
		return fmt.Errorf("Failed to serialize metadata: %v", err)
	}
	if err := platform.WriteFileAtomically(path, data); err != nil {
		return fmt.Errorf("Failed to save metadata file: %v", err)
	}
	return nil
}
