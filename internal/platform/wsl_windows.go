package platform

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// newPlanCommand starts program with args. A .cmd/.bat program (including
// one exec.LookPath found through PATHEXT) runs through cmd.exe with a
// batch-escaped command line; an invalid argument makes Start fail.
func newPlanCommand(program string, args []string) *exec.Cmd {
	cmd := SilentCommand(program, args...)
	if !isWindowsBatchFile(cmd.Path) {
		return cmd
	}
	line, err := makeBatCommandLine(cmd.Path, args)
	if sysDir, dirErr := windows.GetSystemDirectory(); dirErr == nil {
		cmd.Path = filepath.Join(sysDir, "cmd.exe")
	} else {
		cmd.Path = "cmd.exe"
	}
	cmd.SysProcAttr.CmdLine = line
	if err != nil && cmd.Err == nil {
		cmd.Err = err
	}
	return cmd
}

// wslRun runs args inside distro and returns stdout.
func wslRun(distro string, args ...string) ([]byte, error) {
	return SilentCommand("wsl.exe", append([]string{"-d", distro, "--"}, args...)...).Output()
}

func stderrOf(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return string(exitErr.Stderr)
	}
	return ""
}

func isExitError(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr)
}

// IsWSLAvailable reports whether `wsl.exe --status` succeeds.
func IsWSLAvailable() bool { return SilentCommand("wsl.exe", "--status").Run() == nil }

// ListWSLDistros lists installed WSL distributions.
func ListWSLDistros() []string {
	out, err := SilentCommand("wsl.exe", "-l", "-q").Output()
	if err != nil {
		return nil
	}
	return parseWSLDistroList(out)
}

// CheckWSLTool reports whether tool is on PATH inside distro. It uses a
// login shell so PATH changes from ~/.profile and ~/.bashrc (nvm, bun,
// volta, npm global) apply.
func CheckWSLTool(distro, tool string) bool {
	_, err := wslRun(distro, "bash", "-lc", "command -v "+ShellEscape(tool)+" >/dev/null 2>&1")
	return err == nil
}

// WSLWhich resolves tool's Unix path inside distro with `type -P -a` in a
// login shell, skipping Jean's managed binary jeanManaged ("" skips nothing).
func WSLWhich(distro, tool, jeanManaged string) (string, bool) {
	out, err := wslRun(distro, "bash", "-lc", buildWSLWhichScript(tool, jeanManaged))
	if err != nil {
		return "", false
	}
	return selectWSLWhichCandidate(string(out), "")
}

// WSLToolVersion returns `<tool> --version` from a login shell inside
// distro. An absolute tool path runs regardless of PATH.
func WSLToolVersion(distro, tool string) (string, bool) {
	out, err := wslRun(distro, "bash", "-lc", ShellEscape(tool)+" --version")
	if err != nil {
		return "", false
	}
	version := strings.TrimSpace(string(out))
	return version, version != ""
}

// WSLDetectArch returns the Claude manifest key ("linux-x64",
// "linux-arm64") for the CPU inside distro.
func WSLDetectArch(distro string) (string, bool) {
	out, err := wslRun(distro, "uname", "-m")
	if err != nil {
		return "", false
	}
	return wslArchKey(string(out))
}

// WSLWriteBytes writes data to unixPath inside distro, creating missing
// parent directories. The bytes stream through stdin into
// `mkdir -p <dir> && cat > <path>`, so no Windows-side temp file is needed.
func WSLWriteBytes(distro, unixPath string, data []byte) error {
	return WSLWriteFrom(distro, unixPath, bytes.NewReader(data))
}

// WSLWriteFrom is WSLWriteBytes for a stream.
func WSLWriteFrom(distro, unixPath string, r io.Reader) error {
	dir := "/"
	if i := strings.LastIndexByte(unixPath, '/'); i >= 0 {
		dir = unixPath[:i]
	}
	script := fmt.Sprintf("mkdir -p %s && cat > %s", ShellEscape(dir), ShellEscape(unixPath))
	cmd := SilentCommand("wsl.exe", "-d", distro, "--", "bash", "-c", script)
	cmd.Stdin = r
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Failed to spawn wsl.exe: %w", err)
	}
	if err := cmd.Wait(); err != nil {
		if isExitError(err) {
			return fmt.Errorf("Failed to write file inside WSL (%v)", cmd.ProcessState)
		}
		return fmt.Errorf("Failed to stream bytes into WSL: %w", err)
	}
	return nil
}

func wslShell(distro, script, what string) error {
	if _, err := wslRun(distro, "bash", "-c", script); err != nil {
		if isExitError(err) {
			return fmt.Errorf("%s failed inside WSL: %s", what, stderrOf(err))
		}
		return fmt.Errorf("Failed to run wsl.exe %s: %w", what, err)
	}
	return nil
}

// WSLRemoveFile removes a file inside distro. A missing file is not an error.
func WSLRemoveFile(distro, unixPath string) error {
	return wslShell(distro, wslRemoveFileScript(unixPath), "rm")
}

// WSLRemovePath removes a file or directory tree inside distro. A missing
// path is not an error.
func WSLRemovePath(distro, unixPath string) error {
	return wslShell(distro, wslRemovePathScript(unixPath), "rm")
}

// WSLChmodExec runs `chmod +x` on unixPath inside distro.
func WSLChmodExec(distro, unixPath string) error {
	if _, err := wslRun(distro, "chmod", "+x", unixPath); err != nil {
		if isExitError(err) {
			return fmt.Errorf("chmod failed inside WSL: %s", stderrOf(err))
		}
		return fmt.Errorf("Failed to run wsl.exe chmod: %w", err)
	}
	return nil
}

// WSLFileExecutable reports whether unixPath exists and is executable
// inside distro.
func WSLFileExecutable(distro, unixPath string) bool {
	_, err := wslRun(distro, "test", "-x", unixPath)
	return err == nil
}

// GetWSLHomeDir returns $HOME inside distro.
func GetWSLHomeDir(distro string) (string, error) {
	out, err := wslRun(distro, "sh", "-c", "echo $HOME")
	if err != nil {
		if isExitError(err) {
			return "", errors.New("Failed to get WSL home directory")
		}
		return "", fmt.Errorf("Failed to run wsl.exe: %w", err)
	}
	home := strings.TrimSpace(string(out))
	if home == "" {
		return "", errors.New("WSL home directory is empty")
	}
	return home, nil
}
