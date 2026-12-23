package projects

import (
	"bytes"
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
	"unicode"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// projectsMu serializes reads and writes of projects.json within the process.
// It covers a caller's load-modify-save sequence only through
// UpdateProjectsData.
var projectsMu sync.Mutex

const projectsBackupCount = 3

// restoreBaseSessions brings back chat sessions preserved when an older Jean
// closed a base session. The chat package installs it; until then a recreated
// base session starts empty.
var restoreBaseSessions func(rt *core.Runtime, projectID, worktreeID string) error

// SetBaseSessionRestorer installs the hook LoadProjectsData calls for each base
// session record it recreates. Call it from init().
func SetBaseSessionRestorer(fn func(rt *core.Runtime, projectID, worktreeID string) error) {
	restoreBaseSessions = fn
}

// ProjectsPath is <data dir>/projects.json. It creates the data directory.
func ProjectsPath(rt *core.Runtime) (string, error) {
	if err := os.MkdirAll(rt.DataDir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create app data directory: %v", err)
	}
	return filepath.Join(rt.DataDir, "projects.json"), nil
}

// WorktreesBaseDir is ~/jean, created if missing. In WSL mode (Windows) it
// is ~/jean inside the distro, as a UNC path
// (\\wsl.localhost\<distro>\home\<user>\jean), as in Jean 1.0.
func WorktreesBaseDir() (string, error) {
	dir, err := worktreesBasePath()
	if err != nil {
		return "", err
	}
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		// mkdir on a UNC path can fail: create it inside the distro.
		home, err := wslHomeDir(wsl.Distro)
		if err != nil {
			return "", err
		}
		out, err := platform.SilentCommand("wsl.exe", "-d", wsl.Distro, "--", "mkdir", "-p", home+"/jean").CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("Failed to create WSL worktrees base dir: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create jean directory: %v", err)
	}
	return dir, nil
}

// wslHomeDir is a variable so tests can fake WSL.
var wslHomeDir = platform.GetWSLHomeDir

func worktreesBasePath() (string, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		home, err := wslHomeDir(wsl.Distro)
		if err != nil {
			return "", err
		}
		return platform.WSLToWinPath(home+"/jean", wsl.Distro), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("Failed to get home directory")
	}
	return filepath.Join(home, "jean"), nil
}

// ProjectWorktreesDir is ProjectWorktreesPath, created if missing.
func ProjectWorktreesDir(projectName, customBaseDir string) (string, error) {
	dir, err := ProjectWorktreesPath(projectName, customBaseDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create project worktrees directory: %v", err)
	}
	return dir, nil
}

// ProjectWorktreesPath is the directory new worktrees of a project go in:
// <base>/<sanitized project name>, with base customBaseDir, or ~/jean when
// it is "". It creates nothing.
func ProjectWorktreesPath(projectName, customBaseDir string) (string, error) {
	base := customBaseDir
	if base == "" {
		var err error
		if base, err = worktreesBasePath(); err != nil {
			return "", err
		}
	}
	return filepath.Join(base, SanitizeDirectoryName(projectName)), nil
}

// SanitizeDirectoryName keeps letters, digits, '-' and '_' and turns every
// other character into '-'.
func SanitizeDirectoryName(name string) string {
	return strings.Map(func(r rune) rune {
		if isAlphanumericChar(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, name)
}

// SanitizeFolderName keeps Unicode alphanumerics and '-' and turns every other
// character (including '/', '\' and '.') into '_', so a worktree folder never
// leaves its parent directory.
func SanitizeFolderName(name string) string {
	return strings.Map(func(r rune) rune {
		if isAlphanumericChar(r) || r == '-' {
			return r
		}
		return '_'
	}, name)
}

// isAlphanumericChar reports whether r is a Unicode letter or number.
func isAlphanumericChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}

// LoadProjectsData reads projects.json, recovering from a backup when it is
// corrupt. It drops worktrees whose path is gone (unless created in the last
// five minutes), recreates missing base sessions, and saves when it changed
// anything.
func LoadProjectsData(rt *core.Runtime) (*ProjectsData, error) {
	projectsMu.Lock()
	defer projectsMu.Unlock()
	return loadProjectsDataLocked(rt)
}

// SaveProjectsData writes projects.json durably and keeps the previous
// versions as projects.json.bak, .bak.1 and .bak.2.
func SaveProjectsData(rt *core.Runtime, data *ProjectsData) error {
	projectsMu.Lock()
	defer projectsMu.Unlock()
	path, err := ProjectsPath(rt)
	if err != nil {
		return err
	}
	return saveProjectsDataFile(path, data)
}

// UpdateProjectsData loads projects.json, applies fn and saves the result,
// all under one lock, so a concurrent UpdateProjectsData cannot drop the
// change. When fn returns an error, nothing is saved.
func UpdateProjectsData(rt *core.Runtime, fn func(*ProjectsData) error) error {
	projectsMu.Lock()
	defer projectsMu.Unlock()
	data, err := loadProjectsDataLocked(rt)
	if err != nil {
		return err
	}
	if err := fn(data); err != nil {
		return err
	}
	path, err := ProjectsPath(rt)
	if err != nil {
		return err
	}
	return saveProjectsDataFile(path, data)
}

func loadProjectsDataLocked(rt *core.Runtime) (*ProjectsData, error) {
	path, err := ProjectsPath(rt)
	if err != nil {
		return nil, err
	}
	data, err := loadProjectsFileWithRecovery(path)
	if err != nil {
		return nil, err
	}
	for i := range data.Worktrees {
		data.Worktrees[i].NormalizeLabels()
	}

	now := core.NowSecs()
	fiveMinutesAgo := now - min(now, 300)
	kept := data.Worktrees[:0]
	for _, w := range data.Worktrees {
		// Recently created worktrees may still be initializing in the background.
		if platform.Exists(w.Path) || w.CreatedAt > fiveMinutesAgo {
			kept = append(kept, w)
			continue
		}
		log.Printf("Removing orphaned worktree '%s' - path does not exist: %s", w.Name, w.Path)
	}
	removed := len(data.Worktrees) - len(kept)
	data.Worktrees = kept

	archivedBases := 0
	for _, w := range data.Worktrees {
		if w.SessionType == SessionBase && w.ArchivedAt != nil {
			archivedBases++
		}
	}

	// The base session is permanent: recreate it for any project without one.
	added := data.EnsureBaseSessions(platform.Exists, core.NewUUID, now)

	if removed > 0 || archivedBases > 0 || len(added) > 0 {
		if err := saveProjectsDataFile(path, data); err != nil {
			return nil, err
		}
	}

	if restoreBaseSessions != nil {
		for _, a := range added {
			if err := restoreBaseSessions(rt, a.ProjectID, a.WorktreeID); err != nil {
				log.Printf("Failed to restore preserved base sessions for %s: %v", a.ProjectID, err)
			}
		}
	}
	return data, nil
}

func saveProjectsDataFile(path string, data *ProjectsData) error {
	content, err := marshalJSON(data, "  ")
	if err != nil {
		return fmt.Errorf("Failed to serialize projects data: %v", err)
	}
	if _, statErr := os.Stat(path); statErr == nil {
		current, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("Failed to read projects file before saving: %v", err)
		}
		if err := rotateProjectsBackups(path, current); err != nil {
			return err
		}
	}
	if err := writeFileDurably(path, content); err != nil {
		return fmt.Errorf("Failed to finalize projects file: %v", err)
	}
	return nil
}

func projectsBackupPath(path string, generation int) string {
	if generation == 0 {
		return path + ".bak"
	}
	return fmt.Sprintf("%s.bak.%d", path, generation)
}

func rotateProjectsBackups(path string, current []byte) error {
	for generation := projectsBackupCount - 1; generation >= 1; generation-- {
		source := projectsBackupPath(path, generation-1)
		if !platform.Exists(source) {
			continue
		}
		contents, err := os.ReadFile(source)
		if err != nil {
			return fmt.Errorf("Failed to read projects backup %s: %v", source, err)
		}
		target := projectsBackupPath(path, generation)
		if err := writeFileDurably(target, contents); err != nil {
			return fmt.Errorf("Failed to rotate projects backup %s: %v", target, err)
		}
	}
	latest := projectsBackupPath(path, 0)
	if err := writeFileDurably(latest, current); err != nil {
		return fmt.Errorf("Failed to write projects backup %s: %v", latest, err)
	}
	return nil
}

func parseProjectsBytes(contents []byte) (*ProjectsData, error) {
	var data ProjectsData
	if err := json.Unmarshal(contents, &data); err != nil {
		return nil, fmt.Errorf("Failed to parse projects data: %v", err)
	}
	return &data, nil
}

// recoveryCandidates lists the files a corrupt projects.json can be restored
// from, best first: backups, the legacy .tmp file, then interrupted temp
// files, newest first.
func recoveryCandidates(path string) []string {
	var candidates []string
	for generation := 0; generation < projectsBackupCount; generation++ {
		candidates = append(candidates, projectsBackupPath(path, generation))
	}
	if info, err := os.Stat(path + ".tmp"); err == nil && info.Mode().IsRegular() {
		candidates = append(candidates, path+".tmp")
	}

	prefix := filepath.Base(path) + ".tmp-"
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return candidates
	}
	type tempFile struct {
		path    string
		modTime time.Time
	}
	var temps []tempFile
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		full := filepath.Join(filepath.Dir(path), e.Name())
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		temps = append(temps, tempFile{full, info.ModTime()})
	}
	sort.SliceStable(temps, func(i, j int) bool { return temps[i].modTime.After(temps[j].modTime) })
	for _, t := range temps {
		candidates = append(candidates, t.path)
	}
	return candidates
}

func preserveCorruptProjectsFile(path string, contents []byte) string {
	corrupt := fmt.Sprintf("%s.corrupt-%d-%s", path, core.NowSecs(), core.NewUUID())
	if err := writeFileDurably(corrupt, contents); err != nil {
		log.Printf("Failed to preserve corrupt projects file %s: %v", path, err)
		return ""
	}
	return corrupt
}

func loadProjectsFileWithRecovery(path string) (*ProjectsData, error) {
	primary, readErr := os.ReadFile(path)
	var primaryErr error
	primaryMissing := false
	if readErr == nil {
		data, err := parseProjectsBytes(primary)
		if err == nil {
			return data, nil
		}
		primaryErr = err
	} else {
		primary = nil
		primaryErr = fmt.Errorf("Failed to read projects file: %v", readErr)
		primaryMissing = errors.Is(readErr, fs.ErrNotExist)
	}

	recoverySourceFound := false
	for _, candidate := range recoveryCandidates(path) {
		contents, err := os.ReadFile(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		recoverySourceFound = true
		if err != nil {
			log.Printf("Failed to read projects recovery candidate %s: %v", candidate, err)
			continue
		}
		data, err := parseProjectsBytes(contents)
		if err != nil {
			log.Printf("Ignoring invalid projects recovery candidate %s", candidate)
			continue
		}

		corrupt := ""
		if primary != nil {
			corrupt = preserveCorruptProjectsFile(path, primary)
		}
		if err := writeFileDurably(path, contents); err != nil {
			return nil, fmt.Errorf("Recovered projects data from %s but failed to restore %s: %v", candidate, path, err)
		}
		note := ""
		if corrupt != "" {
			note = "; preserved corrupt file at " + corrupt
		}
		log.Printf("Recovered projects data from %s into %s%s", candidate, path, note)
		return data, nil
	}

	if primaryMissing && !recoverySourceFound {
		return &ProjectsData{}, nil
	}
	return nil, fmt.Errorf("Projects data is corrupt at %s: %v. No valid backup could be recovered; the original file was left untouched.", path, primaryErr)
}

// writeFileDurably writes contents to a unique sibling temp file named
// <name>.tmp-<uuid> (the name recoveryCandidates looks for, also used by
// earlier Jean versions), syncs it, renames it over path and syncs the
// directory. The old file
// is never opened for writing, so a crash cannot leave it half written.
func writeFileDurably(path string, contents []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%s", path, core.NewUUID())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	err = func() error {
		if _, err := f.Write(contents); err != nil {
			f.Close()
			return err
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
		return syncDir(dir)
	}()
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// syncDir flushes a directory entry update. Windows cannot open directories
// for syncing, so it does nothing there.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// marshalJSON encodes with no HTML escaping and no trailing newline, as
// earlier Jean versions wrote these files. A non-empty indent pretty-prints.
func marshalJSON(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent != "" {
		enc.SetIndent("", indent)
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// KnownRoots returns the canonical paths of every project (not folders) and
// worktree. Files below them may be shown to Jean's clients.
func KnownRoots(rt *core.Runtime) ([]string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, p := range data.Projects {
		if p.IsFolder || p.Path == "" {
			continue
		}
		if c, err := filepath.EvalSymlinks(p.Path); err == nil {
			roots = append(roots, c)
		}
	}
	for _, wt := range data.Worktrees {
		if wt.Path == "" {
			continue
		}
		if c, err := filepath.EvalSymlinks(wt.Path); err == nil {
			roots = append(roots, c)
		}
	}
	return roots, nil
}

// ProjectWorktreesRoots returns the canonical ProjectWorktreesPath of every
// project (not folders) that exists. A relative custom base is skipped.
func ProjectWorktreesRoots(rt *core.Runtime) ([]string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, p := range data.Projects {
		if p.IsFolder {
			continue
		}
		base := ""
		if p.WorktreesDir != nil {
			base = *p.WorktreesDir
		}
		if base != "" && !filepath.IsAbs(base) {
			continue
		}
		dir, err := ProjectWorktreesPath(p.Name, base)
		if err != nil {
			continue
		}
		if c, err := filepath.EvalSymlinks(dir); err == nil {
			roots = append(roots, c)
		}
	}
	return roots, nil
}
