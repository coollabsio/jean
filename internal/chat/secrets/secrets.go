package secrets

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	day            = 24 * time.Hour
	maxSecretBytes = 16 * 1024
	// daySuffix marks the files the sweep deletes after 24 hours.
	daySuffix    = "-24h"
	metaExt      = ".json"
	partialExt   = ".partial"
	projectOwner = "project:"
)

// Retention is how long a secret is kept: "forever" (until forgotten) or
// "day" (24 hours).
type Retention string

const (
	RetentionForever Retention = "forever"
	RetentionDay     Retention = "day"
)

// UnmarshalJSON accepts only the two serde variants.
func (r *Retention) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch Retention(s) {
	case RetentionForever, RetentionDay:
		*r = Retention(s)
		return nil
	}
	return fmt.Errorf("unknown variant `%s`, expected `forever` or `day`", s)
}

// SavedSecret is the file of a saved secret. It is the only shape that
// carries the path, and nothing carries the value.
type SavedSecret struct {
	Path      string    `json:"path"`
	Retention Retention `json:"retention"`
}

// SecretEntry is the metadata of a saved secret: never its value or path.
type SecretEntry struct {
	// ID is the file stem, the id for delete_secret.
	ID         string `json:"id"`
	Label      string `json:"label"`
	SessionID  string `json:"sessionId"`
	ToolCallID string `json:"toolCallId"`
	// OwnerID is "project:<id>"; empty for secrets saved before scope.
	OwnerID string `json:"ownerId"`
	// OwnerName is the project name, refreshed when listed.
	OwnerName string    `json:"ownerName"`
	Retention Retention `json:"retention"`
	// SavedAt is unix seconds.
	SavedAt uint64 `json:"savedAt"`
}

// entryFile decodes a <stem>.json file like serde: label, sessionId,
// toolCallId, retention and savedAt are required; projectId and projectName
// are the pre-scope aliases of ownerId and ownerName.
type entryFile struct {
	Label       *string    `json:"label"`
	SessionID   *string    `json:"sessionId"`
	ToolCallID  *string    `json:"toolCallId"`
	OwnerID     *string    `json:"ownerId"`
	ProjectID   *string    `json:"projectId"`
	OwnerName   *string    `json:"ownerName"`
	ProjectName *string    `json:"projectName"`
	Retention   *Retention `json:"retention"`
	SavedAt     *uint64    `json:"savedAt"`
}

// fileMu serializes writes and deletes in this process. Rust has none: two
// concurrent saves of one card could delete each other's .partial file and
// rename a half-written one into place.
var fileMu sync.Mutex

// Dir is <app_data>/secrets.
func Dir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, "secrets") }

// namespaceOID is uuid::Uuid::NAMESPACE_OID.
var namespaceOID = [16]byte{0x6b, 0xa7, 0xb8, 0x12, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}

// fileStem is the stable file stem of one request_secret call: the simple
// (32 lowercase hex) form of UUIDv5(NAMESPACE_OID, session "\0" tool call).
// It is always 32 hex characters, whatever the ids hold.
func fileStem(sessionID, toolCallID string) string {
	h := sha1.New()
	h.Write(namespaceOID[:])
	h.Write([]byte(sessionID + "\x00" + toolCallID))
	sum := h.Sum(nil)[:16]
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	return hex.EncodeToString(sum)
}

// validID reports whether id has the shape of a file stem (Rust: 32 ASCII
// hex digits), so it can never name a path outside the secrets dir.
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range []byte(id) {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

func filePath(dir, stem string, retention Retention) string {
	if retention == RetentionDay {
		return filepath.Join(dir, stem+daySuffix)
	}
	return filepath.Join(dir, stem)
}

func metaPath(dir, stem string) string { return filepath.Join(dir, stem+metaExt) }

func findSaved(dir, stem string) *SavedSecret {
	for _, retention := range []Retention{RetentionForever, RetentionDay} {
		if path := filePath(dir, stem, retention); platform.IsFile(path) {
			return &SavedSecret{Path: path, Retention: retention}
		}
	}
	return nil
}

// sessionOwner is the owner (id, name) of a session: its worktree's project.
func sessionOwner(rt *core.Runtime, sessionID string) (string, string, error) {
	metadata, err := store.LoadMCPSessionMetadata(rt, sessionID)
	if err != nil {
		return "", "", err
	}
	if metadata == nil {
		return "", "", fmt.Errorf("Unknown session: %s", sessionID)
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return "", "", err
	}
	var project *projects.Project
	if worktree := data.FindWorktree(metadata.WorktreeID); worktree != nil {
		project = data.FindProject(worktree.ProjectID)
	}
	if project == nil {
		return "", "", errors.New("The session has no project")
	}
	return projectOwner + project.ID, project.Name, nil
}

// SaveSecretRequest saves the secret of a request_secret card and returns its
// file path. Rust: save_secret_request.
func SaveSecretRequest(rt *core.Runtime, sessionID, toolCallID, label, secret string, retention Retention) (SavedSecret, error) {
	ownerID, ownerName, err := sessionOwner(rt, sessionID)
	if err != nil {
		return SavedSecret{}, err
	}
	dir := Dir(rt)
	fileMu.Lock()
	defer fileMu.Unlock()
	sweepExpired(dir)
	stem := fileStem(sessionID, toolCallID)
	saved, err := writeSecretFile(dir, stem, secret, retention)
	if err != nil {
		return SavedSecret{}, err
	}
	entry := SecretEntry{
		ID:         stem,
		Label:      truncateChars(strings.TrimSpace(label), 80),
		SessionID:  sessionID,
		ToolCallID: toolCallID,
		OwnerID:    ownerID,
		OwnerName:  ownerName,
		Retention:  retention,
		SavedAt:    uint64(max(time.Now().Unix(), 0)),
	}
	if err := writeMeta(dir, stem, &entry); err != nil {
		_ = forget(dir, stem)
		return SavedSecret{}, err
	}
	return saved, nil
}

func truncateChars(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// ListSecrets lists saved secrets, newest first: labels and ids, never
// values or paths. Only the session owner's secrets unless allOwners.
// Rust: list_secrets.
func ListSecrets(rt *core.Runtime, sessionID string, allOwners bool) ([]SecretEntry, error) {
	dir := Dir(rt)
	fileMu.Lock()
	sweepExpired(dir)
	entries := listEntries(dir)
	fileMu.Unlock()
	if !allOwners {
		ownerID, _, err := sessionOwner(rt, sessionID)
		if err != nil {
			return nil, err
		}
		kept := entries[:0]
		for _, e := range entries {
			if e.OwnerID == ownerID {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	if data, err := projects.LoadProjectsData(rt); err == nil {
		for i := range entries {
			id, ok := strings.CutPrefix(entries[i].OwnerID, projectOwner)
			if !ok {
				continue
			}
			if project := data.FindProject(id); project != nil {
				entries[i].OwnerName = project.Name
			}
		}
	}
	return entries, nil
}

// GetSecret is the saved secret of the session owner with this label (newest
// wins); the Jean MCP get_secret tool. Rust: get_secret.
func GetSecret(rt *core.Runtime, sessionID, label string) (SavedSecret, error) {
	ownerID, _, err := sessionOwner(rt, sessionID)
	if err != nil {
		return SavedSecret{}, err
	}
	dir := Dir(rt)
	fileMu.Lock()
	defer fileMu.Unlock()
	sweepExpired(dir)
	return findByLabel(dir, ownerID, label)
}

func findByLabel(dir, ownerID, label string) (SavedSecret, error) {
	var labels []string
	var match *SecretEntry
	wanted := strings.ToLower(strings.TrimSpace(label))
	for _, e := range listEntries(dir) {
		if e.OwnerID != ownerID {
			continue
		}
		labels = append(labels, e.Label)
		if match == nil && strings.ToLower(strings.TrimSpace(e.Label)) == wanted {
			match = &e
		}
	}
	if match != nil {
		if saved := findSaved(dir, match.ID); saved != nil {
			return *saved, nil
		}
	}
	if len(labels) == 0 {
		return SavedSecret{}, errors.New("No saved secrets in this project. Ask the user with request_secret.")
	}
	return SavedSecret{}, fmt.Errorf("No saved secret with that label in this project. Saved labels: %s. Or ask the user with request_secret.", strings.Join(labels, ", "))
}

// DeleteSecret deletes a saved secret by its list_secrets id. Rust:
// delete_secret.
func DeleteSecret(rt *core.Runtime, id string) error {
	if !validID(id) {
		return errors.New("Invalid secret id")
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	return forget(Dir(rt), id)
}

// SecretRequestStatus is the saved secret of a request_secret card, or nil
// when its file is gone. Rust: secret_request_status.
func SecretRequestStatus(rt *core.Runtime, sessionID, toolCallID string) *SavedSecret {
	return findSaved(Dir(rt), fileStem(sessionID, toolCallID))
}

// ForgetSecretRequest deletes the saved secret of a request_secret card; a
// no-op when it is gone. Rust: forget_secret_request.
func ForgetSecretRequest(rt *core.Runtime, sessionID, toolCallID string) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	return forget(Dir(rt), fileStem(sessionID, toolCallID))
}

// SweepExpiredSecrets deletes expired 24-hour secrets. Runs at startup,
// hourly, and on save. Rust: sweep_expired_secrets.
func SweepExpiredSecrets(rt *core.Runtime) {
	fileMu.Lock()
	defer fileMu.Unlock()
	sweepExpired(Dir(rt))
}

// ioErr drops the path from a Go file error, as Rust's io::Error shows none.
func ioErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

func writeSecretFile(dir, stem, secret string, retention Retention) (SavedSecret, error) {
	value := strings.TrimSpace(secret)
	if value == "" {
		return SavedSecret{}, errors.New("The secret is empty")
	}
	if len(value) > maxSecretBytes {
		return SavedSecret{}, fmt.Errorf("The secret is too long (max %d bytes)", maxSecretBytes)
	}
	if findSaved(dir, stem) != nil {
		return SavedSecret{}, errors.New("This secret is already saved. Forget it first.")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SavedSecret{}, fmt.Errorf("Failed to create secrets dir: %v", ioErr(err))
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return SavedSecret{}, fmt.Errorf("Failed to secure secrets dir: %v", ioErr(err))
		}
	}

	path := filePath(dir, stem, retention)
	partial := filepath.Join(dir, stem+partialExt)
	_ = os.Remove(partial)
	// O_EXCL never follows or replaces an existing path.
	err := func() error {
		f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, werr := f.WriteString(value)
		if werr == nil {
			werr = f.Sync()
		}
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
		return os.Rename(partial, path)
	}()
	if err != nil {
		_ = os.Remove(partial)
		return SavedSecret{}, fmt.Errorf("Failed to save the secret: %v", ioErr(err))
	}
	return SavedSecret{Path: path, Retention: retention}, nil
}

func writeMeta(dir, stem string, entry *SecretEntry) error {
	data, err := model.MarshalCompact(entry)
	if err != nil {
		return fmt.Errorf("Failed to encode secret info: %v", err)
	}
	f, err := os.OpenFile(metaPath(dir, stem), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err == nil {
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return fmt.Errorf("Failed to save secret info: %v", ioErr(err))
	}
	return nil
}

func listEntries(dir string) []SecretEntry {
	files, err := os.ReadDir(dir)
	if err != nil {
		return []SecretEntry{}
	}
	entries := []SecretEntry{}
	for _, file := range files {
		stem, ok := strings.CutSuffix(file.Name(), metaExt)
		if !ok {
			continue
		}
		path := filepath.Join(dir, file.Name())
		if findSaved(dir, stem) == nil {
			// The value is gone (sweep or a failed save): drop its info.
			_ = os.Remove(path)
			continue
		}
		if entry, ok := readEntry(path, stem); ok {
			entries = append(entries, entry)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].SavedAt > entries[j].SavedAt })
	return entries
}

func readEntry(path, stem string) (SecretEntry, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SecretEntry{}, false
	}
	var f entryFile
	if json.Unmarshal(data, &f) != nil || f.Label == nil || f.SessionID == nil || f.ToolCallID == nil || f.Retention == nil || f.SavedAt == nil {
		return SecretEntry{}, false
	}
	entry := SecretEntry{
		ID:         stem,
		Label:      *f.Label,
		SessionID:  *f.SessionID,
		ToolCallID: *f.ToolCallID,
		OwnerID:    firstOf(f.OwnerID, f.ProjectID),
		OwnerName:  firstOf(f.OwnerName, f.ProjectName),
		Retention:  *f.Retention,
		SavedAt:    *f.SavedAt,
	}
	// Info files from before owner scope hold a bare project id.
	if entry.OwnerID != "" && !strings.Contains(entry.OwnerID, ":") {
		entry.OwnerID = projectOwner + entry.OwnerID
	}
	return entry, true
}

func firstOf(a, b *string) string {
	if a != nil {
		return *a
	}
	if b != nil {
		return *b
	}
	return ""
}

func forget(dir, stem string) error {
	for _, path := range []string{filePath(dir, stem, RetentionForever), filePath(dir, stem, RetentionDay), metaPath(dir, stem)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("Failed to delete the secret: %v", ioErr(err))
		}
	}
	return nil
}

// sweepExpired deletes 24-hour secrets and leftover .partial files older
// than a day.
func sweepExpired(dir string) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, file := range files {
		name := file.Name()
		if !strings.HasSuffix(name, daySuffix) && !strings.HasSuffix(name, partialExt) {
			continue
		}
		info, err := file.Info()
		if err != nil || time.Since(info.ModTime()) <= day {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			log.Printf("Failed to delete expired secret file: %v", ioErr(err))
		}
		if stem, ok := strings.CutSuffix(name, daySuffix); ok {
			_ = os.Remove(metaPath(dir, stem))
		}
	}
}
