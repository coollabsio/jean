package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandRequired("save_pasted_image", []string{"data", "mime_type"}, savePastedImageCmd)
	core.CommandRequired("delete_pasted_image", []string{"path"}, deletePastedImageCmd)
	core.CommandRequired("save_pasted_text", []string{"content"}, savePastedTextCmd)
	core.CommandRequired("save_pasted_file", []string{"data", "filename"}, savePastedFileCmd)
	core.CommandRequired("update_pasted_text", []string{"path", "content"}, updatePastedTextCmd)
	core.CommandRequired("delete_pasted_text", []string{"path"}, deletePastedTextCmd)
	core.CommandRequired("read_pasted_text", []string{"path"}, readPastedTextCmd)

	core.CommandRequired("read_file_content", []string{"path"}, readFileContentCmd)
	core.CommandRequired("read_file_base64", []string{"path"}, readFileBase64Cmd)
	core.CommandRequired("write_file_content", []string{"path", "content"}, writeFileContentCmd)
	core.CommandRequired("read_plan_file", []string{"path"}, readPlanFileCmd)

	core.CommandRequired("list_saved_contexts", nil, listSavedContextsCmd)
	core.CommandRequired("save_context_file", []string{"worktree_path", "slug", "content"}, saveContextFileCmd)
	core.CommandRequired("read_context_file", []string{"path"}, readContextFileCmd)
	core.CommandRequired("delete_context_file", []string{"path"}, deleteContextFileCmd)
	core.CommandRequired("rename_saved_context", []string{"filename", "new_name"}, renameSavedContextCmd)
}

type pathArgs struct {
	Path string `json:"path"`
}

// dataSubdir returns <app data>/<name>, creating it like the Rust get_*_dir helpers.
func dataSubdir(rt *core.Runtime, name, label string) (string, error) {
	dir := filepath.Join(rt.DataDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create %s directory: %w", label, err)
	}
	return dir, nil
}

// ImagesDir is <app data>/pasted-images (created if missing).
func ImagesDir(rt *core.Runtime) (string, error) { return dataSubdir(rt, "pasted-images", "images") }

// PastesDir is <app data>/pasted-texts (created if missing).
func PastesDir(rt *core.Runtime) (string, error) { return dataSubdir(rt, "pasted-texts", "pastes") }

// SavedContextsDir is <app data>/session-context (created if missing).
func SavedContextsDir(rt *core.Runtime) (string, error) {
	return dataSubdir(rt, "session-context", "session-context")
}

func isSeparator(r rune) bool { return r < 128 && os.IsPathSeparator(uint8(r)) }

// rustFileName is Rust's Path::file_name: the last normal component, or
// false when the path is empty, a root, or ends in "..".
func rustFileName(path string) (string, bool) {
	var last string
	for _, c := range strings.FieldsFunc(path, isSeparator) {
		if c != "." {
			last = c
		}
	}
	if last == "" || last == ".." {
		return "", false
	}
	return last, true
}

// rustExtension is Rust's Path::extension: empty for dotfiles like ".md".
func rustExtension(path string) string {
	name, ok := rustFileName(path)
	if !ok {
		return ""
	}
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return ""
	}
	return name[i+1:]
}

// rustJoin is Rust's Path::join: an absolute path replaces the base, and
// ".." stays in the path for the OS to resolve (no lexical cleaning).
func rustJoin(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if base == "" || strings.HasSuffix(base, string(os.PathSeparator)) {
		return base + path
	}
	return base + string(os.PathSeparator) + path
}

// canonicalize is Rust's fs::canonicalize: absolute, every symlink resolved,
// and an error when the path does not exist.
func canonicalize(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// startsWith is Rust's Path::starts_with for canonical paths: it compares
// whole components, so /a/bc does not start with /a/b.
func startsWith(path, base string) bool {
	if path == base {
		return true
	}
	if !strings.HasSuffix(base, string(os.PathSeparator)) {
		base += string(os.PathSeparator)
	}
	return strings.HasPrefix(path, base)
}

// removeFile is Rust's fs::remove_file: unlike os.Remove it never removes a
// directory, even an empty one.
func removeFile(path string) error {
	if info, err := os.Lstat(path); err == nil && info.IsDir() {
		return &os.PathError{Op: "remove", Path: path, Err: errors.New("is a directory")}
	}
	return os.Remove(path)
}

var errNotUTF8 = errors.New("stream did not contain valid UTF-8")

// readCapped reads at most limit bytes. It reports tooLarge with the byte
// count when the file has more, so a file that grows after the size check,
// or a device like /dev/zero, cannot exhaust memory.
func readCapped(path string, limit int64) (data []byte, tooLarge int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, 0, err
	}
	if int64(len(data)) > limit {
		return nil, int64(len(data)), nil
	}
	return data, 0, nil
}
