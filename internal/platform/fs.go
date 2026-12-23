package platform

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ResolveWriteTarget returns the file that a write to path must update.
//
// An atomic rename replaces a symlink itself, so a symlinked path resolves
// through its whole chain (absolute or relative links, symlinked parents).
// Other paths, including new files, return unchanged. A dangling link or a
// cycle is an error, so the caller never replaces the link with a file.
func ResolveWriteTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	resolved, err := canonicalize(path)
	if err == nil {
		return resolved, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s is a symlink to a missing file; create the target or remove the link", path)
	}
	return "", fmt.Errorf("Failed to resolve symlink %s: %w", path, err)
}

// canonicalize returns the absolute path with every symlink resolved. It
// fails when the path does not exist.
func canonicalize(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// WriteFileAtomically writes data through a unique sibling temp file and
// atomically replaces path, so readers never see a partial file.
//
// A symlinked path keeps its link: the write replaces the resolved target. An
// existing file keeps its permission bits. Windows uses ReplaceFileW so the
// destination keeps its metadata.
func WriteFileAtomically(path string, data []byte) error {
	path, err := ResolveWriteTarget(path)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("Failed to create parent directory: %w", err)
		}
	}

	tmp, err := createTempSibling(path)
	if err != nil {
		return fmt.Errorf("Failed to atomically replace %s: %w", path, err)
	}
	if err := installTemp(tmp, path, data); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("Failed to atomically replace %s: %w", path, err)
	}
	return nil
}

// createTempSibling creates "<name>.tmp-<random>" next to path. The 0o666
// mode goes through the umask, so a new file gets the same mode as any other
// newly created file.
func createTempSibling(path string) (*os.File, error) {
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return nil, err
	}
	name := path + ".tmp-" + hex.EncodeToString(suffix[:])
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
}

func installTemp(tmp *os.File, path string, data []byte) error {
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	return finishTemp(tmp, path)
}

// CopyFileAtomically streams a known-size file into a resolved destination.
// A short read or write failure leaves the existing destination untouched.
func CopyFileAtomically(path string, src io.Reader, size int64) error {
	tmp, err := createTempSibling(path)
	if err != nil {
		return err
	}
	if _, err = io.CopyN(tmp, src, size); err != nil {
		_ = tmp.Close()
	} else {
		err = finishTemp(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

func finishTemp(tmp *os.File, path string) error {
	// A rename installs the temp file's mode at the destination. Keep
	// restrictive modes on existing preference and configuration files.
	if info, err := os.Stat(path); err == nil {
		if err := keepMode(tmp, info.Mode()); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := replaceFileAtomically(tmp.Name(), path); err != nil {
		return err
	}
	return syncParentDirectory(path)
}

// WriteFileAtomicallyWithBackup copies the existing file to a timestamped
// ".bak" sibling, then writes atomically. It returns the backup path, or ""
// when there was no file to back up. The backup sits next to the resolved
// target, so it matches the file that changed.
func WriteFileAtomicallyWithBackup(path string, data []byte) (string, error) {
	path, err := ResolveWriteTarget(path)
	if err != nil {
		return "", err
	}
	backup := ""
	if _, err := os.Stat(path); err == nil {
		backup = backupPath(path, fmt.Sprint(time.Now().Unix()))
		if err := copyFile(path, backup); err != nil {
			return "", fmt.Errorf("Failed to create backup %s: %w", backup, err)
		}
	}
	if err := WriteFileAtomically(path, data); err != nil {
		return "", err
	}
	return backup, nil
}

// BackupGlob is the filepath.Match pattern of the backups that
// WriteFileAtomicallyWithBackup makes of path.
func BackupGlob(path string) string {
	return backupPath(path, "*")
}

func backupPath(path, stamp string) string {
	ext := pathExtension(path)
	if ext == "" {
		ext = "config"
	}
	return withExtension(path, ext+".bak."+stamp)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, info.Mode().Perm())
}

// WriteBinaryFrom writes an executable from r to path through a ".tmp"
// sibling, so a large download is never held in memory.
//
// macOS taints the inode of a running binary that is overwritten in place
// (code signing), and later runs from that path get SIGKILL. Renaming a new
// file into place gives path a new inode. Windows cannot replace a file that
// is in use, but it can rename it, so the old file moves to ".old" first.
// check (optional) runs after the copy and before the file replaces path; its
// error discards the temp file and is returned as is.
func WriteBinaryFrom(path string, r io.Reader, check func() error) error {
	tmp := withExtension(path, "tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		return fmt.Errorf("Failed to write temp file: %w", err)
	}
	_, err = io.Copy(f, r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("Failed to write temp file: %w", err)
	}
	if check != nil {
		if err := check(); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return installBinary(tmp, path)
}

// pathExtension returns the extension of the last path element without the
// dot. A leading dot is not an extension.
func pathExtension(path string) string {
	base := filepath.Base(path)
	i := strings.LastIndexByte(base, '.')
	if i <= 0 {
		return ""
	}
	return base[i+1:]
}

// withExtension replaces the extension of the last path element, or appends
// one.
func withExtension(path, ext string) string {
	if old := pathExtension(path); old != "" {
		path = strings.TrimSuffix(path, "."+old)
	}
	return path + "." + ext
}

// IsFile reports whether path is a regular file.
func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Exists reports whether path can be stat'ed.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// PathWithin reports whether path is root or below it, comparing whole
// components, so /a/project-other is not inside /a/project. Both paths must
// be canonical (filepath.EvalSymlinks).
func PathWithin(path, root string) bool {
	if path == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(path, root)
}
