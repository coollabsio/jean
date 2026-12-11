package terminal

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

// launch is the process a terminal runs: argv, working directory ("" for
// the current one) and environment entries added to Jean's own.
type launch struct {
	argv []string
	dir  string
	env  []string
}

// jeanSessionIDEnv is the environment variable the Jean MCP server reads to
// find the session of a native CLI running in a terminal.
const jeanSessionIDEnv = "JEAN_SESSION_ID"

// effectivePTYSize normalizes cols/rows before the PTY opens.
// Degenerate sizes (< 2) become 80x24. Command PTYs floor at 80x24 so TUI
// CLIs get a usable viewport even when the frontend fit ran during a dialog
// zoom-in (issue #624).
func effectivePTYSize(cols, rows uint16, isCommand bool) (uint16, uint16) {
	clamp := func(v, fallback uint16) uint16 {
		if v < 2 {
			return fallback
		}
		if isCommand {
			return max(v, fallback)
		}
		return v
	}
	return clamp(cols, 80), clamp(rows, 24)
}

// buildLaunch is the command spawn_terminal runs. Unix runs commands through
// the user's interactive login shell, so version managers and PATH entries
// such as ~/.bun/bin work. Windows runs structured commands directly, so
// PowerShell does not rewrite quoted paths. WSL mode routes through wsl.exe.
// customShell (the terminal_shell preference, nil when unset) replaces the
// shell of a plain terminal, also in WSL mode. Commands keep the default
// shell: a custom shell may not accept `-l -i -c` or `-Command`.
func buildLaunch(worktreePath string, command *string, commandArgs []string, sessionID *string, customShell []string) (launch, error) {
	cwd := worktreePath
	if info, err := os.Stat(worktreePath); err != nil || !info.IsDir() {
		cwd = os.TempDir()
	}
	shell := platform.GetDefaultShell()
	wsl := platform.WSLConfig{}
	if runtime.GOOS == "windows" {
		wsl = platform.GetWSLConfig()
	}
	if command != nil && *command == "" {
		return launch{}, errors.New("Command is empty")
	}

	var l launch
	switch {
	case command == nil && customShell != nil:
		l.argv = customShell
	case wsl.Enabled && command != nil && commandArgs != nil:
		l.argv = append([]string{"wsl.exe"}, wslExecArgs(wsl.Distro, cwd, *command, commandArgs)...)
	case wsl.Enabled && command != nil:
		l.argv = []string{"wsl.exe", "-d", wsl.Distro, "--cd", platform.WinToWSLPath(cwd), "--", "sh", "-c", *command}
	case wsl.Enabled:
		l.argv = []string{"wsl.exe", "-d", wsl.Distro, "--cd", platform.WinToWSLPath(cwd)}
	case command != nil && runtime.GOOS != "windows":
		l.argv = unixShellCommand(shell, *command, commandArgs)
	case command != nil && commandArgs != nil:
		argv, err := windowsDirectCommand(*command, commandArgs)
		if err != nil {
			return launch{}, err
		}
		l.argv = argv
	case command != nil:
		l.argv = []string{shell, "-Command", *command}
	default:
		l.argv = []string{shell}
	}

	// WSL mode sets the directory with --cd.
	if !wsl.Enabled || customShell != nil {
		l.dir = cwd
	}
	l.env = []string{"TERM=xterm-256color", "COLORTERM=truecolor"}
	if runtime.GOOS != "windows" {
		l.env = append(l.env, localeOverrides(currentParentLocale())...)
	}
	l.env = append(l.env, "JEAN_WORKTREE_PATH="+worktreePath)
	if sessionID != nil {
		l.env = append(l.env, jeanSessionIDEnv+"="+*sessionID)
	}
	return l, nil
}

// unixShellCommand is `<shell> -l -i -c <command>`. With structured args,
// the command and each arg are shell-quoted.
func unixShellCommand(shell, command string, args []string) []string {
	line := command
	if args != nil {
		quoted := make([]string, 0, len(args)+1)
		for _, part := range append([]string{command}, args...) {
			quoted = append(quoted, platform.ShellEscape(part))
		}
		line = strings.Join(quoted, " ")
	}
	return []string{shell, "-l", "-i", "-c", line}
}

func windowsDirectCommand(command string, args []string) ([]string, error) {
	if strings.HasPrefix(command, "/") {
		if _, err := os.Stat(command); err != nil {
			return nil, fmt.Errorf("Binary not found: %s", command)
		}
	}
	// Extensionless npm shims are not valid Win32 images (os error 193).
	resolved := platform.PreferWindowsExecutableSibling(command)
	argv := []string{resolved}
	if isWindowsBatchFile(resolved) {
		argv = []string{"cmd.exe", "/C", resolved}
	}
	return append(argv, args...), nil
}

// wslExecArgs are the wsl.exe arguments for a structured command in the
// distro. Exec mode splits argv with CommandLineToArgvW instead of handing
// the rest of the line to `$SHELL -c`, which would lose backslashes in
// Windows paths; the login-shell wrapper passes args through "$@" untouched.
// Same shape as platform's WSL-resolved CLI launch plan.
func wslExecArgs(distro, cwd, command string, args []string) []string {
	out := []string{"-d", distro}
	if cwd != "" {
		out = append(out, "--cd", platform.WinToWSLPath(cwd))
	}
	out = append(out, "--exec", "bash", "-lc", `exec "$@"`, "jean-cli", command)
	return append(out, platform.WSLifyPathArgs(args)...)
}

// isWindowsBatchFile reports a .cmd/.bat extension, case-insensitively.
func isWindowsBatchFile(path string) bool {
	base := path[strings.LastIndexAny(path, `/\`)+1:]
	dot := strings.LastIndex(base, ".")
	if dot <= 0 {
		return false
	}
	ext := strings.ToLower(base[dot+1:])
	return ext == "cmd" || ext == "bat"
}

type parentLocale struct {
	lang, lcAll, lcCtype string // "" when unset or empty
}

func currentParentLocale() parentLocale {
	return parentLocale{lang: os.Getenv("LANG"), lcAll: os.Getenv("LC_ALL"), lcCtype: os.Getenv("LC_CTYPE")}
}

func defaultUTF8Locale() string {
	if runtime.GOOS == "darwin" {
		return "en_US.UTF-8"
	}
	return "C.UTF-8"
}

func localeIsUTF8(value string) bool {
	v := strings.ToLower(value)
	return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
}

// localeOverrides sets LC_CTYPE to a UTF-8 locale when the parent's locale
// is not UTF-8 and LC_ALL / LC_CTYPE are not set explicitly.
func localeOverrides(p parentLocale) []string {
	if localeIsUTF8(p.lcAll) || localeIsUTF8(p.lcCtype) || localeIsUTF8(p.lang) {
		return nil
	}
	if p.lcAll != "" || p.lcCtype != "" {
		return nil
	}
	return []string{"LC_CTYPE=" + defaultUTF8Locale()}
}
