package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const MaxUploadSize = 1 << 30
const uploadReserve = 256 << 20
const spaceCheckInterval = 4 << 20

var availableBytes = platform.AvailableBytes

var ErrUploadTooLarge = errors.New("File too large (maximum 1 GiB)")
var ErrInsufficientSpace = errors.New("Not enough disk space. Keep at least 256 MiB free after the upload")

// Upload holds an unpublished attachment. Call Abort on every unfinished upload.
type Upload struct {
	file         *os.File
	result       model.SaveTextResponse
	expected     int64
	checkedUntil int64
}

// CheckSaveSpace checks the destination volume before an upload or local copy.
func CheckSaveSpace(dir string, needed int64) error {
	available, err := availableBytes(dir)
	if err != nil {
		return fmt.Errorf("cannot check free disk space: %w", err)
	}
	if available < uint64(needed)+uploadReserve {
		return ErrInsufficientSpace
	}
	return nil
}

// BeginUpload accepts -1 for HTTP bodies with no declared length.
func BeginUpload(rt *core.Runtime, filename string, size int64) (*Upload, error) {
	if size > MaxUploadSize {
		return nil, ErrUploadTooLarge
	}
	if size < -1 {
		return nil, errors.New("Invalid attachment size")
	}
	pastes, err := PastesDir(rt)
	if err != nil {
		return nil, err
	}
	if err = CheckSaveSpace(pastes, max(size, 0)); err != nil {
		return nil, err
	}
	dir := filepath.Join(pastes, core.NewUUID()[:8])
	if err = os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	original, safe := attachmentName(filename)
	return &Upload{
		file: file, expected: size, checkedUntil: min(size, spaceCheckInterval),
		result: model.SaveTextResponse{ID: core.NewUUID(), Filename: original, Path: filepath.Join(dir, safe)},
	}, nil
}

func (u *Upload) Write(data []byte) (int, error) {
	offset := int64(u.result.Size)
	end := offset + int64(len(data))
	if end > MaxUploadSize {
		return 0, ErrUploadTooLarge
	}
	if u.expected >= 0 && end > u.expected {
		return 0, errors.New("Upload exceeds declared size")
	}
	// Recheck remaining space during concurrent uploads. Unknown sizes get
	// checked in bounded windows too.
	if end > u.checkedUntil {
		next := min(MaxUploadSize, max(end, offset+spaceCheckInterval))
		remaining := u.expected
		if remaining < 0 {
			remaining = next
		}
		if err := CheckSaveSpace(filepath.Dir(u.result.Path), remaining-offset); err != nil {
			return 0, err
		}
		u.checkedUntil = next
	}
	n, err := u.file.Write(data)
	u.result.Size += uint64(n)
	return n, err
}

func (u *Upload) Abort() {
	if u.file == nil {
		return
	}
	_ = u.file.Close()
	_ = os.Remove(u.file.Name())
	_ = os.Remove(filepath.Dir(u.result.Path))
	u.file = nil
}

func (u *Upload) Finish() (*model.SaveTextResponse, error) {
	defer u.Abort()
	if u.expected >= 0 && int64(u.result.Size) != u.expected {
		return nil, io.ErrUnexpectedEOF
	}
	if err := u.file.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(u.file.Name(), u.result.Path); err != nil {
		return nil, err
	}
	u.file = nil
	return &u.result, nil
}

func SaveUpload(rt *core.Runtime, filename string, size int64, src io.Reader) (*model.SaveTextResponse, error) {
	u, err := BeginUpload(rt, filename, size)
	if err != nil {
		return nil, err
	}
	defer u.Abort()
	if _, err = io.Copy(u, src); err != nil {
		return nil, err
	}
	return u.Finish()
}
