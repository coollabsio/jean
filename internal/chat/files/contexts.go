package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const savedContextsMetadataFile = "session-context-metadata.json"

// metadataMu serializes writers of session-context-metadata.json.
// Commands here also hold it across their
// read-modify-write so two renames cannot drop each other's change.
var metadataMu sync.Mutex

// LoadSavedContextsMetadata reads session-context-metadata.json. A missing
// or corrupt file reads as empty.
func LoadSavedContextsMetadata(rt *core.Runtime) model.SavedContextsMetadata {
	empty := model.SavedContextsMetadata{Names: map[string]string{}, Sessions: map[string]string{}}
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return empty
	}
	data, err := os.ReadFile(filepath.Join(dir, savedContextsMetadataFile))
	if err != nil {
		return empty
	}
	var m model.SavedContextsMetadata
	if json.Unmarshal(data, &m) != nil {
		return empty
	}
	return m
}

// SaveSavedContextsMetadata writes session-context-metadata.json atomically.
func SaveSavedContextsMetadata(rt *core.Runtime, m *model.SavedContextsMetadata) error {
	metadataMu.Lock()
	defer metadataMu.Unlock()
	return saveMetadataLocked(rt, m)
}

func saveMetadataLocked(rt *core.Runtime, m *model.SavedContextsMetadata) error {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return err
	}
	data, err := model.MarshalPretty(m)
	if err != nil {
		return fmt.Errorf("Failed to serialize metadata: %w", err)
	}
	if err := platform.WriteFileAtomically(filepath.Join(dir, savedContextsMetadataFile), data); err != nil {
		return fmt.Errorf("Failed to save metadata file: %w", err)
	}
	return nil
}

// updateMetadata loads, changes and saves the metadata under one lock. fn
// reports whether it changed anything; unchanged metadata is not rewritten.
func updateMetadata(rt *core.Runtime, fn func(*model.SavedContextsMetadata) bool) error {
	metadataMu.Lock()
	defer metadataMu.Unlock()
	m := LoadSavedContextsMetadata(rt)
	if !fn(&m) {
		return nil
	}
	return saveMetadataLocked(rt, &m)
}

// sanitizeForFilename keeps Unicode alphanumerics and hyphens (ASCII
// lowercased), turns everything else into "-" and collapses dash runs.
func sanitizeForFilename(s string) string {
	mapped := strings.Map(func(r rune) rune {
		if isAlphanumericChar(r) || r == '-' {
			if r < utf8.RuneSelf {
				return unicode.ToLower(r)
			}
			return r
		}
		return '-'
	}, s)
	return strings.Join(strings.FieldsFunc(mapped, func(r rune) bool { return r == '-' }), "-")
}

// isAlphanumericChar reports a Unicode letter, number, or other alphabetic
// rune.
func isAlphanumericChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}

// parseContextFilename turns "{project}-{timestamp}-{slug}.md" into a
// SavedContext. It skips session-attached copies ("{uuid}-context-{slug}.md")
// and files it cannot stat.
func parseContextFilename(path string) (model.SavedContext, bool) {
	filename, ok := pathFileName(path)
	if !ok || !strings.HasSuffix(filename, ".md") {
		return model.SavedContext{}, false
	}
	if strings.Contains(filename, "-context-") {
		prefix, _, _ := strings.Cut(filename, "-context-")
		if len(prefix) == 36 && strings.Count(prefix, "-") == 4 {
			return model.SavedContext{}, false
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return model.SavedContext{}, false
	}
	fileCreatedAt := uint64(max(info.ModTime().Unix(), 0))
	nameWithoutExt := filename[:len(filename)-3]
	ctx := model.SavedContext{
		ID:          core.NewUUID(),
		Filename:    filename,
		Path:        path,
		ProjectName: "Unknown",
		Slug:        nameWithoutExt,
		Size:        uint64(info.Size()),
		CreatedAt:   fileCreatedAt,
	}
	parts := strings.Split(nameWithoutExt, "-")
	for i, p := range parts {
		if ts, ok := parseU64(p); ok && len(p) == 10 {
			ctx.ProjectName = strings.Join(parts[:i], "-")
			ctx.Slug = strings.Join(parts[i+1:], "-")
			ctx.CreatedAt = ts
			break
		}
	}
	return ctx, true
}

// parseU64 parses a decimal uint64; a leading "+" is accepted.
func parseU64(s string) (uint64, bool) {
	if len(s) > 1 && s[0] == '+' {
		s = s[1:]
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

func listSavedContextsCmd(_ context.Context, rt *core.Runtime, _ struct{}) (*model.SavedContextsResponse, error) {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return nil, err
	}
	metadata := LoadSavedContextsMetadata(rt)
	sessionByFilename := make(map[string]string, len(metadata.Sessions))
	for sessionID, filename := range metadata.Sessions {
		sessionByFilename[filename] = sessionID
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("Failed to read contexts directory: %w", err)
	}
	contexts := []model.SavedContext{}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if pathExtension(path) != "md" {
			continue
		}
		ctx, ok := parseContextFilename(path)
		if !ok {
			continue
		}
		if name, ok := metadata.Names[ctx.Filename]; ok {
			ctx.Name = &name
		}
		if sessionID, ok := sessionByFilename[ctx.Filename]; ok {
			ctx.SourceSessionID = &sessionID
		}
		contexts = append(contexts, ctx)
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].CreatedAt > contexts[j].CreatedAt })
	return &model.SavedContextsResponse{Contexts: contexts}, nil
}

type saveContextFileArgs struct {
	// WorktreePath is used as the project name.
	WorktreePath string `json:"worktreePath"`
	Slug         string `json:"slug"`
	Content      string `json:"content"`
}

// saveContextFileCmd answers null like the dispatch arm; the response it
// builds is dropped there too.
func saveContextFileCmd(_ context.Context, rt *core.Runtime, a saveContextFileArgs) (any, error) {
	if _, err := SaveContextFile(rt, a.WorktreePath, a.Slug, a.Content); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return nil, nil
}

// WriteContextFile keeps legacy summary writes within the reader's limit.
func WriteContextFile(path, content string) error {
	if len(content) > maxPreviewSize {
		return fmt.Errorf("Context file too large (max %d bytes)", maxPreviewSize)
	}
	return platform.WriteFileAtomically(path, []byte(content))
}

// SaveContextFile writes "<project>-<unix>-<slug>.md" under session-context.
func SaveContextFile(rt *core.Runtime, projectName, slug, content string) (*model.SaveContextResponse, error) {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("%s-%d-%s.md", sanitizeForFilename(projectName), core.NowSecs(), sanitizeForFilename(slug))
	path := filepath.Join(dir, filename)
	if err := WriteContextFile(path, content); err != nil {
		return nil, err
	}
	return &model.SaveContextResponse{ID: core.NewUUID(), Filename: filename, Path: path, Size: uint64(len(content))}, nil
}

var errInvalidContextPath = errors.New("Invalid context file path")

// checkInContextsDir resolves symlinks on both sides and requires the file to
// sit inside the session-context directory, comparing whole path components.
func checkInContextsDir(rt *core.Runtime, path string) error {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return err
	}
	dirCanonical, err := canonicalize(dir)
	if err != nil {
		return fmt.Errorf("Failed to canonicalize contexts dir: %w", err)
	}
	fileCanonical, err := canonicalize(path)
	if err != nil {
		return fmt.Errorf("Failed to canonicalize file path: %w", err)
	}
	if !startsWith(fileCanonical, dirCanonical) {
		return errInvalidContextPath
	}
	return nil
}

func readContextFileCmd(_ context.Context, rt *core.Runtime, a pathArgs) (string, error) {
	if err := checkInContextsDir(rt, a.Path); err != nil {
		return "", err
	}
	data, over, err := readCapped(a.Path, maxPreviewSize)
	if err != nil {
		return "", fmt.Errorf("Failed to read context file: %w", err)
	}
	if over > 0 {
		return "", fmt.Errorf("Context file too large (max %d bytes)", maxPreviewSize)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("Failed to read context file: %w", errNotUTF8)
	}
	return string(data), nil
}

func deleteContextFileCmd(_ context.Context, rt *core.Runtime, a pathArgs) (any, error) {
	if err := deleteContextFile(rt, a.Path); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return nil, nil
}

// deleteContextFile removes a saved context and its metadata entries. A
// missing file is not an error.
func deleteContextFile(rt *core.Runtime, path string) error {
	if _, err := SavedContextsDir(rt); err != nil {
		return err
	}
	if !platform.Exists(path) {
		return nil
	}
	if err := checkInContextsDir(rt, path); err != nil {
		return err
	}
	if err := removeFile(path); err != nil {
		return fmt.Errorf("Failed to delete context file: %w", err)
	}
	if filename, ok := pathFileName(path); ok {
		err := updateMetadata(rt, func(m *model.SavedContextsMetadata) bool {
			_, changed := m.Names[filename]
			delete(m.Names, filename)
			for sessionID, mapped := range m.Sessions {
				if mapped == filename {
					delete(m.Sessions, sessionID)
					changed = true
				}
			}
			return changed
		})
		if err != nil {
			log.Printf("Failed to update metadata after delete: %v", err)
		}
	}
	return nil
}

type renameSavedContextArgs struct {
	Filename string `json:"filename"`
	NewName  string `json:"newName"`
}

// renameSavedContextCmd sets or clears the display name. The file keeps its name.
func renameSavedContextCmd(_ context.Context, rt *core.Runtime, a renameSavedContextArgs) (any, error) {
	dir, err := SavedContextsDir(rt)
	if err != nil {
		return nil, err
	}
	if !platform.Exists(joinPath(dir, a.Filename)) {
		return nil, fmt.Errorf("Context file not found: %s", a.Filename)
	}
	name := strings.TrimSpace(a.NewName)
	err = updateMetadata(rt, func(m *model.SavedContextsMetadata) bool {
		if m.Names == nil {
			m.Names = map[string]string{}
		}
		if name == "" {
			delete(m.Names, a.Filename)
		} else {
			m.Names[a.Filename] = name
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return nil, nil
}
