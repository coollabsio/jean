package platform

import (
	"fmt"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func keepMode(*os.File, fs.FileMode) error { return nil }

var procReplaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

const replaceFileWriteThrough = 0x1

// replaceFileAtomically uses ReplaceFileW so an existing destination keeps
// its metadata. If the destination is gone (or never existed), MoveFileExW
// is the race-safe fallback.
func replaceFileAtomically(tmp, path string) error {
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(path); statErr == nil {
		r, _, _ := procReplaceFileW.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, replaceFileWriteThrough, 0, 0)
		if r != 0 {
			return nil
		}
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// syncParentDirectory is a no-op: Windows cannot open a directory as a file
// for syncing.
func syncParentDirectory(string) error { return nil }

// installBinary moves a possibly locked existing file to ".old" (Windows
// allows renaming files in use), renames tmp into place, and removes ".old"
// best-effort.
func installBinary(tmp, path string) error {
	old := withExtension(path, "old")
	if Exists(path) {
		_ = os.Remove(old)
		if err := os.Rename(path, old); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("Failed to replace existing file: %w", err)
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Rename(old, path)
		return fmt.Errorf("Failed to install new file: %w", err)
	}
	_ = os.Remove(old)
	return nil
}
