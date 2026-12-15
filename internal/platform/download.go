package platform

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

// TempFile is a download or an archive entry held on disk instead of in
// memory, so installing a large CLI does not OOM a small server. Close
// removes the file.
type TempFile struct {
	*os.File
	SHA256 string // lowercase hex digest of the content
	Size   int64
}

// SpoolToTemp copies r into a new temp file in dir and hashes it on the way.
// The returned file is positioned at its start.
//
// Pass a directory on a real disk (the install directory). "" means the OS
// temp dir, which is RAM-backed tmpfs on many Linux servers.
func SpoolToTemp(dir string, r io.Reader) (*TempFile, error) {
	f, err := os.CreateTemp(dir, ".jean-download-*")
	if err != nil {
		return nil, fmt.Errorf("Failed to create temp file: %w", err)
	}
	t := &TempFile{File: f}
	hash := sha256.New()
	t.Size, err = io.Copy(io.MultiWriter(f, hash), r)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		t.Close()
		return nil, err
	}
	t.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return t, nil
}

// Close closes and removes the file.
func (t *TempFile) Close() error {
	err := t.File.Close()
	if rmErr := os.Remove(t.Name()); err == nil && !errors.Is(rmErr, os.ErrNotExist) {
		err = rmErr
	}
	return err
}

// ArchiveNames lists the regular files in a zip (isZip) or tar.gz archive.
func ArchiveNames(archive *TempFile, isZip bool) ([]string, error) {
	var names []string
	err := walkArchive(archive, isZip, func(name string, _ func() (io.ReadCloser, error)) (bool, error) {
		names = append(names, name)
		return false, nil
	})
	return names, err
}

// ExtractEntry copies the first regular file in a zip (isZip) or tar.gz
// archive whose name match accepts into a new TempFile in dir (see
// SpoolToTemp). It returns nil and no error when no entry matches.
func ExtractEntry(archive *TempFile, isZip bool, dir string, match func(name string) bool) (*TempFile, error) {
	var out *TempFile
	err := walkArchive(archive, isZip, func(name string, open func() (io.ReadCloser, error)) (bool, error) {
		if !match(name) {
			return false, nil
		}
		rc, err := open()
		if err != nil {
			return true, err
		}
		defer rc.Close()
		out, err = SpoolToTemp(dir, rc)
		return true, err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// walkArchive calls fn with each regular file of the archive until fn stops.
// open is valid only during the call.
func walkArchive(archive *TempFile, isZip bool, fn func(name string, open func() (io.ReadCloser, error)) (stop bool, err error)) error {
	if isZip {
		zr, err := zip.NewReader(archive.File, archive.Size)
		if err != nil {
			return fmt.Errorf("Failed to open zip archive: %w", err)
		}
		for _, f := range zr.File {
			if !f.Mode().IsRegular() {
				continue
			}
			if stop, err := fn(f.Name, f.Open); stop || err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(archive.File)
	if err != nil {
		return fmt.Errorf("Failed to read tar entries: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("Failed to read tar entry: %w", err)
		}
		if !hdr.FileInfo().Mode().IsRegular() {
			continue
		}
		open := func() (io.ReadCloser, error) { return io.NopCloser(tr), nil }
		if stop, err := fn(hdr.Name, open); stop || err != nil {
			return err
		}
	}
}
