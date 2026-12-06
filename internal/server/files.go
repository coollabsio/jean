package server

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// File routes mirror file_handler and project_file_handler in
// jean-core/src/http_server/server.rs, check for check and in the same order.

// handleAppDataFile serves /api/files/{*filepath}: files inside the app data
// dir (pasted images, avatars) that the native app loads through asset://.
func (s *Server) handleAppDataFile(w http.ResponseWriter, _ *http.Request, filePath string) {
	base := s.rt.DataDir
	canonical, err := filepath.EvalSymlinks(resolveAppDataFilePath(base, filePath))
	if err != nil {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	canonicalBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		writeText(w, http.StatusInternalServerError, "Cannot resolve base dir")
		return
	}
	if !pathWithin(canonical, canonicalBase) {
		writeText(w, http.StatusForbidden, "Access denied")
		return
	}
	if !platform.IsFile(canonical) {
		writeText(w, http.StatusNotFound, "Not a file")
		return
	}
	serveFileBytes(w, canonical, false)
}

// resolveAppDataFilePath treats the wildcard as relative to the app data dir,
// but accepts a persisted absolute path that already points inside it.
func resolveAppDataFilePath(base, filePath string) string {
	if pathHasComponentPrefix(filePath, base) {
		return filePath
	}
	// No lexical cleaning: ".." must resolve after symlinks, as in Rust's
	// join + canonicalize.
	return strings.TrimRight(base, `/\`) + string(filepath.Separator) + strings.TrimLeft(filePath, `/\`)
}

// handleProjectFile serves /api/project-files/{*filepath}: absolute files in
// known project and worktree dirs (auto-detected avatars). With
// ?download=true any file is allowed: web access users already have full
// server access through terminals and agents.
func (s *Server) handleProjectFile(w http.ResponseWriter, r *http.Request, filePath string) {
	download, err := queryBool(r, "download")
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	if !filepath.IsAbs(filePath) {
		writeText(w, http.StatusBadRequest, "Expected absolute file path")
		return
	}
	canonical, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	if !platform.IsFile(canonical) {
		writeText(w, http.StatusNotFound, "Not a file")
		return
	}
	if !download {
		roots, err := knownProjectRoots(s)
		if err != nil {
			log.Printf("Failed to load projects for project file request: %v", err)
			writeText(w, http.StatusInternalServerError, "Cannot load projects")
			return
		}
		inRoot := false
		for _, root := range roots {
			inRoot = inRoot || pathWithin(canonical, root)
		}
		if !inRoot {
			writeText(w, http.StatusForbidden, "Access denied")
			return
		}
	}
	serveFileBytes(w, canonical, download)
}

// knownProjectRoots returns the canonical paths of every project (not
// folders) and worktree.
func knownProjectRoots(s *Server) ([]string, error) {
	data, err := projects.LoadProjectsData(s.rt)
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
		if c, err := filepath.EvalSymlinks(wt.Path); err == nil {
			roots = append(roots, c)
		}
	}
	return roots, nil
}

func serveFileBytes(w http.ResponseWriter, path string, download bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		writeText(w, http.StatusNotFound, "Cannot read file")
		return
	}
	w.Header().Set("Content-Type", fileMime(path))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if download {
		w.Header().Set("Content-Disposition", attachmentDisposition(path))
	}
	_, _ = w.Write(data)
}

// pathWithin reports whether a clean absolute path is root or below it,
// comparing whole components (Rust Path::starts_with), so /a/project-other
// is not inside /a/project.
func pathWithin(path, root string) bool {
	if path == root {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(path, prefix)
}

// pathHasComponentPrefix is Rust's Path::starts_with on unresolved paths:
// components compare one by one; "." and repeated separators are ignored,
// ".." is not resolved.
func pathHasComponentPrefix(path, prefix string) bool {
	split := func(p string) (bool, []string) {
		var parts []string
		for _, part := range strings.FieldsFunc(p, func(r rune) bool { return os.IsPathSeparator(uint8(r)) }) {
			if part != "." {
				parts = append(parts, part)
			}
		}
		return filepath.IsAbs(p), parts
	}
	pathAbs, pathParts := split(path)
	prefixAbs, prefixParts := split(prefix)
	if pathAbs != prefixAbs || len(prefixParts) > len(pathParts) {
		return false
	}
	for i, part := range prefixParts {
		if pathParts[i] != part {
			return false
		}
	}
	return true
}

// fileMime is mime_from_extension (case-sensitive, like Rust).
func fileMime(path string) string {
	switch strings.TrimPrefix(filepath.Ext(path), ".") {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "svg":
		return "image/svg+xml"
	case "txt":
		return "text/plain; charset=utf-8"
	case "json":
		return "application/json"
	case "md":
		return "text/markdown; charset=utf-8"
	}
	return "application/octet-stream"
}

// attachmentDisposition makes browsers save the file under its own name.
func attachmentDisposition(path string) string {
	name := filepath.Base(path)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "download"
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return "attachment; filename*=UTF-8''" + b.String()
}

// queryBool parses a serde bool query field: absent is false, anything but
// "true"/"false" is a 400 like axum's Query rejection.
func queryBool(r *http.Request, key string) (bool, error) {
	values, ok := r.URL.Query()[key]
	if !ok || len(values) == 0 {
		return false, nil
	}
	switch v := values[len(values)-1]; v {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("Failed to deserialize query string: %s: provided string was not `true` or `false`", key)
	}
}
