//go:build !windows

package platform

import (
	"errors"
	"io"
	"os/exec"
)

var errNoWSL = errors.New("WSL is not available on this platform")

func newPlanCommand(program string, args []string) *exec.Cmd { return SilentCommand(program, args...) }

// IsWSLAvailable is false off Windows.
func IsWSLAvailable() bool { return false }

// ListWSLDistros is empty off Windows.
func ListWSLDistros() []string { return nil }

// CheckWSLTool is false off Windows.
func CheckWSLTool(string, string) bool { return false }

// WSLWhich finds nothing off Windows.
func WSLWhich(string, string, string) (string, bool) { return "", false }

// WSLToolVersion finds nothing off Windows.
func WSLToolVersion(string, string) (string, bool) { return "", false }

// WSLDetectArch finds nothing off Windows.
func WSLDetectArch(string) (string, bool) { return "", false }

// WSLWriteBytes fails off Windows.
func WSLWriteBytes(string, string, []byte) error { return errNoWSL }

// WSLWriteFrom fails off Windows.
func WSLWriteFrom(string, string, io.Reader) error { return errNoWSL }

// WSLRemoveFile fails off Windows.
func WSLRemoveFile(string, string) error { return errNoWSL }

// WSLRemovePath fails off Windows.
func WSLRemovePath(string, string) error { return errNoWSL }

// WSLChmodExec fails off Windows.
func WSLChmodExec(string, string) error { return errNoWSL }

// WSLFileExecutable is false off Windows.
func WSLFileExecutable(string, string) bool { return false }

// GetWSLHomeDir fails off Windows.
func GetWSLHomeDir(string) (string, error) { return "", errNoWSL }

// EnsureManagedCLILinkInWSL fails off Windows.
func EnsureManagedCLILinkInWSL(string, string, string) (bool, error) { return false, errNoWSL }
