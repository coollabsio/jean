package platform

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Lossy decodes process output like Rust's String::from_utf8_lossy.
func Lossy(b []byte) string { return strings.ToValidUTF8(string(b), "\uFFFD") }

// SilentCommand is exec.Command that never opens a console window on
// Windows. Use it for every background process (git, CLIs, helpers). Do not
// use it for commands that intentionally open UI (terminals, editors, file
// managers).
//
// On macOS the first call loads the user's login-shell PATH (EnsureMacOSPath)
// before exec.Command resolves name against PATH.
func SilentCommand(name string, args ...string) *exec.Cmd {
	ensureLoginPath()
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd
}

// TimedOutput is the result of OutputWithTimeout. The exit status is in
// cmd.ProcessState.
type TimedOutput struct {
	Stdout   []byte
	Stderr   []byte
	TimedOut bool
}

// OutputWithTimeout runs cmd and collects its output like cmd.Output, but
// kills the whole process tree after timeout.
//
// The child gets its own process group, so descendants that inherited the
// output pipes (ssh under git fetch, package managers under a shell) die too
// and the pipe readers finish. A descendant in another session (setsid)
// survives the group kill; a WaitDelay closes the pipes it holds. A non-zero
// exit is not an error; the error is set only when the process could not
// start or be waited for.
func OutputWithTimeout(cmd *exec.Cmd, timeout time.Duration) (TimedOutput, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = killedPipeDelay
	}
	startProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return TimedOutput{}, err
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-timer.C:
		timedOut = true
		killProcessGroup(cmd.Process.Pid)
		_ = cmd.Process.Kill()
		waitErr = <-done
	}

	out := TimedOutput{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), TimedOut: timedOut}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
		return out, waitErr
	}
	return out, nil
}

// killedPipeDelay bounds how long Wait waits for the output pipes of an
// exited or killed command to close.
const killedPipeDelay = 2 * time.Second

// KillAndReap kills a started command and waits for it, so Unix does not
// keep a zombie in the process table. A grandchild can keep the stdout or
// stderr pipe open while it waits for stdin EOF; Rust's Child::wait closes
// stdin first. Go closes stdin only after the output pipes, so a WaitDelay
// closes them all instead of a deadlock.
func KillAndReap(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = killedPipeDelay
	}
	var exitErr *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		log.Printf("Failed to reap child process %d: %v", cmd.Process.Pid, err)
	}
}

// ShellEscape quotes s for a POSIX shell: it wraps s in single quotes and
// escapes embedded single quotes.
func ShellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// DetectPackageManager resolves symlinks in binaryPath and returns the
// package manager that installed it ("homebrew", "bun", "npm", "winget",
// "scoop", "choco"), or "" when unknown.
func DetectPackageManager(binaryPath string) string {
	canonical, err := canonicalize(binaryPath)
	if err != nil {
		return ""
	}
	return packageManagerFromPath(canonical)
}

// packageManagerFromPath maps an installed CLI path to the package manager
// that owns it. Windows matters here: gh ships as an MSI, so without the
// winget/scoop/choco checks Jean told users to update manually.
func packageManagerFromPath(path string) string {
	if strings.Contains(path, "/homebrew/") || strings.Contains(path, "/Cellar/") {
		return "homebrew"
	}
	// bun before generic node_modules: bun's global installs also use node_modules/.
	if strings.Contains(path, "/.bun/") {
		return "bun"
	}
	if strings.Contains(path, "/node_modules/") {
		return "npm"
	}
	normalized := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	switch {
	case strings.Contains(normalized, "/winget/"):
		return "winget"
	case strings.Contains(normalized, "/scoop/"):
		return "scoop"
	case strings.Contains(normalized, "/chocolatey/"):
		return "choco"
	}
	return ""
}

// OpenURLInBrowser opens url in the system default browser without flashing
// a console window. On Windows the shell association path is
// `cmd /c start "" <url>`; the intermediary cmd.exe must be silent
// (issue #588). The empty title makes start treat the next token as the URL.
func OpenURLInBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = SilentCommand("open", url)
	case "linux":
		cmd = SilentCommand("xdg-open", url)
	case "windows":
		cmd = SilentCommand("cmd", "/c", "start", "", url)
	default:
		return errors.New("Opening a browser is not supported on this platform")
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Failed to open browser: %w", err)
	}
	go cmd.Wait() // reap the launcher
	return nil
}

// isWindowsBatchFile reports whether path names a .cmd or .bat file.
func isWindowsBatchFile(path string) bool {
	ext := strings.ToLower(rustExtension(path))
	return ext == "cmd" || ext == "bat"
}

// hasDirComponent reports whether tool names a path rather than a bare
// program name.
func hasDirComponent(tool string) bool { return filepath.Dir(tool) != "." }
