// Package logging writes the desktop app's log to a size-rotated file in the
// log directory, the one "Open log directory" opens. The headless server logs
// to stderr only.
package logging

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	// FileName is the active log file. Earlier Jean versions used the same
	// name.
	FileName = "Jean.log"
	// maxFileSize and keepRotated bound the log at 15 MB (the active file
	// plus two rotated ones), so a long run keeps its history.
	maxFileSize = 5 << 20
	keepRotated = 2
)

// ToFile sends the standard logger to <dir>/Jean.log and to stderr.
func ToFile(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Failed to create log directory: %w", err)
	}
	f, err := OpenRotating(filepath.Join(dir, FileName), maxFileSize, keepRotated)
	if err != nil {
		return err
	}
	// The file comes first: MultiWriter stops at the first failed write, and
	// a GUI process on Windows has no usable stderr.
	log.SetOutput(io.MultiWriter(f, os.Stderr))
	return nil
}

// RotatingFile appends to a file and, before a write would take it past
// maxSize, renames it to <name>.1<ext>, shifting older files up to
// <name>.<keep><ext> and deleting the oldest. With keep 0 it starts over.
type RotatingFile struct {
	mu      sync.Mutex
	path    string
	maxSize int64
	keep    int
	file    *os.File
	size    int64
}

// OpenRotating opens path for appending, creating it if needed.
func OpenRotating(path string, maxSize int64, keep int) (*RotatingFile, error) {
	r := &RotatingFile{path: path, maxSize: maxSize, keep: keep}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *RotatingFile) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open log file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return fmt.Errorf("Failed to read log file: %w", err)
	}
	r.file, r.size = f, info.Size()
	return nil
}

// Write appends p. One write is never split, so a line longer than maxSize
// still lands whole in a fresh file.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size > 0 && r.size+int64(len(p)) > r.maxSize {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := r.file.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *RotatingFile) rotate() error {
	r.file.Close()
	if r.keep == 0 {
		_ = os.Remove(r.path)
	} else {
		_ = os.Remove(r.rotatedPath(r.keep))
		for i := r.keep - 1; i >= 1; i-- {
			_ = os.Rename(r.rotatedPath(i), r.rotatedPath(i+1))
		}
		_ = os.Rename(r.path, r.rotatedPath(1))
	}
	return r.open()
}

// rotatedPath is Jean.log -> Jean.<i>.log.
func (r *RotatingFile) rotatedPath(i int) string {
	ext := filepath.Ext(r.path)
	return strings.TrimSuffix(r.path, ext) + "." + strconv.Itoa(i) + ext
}

// Close closes the active file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.file.Close()
}
