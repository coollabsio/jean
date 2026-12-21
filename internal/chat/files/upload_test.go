package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadChecksDestinationBeforeWritingAndDuringTransfer(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.rt.DataDir, "pasted-texts")
	old := availableBytes
	t.Cleanup(func() { availableBytes = old })
	free := uint64(uploadReserve + MaxUploadSize - 1)
	availableBytes = func(path string) (uint64, error) {
		if path != dir && filepath.Dir(path) != dir {
			t.Fatal("checked wrong volume", path)
		}
		return free, nil
	}
	if _, err := BeginUpload(h.rt, "huge.bin", MaxUploadSize); !errors.Is(err, ErrInsufficientSpace) {
		t.Fatal(err)
	}
	if _, err := BeginUpload(h.rt, "huge.bin", MaxUploadSize+1); !errors.Is(err, ErrUploadTooLarge) {
		t.Fatal(err)
	}
	u, err := BeginUpload(h.rt, "demo.bin", spaceCheckInterval+1)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Abort()
	if _, err = u.Write(make([]byte, spaceCheckInterval)); err != nil {
		t.Fatal(err)
	}
	free = uploadReserve
	if _, err = u.Write([]byte("x")); !errors.Is(err, ErrInsufficientSpace) {
		t.Fatal(err)
	}
	u.Abort()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("partial upload left behind", entries, err)
	}
}

func TestUploadRejectsShortAndOversizedStreams(t *testing.T) {
	h := newHarness(t)
	if _, err := SaveUpload(h.rt, "file.bin", 9, strings.NewReader("short")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	u, err := BeginUpload(h.rt, "file.bin", -1)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Abort()
	u.result.Size = MaxUploadSize
	if _, err = u.Write([]byte("x")); !errors.Is(err, ErrUploadTooLarge) {
		t.Fatal(err)
	}
}
