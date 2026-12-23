package desktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// launch is one way to start a desktop app (file manager, terminal, editor).
// Plans are pure functions of the OS so every platform's plan is testable.
type launch struct {
	program string
	args    []string
	dir     string
	// silent runs through platform.SilentCommand: Windows `cmd /c` wrappers
	// for .cmd editors must not flash a console.
	silent bool
	// fallback runs when program is not installed (macOS `open -a App`).
	fallback *launch
}

// startLaunch is replaced in tests.
var startLaunch = runLaunch

func runLaunch(l launch) error {
	var cmd *exec.Cmd
	if l.silent {
		cmd = platform.SilentCommand(l.program, l.args...)
	} else {
		cmd = exec.Command(l.program, l.args...)
	}
	cmd.Dir = l.dir
	err := cmd.Start()
	if errors.Is(err, exec.ErrNotFound) && l.fallback != nil {
		return runLaunch(*l.fallback)
	}
	if err != nil {
		return err
	}
	go cmd.Wait() // reap the launcher; the app it starts outlives it
	return nil
}

func isNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// --- file manager ------------------------------------------------------------

func finderLaunch(goos, path string, wsl bool) (launch, error) {
	switch goos {
	case "darwin":
		return launch{program: "open", args: []string{path}}, nil
	case "windows":
		return launch{program: "explorer", args: []string{path}}, nil
	case "linux":
		if wsl {
			return launch{program: "explorer.exe", args: []string{"."}, dir: path}, nil
		}
		return launch{program: "xdg-open", args: []string{path}}, nil
	}
	return launch{}, errors.New("File explorer not supported on this platform")
}

func fileManagerError(goos string, err error) error {
	switch goos {
	case "darwin":
		return fmt.Errorf("Failed to open Finder: %w", err)
	case "windows":
		return fmt.Errorf("Failed to open Explorer: %w", err)
	}
	return fmt.Errorf("Failed to open file manager: %w", err)
}

func openInFileManager(path string) error {
	l, err := finderLaunch(runtime.GOOS, path, platform.IsRunningInWSL())
	if err != nil {
		return err
	}
	if err := startLaunch(l); err != nil {
		return fileManagerError(runtime.GOOS, err)
	}
	return nil
}

// --- terminal ----------------------------------------------------------------

// sshTarget opens the terminal on a remote host (project servers) instead of
// a local directory.
type sshTarget struct {
	User         string
	Host         string
	Port         uint16
	IdentityFile string
	ForwardAgent bool
}

// sshTerminalArgs are the ssh arguments that open a login shell in
// worktreePath on the remote host.
func sshTerminalArgs(t sshTarget, worktreePath string) []string {
	destination := t.Host
	if strings.TrimSpace(t.User) != "" {
		destination = t.User + "@" + t.Host
	}
	args := []string{"-t"}
	if t.ForwardAgent {
		args = append(args, "-A")
	}
	if strings.TrimSpace(t.IdentityFile) != "" {
		args = append(args, "-o", "IdentitiesOnly=yes", "-i", t.IdentityFile)
	}
	if t.Port != 0 && t.Port != 22 {
		args = append(args, "-p", strconv.Itoa(int(t.Port)))
	}
	return append(args, destination, "cd -- "+shellQuote(worktreePath)+` && exec "${SHELL:-/bin/sh}" -l`)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func macTerminalApp(terminal string) string {
	switch terminal {
	case "warp":
		return "Warp"
	case "ghostty":
		return "Ghostty"
	case "iterm2":
		return "iTerm"
	}
	return "Terminal"
}

func macTerminalSSHArgs(application string, sshArgs []string) []string {
	args := []string{"-na", application, "--args"}
	if application == "Ghostty" {
		args = append(args, "-e")
	}
	return append(append(args, "ssh"), sshArgs...)
}

// terminalLaunches returns the launches to try in order; the first that
// starts wins. warpProgram is the resolved Warp executable on Windows.
func terminalLaunches(goos, terminal, worktreePath string, ssh *sshTarget, warpProgram string) ([]launch, error) {
	if terminal == "" {
		terminal = "terminal"
	}
	var sshArgs []string
	if ssh != nil {
		sshArgs = sshTerminalArgs(*ssh, worktreePath)
	}
	switch goos {
	case "darwin":
		app := macTerminalApp(terminal)
		if ssh == nil {
			return []launch{{program: "open", args: []string{"-a", app, worktreePath}}}, nil
		}
		if app == "Terminal" {
			quoted := make([]string, len(sshArgs))
			for i, a := range sshArgs {
				quoted[i] = shellQuote(a)
			}
			command := "ssh " + strings.Join(quoted, " ")
			command = strings.ReplaceAll(strings.ReplaceAll(command, `\`, `\\`), `"`, `\"`)
			script := `tell application "Terminal" to do script "` + command + `"`
			return []launch{{program: "osascript", args: []string{"-e", script}}}, nil
		}
		return []launch{{program: "open", args: macTerminalSSHArgs(app, sshArgs)}}, nil
	case "windows":
		if ssh != nil {
			return []launch{{program: "wt", args: append([]string{"ssh"}, sshArgs...)}}, nil
		}
		switch terminal {
		case "warp":
			if warpProgram == "" {
				return nil, errors.New("Warp not found. Install Warp or choose PowerShell or Windows Terminal.")
			}
			return []launch{{program: warpProgram, dir: worktreePath}}, nil
		case "windows-terminal":
			return []launch{{program: "wt", args: []string{"-d", worktreePath}}}, nil
		}
		set := "Set-Location -LiteralPath '" + strings.ReplaceAll(worktreePath, "'", "''") + "'"
		return []launch{{program: "powershell.exe", args: []string{"-NoExit", "-Command", set}}}, nil
	case "linux":
		if ssh != nil {
			program := "x-terminal-emulator"
			if terminal == "ghostty" {
				program = "ghostty"
			}
			return []launch{{program: program, args: append([]string{"-e", "ssh"}, sshArgs...)}}, nil
		}
		return linuxTerminalCandidates(terminal, worktreePath), nil
	}
	return nil, errors.New("Opening a terminal is not supported on this platform")
}

// linuxTerminalCandidates tries the saved choice first, then the terminals a
// desktop session is likely to have. x-terminal-emulator is Debian's
// alternative and is missing on Arch and Fedora.
func linuxTerminalCandidates(terminal, path string) []launch {
	candidates := []launch{
		{program: "x-terminal-emulator", dir: path},
		{program: "gnome-terminal", args: []string{"--working-directory", path}},
		{program: "konsole", args: []string{"--workdir", path}},
		{program: "alacritty", args: []string{"--working-directory", path}},
		{program: "kitty", args: []string{"--directory", path}},
		{program: "ghostty", dir: path},
		{program: "xterm", args: []string{"-e", "bash", "-c", "cd " + shellQuote(path) + "; exec bash"}},
	}
	if terminal != "kitty" && terminal != "ghostty" {
		return candidates
	}
	for i, c := range candidates {
		if c.program == terminal {
			return append([]launch{c}, append(candidates[:i:i], candidates[i+1:]...)...)
		}
	}
	return candidates
}

func openInTerminal(worktreePath, terminal string, ssh *sshTarget) error {
	warp := ""
	if runtime.GOOS == "windows" && terminal == "warp" && ssh == nil {
		known := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Warp", "warp.exe")
		switch {
		case platform.Exists(known):
			warp = known
		case platform.ExecutableExists("warp"):
			warp = "warp"
		default:
			return fmt.Errorf("Warp not found. Checked: %s and PATH", known)
		}
	}
	launches, err := terminalLaunches(runtime.GOOS, terminal, worktreePath, ssh, warp)
	if err != nil {
		return err
	}
	if runtime.GOOS == "linux" && ssh == nil {
		for _, l := range launches {
			if platform.ExecutableExists(l.program) && startLaunch(l) == nil {
				return nil
			}
		}
		return errors.New("No supported terminal emulator found. Install x-terminal-emulator, gnome-terminal, konsole, alacritty, kitty, ghostty, or xterm.")
	}
	if err := startLaunch(launches[0]); err != nil {
		if terminal == "" {
			terminal = "terminal"
		}
		return formatOpenError(terminal, err)
	}
	return nil
}

// --- editors -----------------------------------------------------------------

func init() {
	preferences.RegisterEditorDetector(func() string {
		return detectEditor(runtime.GOOS, platform.ExecutableExists)
	})
}

// Prefer the previous default when available. macOS apps may have no CLI.
func detectEditor(goos string, executable func(string) bool) string {
	for _, id := range []string{"zed", "vscode", "cursor", "vscodium", "intellij", "xcode"} {
		_, app := editorFor(id)
		if app.macOnly && goos != "darwin" {
			continue
		}
		if executable(app.cli) {
			return id
		}
		if goos == "darwin" && app.macApp != "" {
			bundle := app.macApp + ".app"
			if platform.Exists(filepath.Join("/Applications", bundle)) {
				return id
			}
			if home, err := os.UserHomeDir(); err == nil && platform.Exists(filepath.Join(home, "Applications", bundle)) {
				return id
			}
		}
	}
	return ""
}

// editorApp is how one editor preference launches.
type editorApp struct {
	cli      string // command-line launcher
	macApp   string // macOS app for `open -a` when the CLI is missing ("" = none)
	friendly string // name in error messages
	macOnly  bool
}

func editorFor(editor string) (string, editorApp) {
	switch editor {
	case "zed":
		return editor, editorApp{cli: "zed", macApp: "Zed", friendly: "Zed ('zed')"}
	case "cursor":
		return editor, editorApp{cli: "cursor", macApp: "Cursor", friendly: "Cursor ('cursor')"}
	case "xcode":
		return editor, editorApp{cli: "xed", friendly: "Xcode ('xed')", macOnly: true}
	case "intellij":
		return editor, editorApp{cli: "idea", macApp: "IntelliJ IDEA", friendly: "IntelliJ IDEA ('idea')"}
	case "vscodium":
		return editor, editorApp{cli: "codium", macApp: "VSCodium", friendly: "VSCodium ('codium')"}
	}
	// Anything else, "vscode" included, opens VS Code.
	return "vscode", editorApp{cli: "code", macApp: "Visual Studio Code", friendly: "VS Code ('code')"}
}

// editorLaunch opens a directory or file in editor. fileArgs come from
// editorFileArgs; atLine says they carry a location to jump to.
func editorLaunch(goos, editor string, fileArgs []string, atLine bool) (launch, error) {
	_, app := editorFor(editor)
	if app.macOnly && goos != "darwin" {
		return launch{}, errors.New("Xcode is only available on macOS")
	}
	switch goos {
	case "darwin":
		l := launch{program: app.cli, args: fileArgs}
		if app.macApp != "" {
			l.fallback = &launch{program: "open", args: macOpenAppArgs(app.macApp, fileArgs, atLine)}
		}
		return l, nil
	case "windows":
		// VS Code, Cursor, VSCodium and IntelliJ install .cmd wrappers that
		// CreateProcess cannot run directly.
		if app.cli == "zed" {
			return launch{program: "zed", args: fileArgs}, nil
		}
		return launch{program: "cmd", args: append([]string{"/c", app.cli}, fileArgs...), silent: true}, nil
	}
	return launch{program: app.cli, args: fileArgs}, nil
}

// macOpenAppArgs passes editor arguments through `open -a App --args` only
// when there is a location to jump to; a bare path opens as a document.
func macOpenAppArgs(app string, fileArgs []string, atLine bool) []string {
	if !atLine {
		return append([]string{"-a", app}, fileArgs...)
	}
	return append([]string{"-a", app, "--args"}, fileArgs...)
}

func editorLocation(path string, line, column *uint32) string {
	switch {
	case line != nil && column != nil:
		return fmt.Sprintf("%s:%d:%d", path, *line, *column)
	case line != nil:
		return fmt.Sprintf("%s:%d", path, *line)
	}
	return path
}

// editorFileArgs are the arguments that open path at line:column.
func editorFileArgs(editor, path string, line, column *uint32) []string {
	switch editor {
	case "zed":
		return []string{editorLocation(path, line, column)}
	case "xcode":
		if line != nil {
			return []string{"-l", strconv.FormatUint(uint64(*line), 10), path}
		}
	case "intellij":
		if line != nil {
			return []string{"--line", strconv.FormatUint(uint64(*line), 10), path}
		}
	default:
		if line != nil {
			return []string{"-g", editorLocation(path, line, column)}
		}
	}
	return []string{path}
}

func formatOpenError(app string, err error) error {
	name := app
	switch app {
	case "vscode", "vscodium", "cursor", "zed", "xcode", "intellij":
		_, e := editorFor(app)
		name = e.friendly
	}
	if isNotFound(err) {
		return fmt.Errorf("%s not found. Make sure it is installed and available in your PATH.", name)
	}
	return fmt.Errorf("Failed to open %s: %w", name, err)
}

const jeanJSONTemplate = `{
  "scripts": {
    "setup": null,
    "run": null
  }
}
`

func openWorktreeInEditor(worktreePath, editor string) error {
	if editor == "" {
		editor = "zed"
	}
	// Opening a missing jean.json seeds the template.
	if strings.HasSuffix(worktreePath, "jean.json") && !platform.Exists(worktreePath) {
		_ = os.WriteFile(worktreePath, []byte(jeanJSONTemplate), 0o644)
	}
	l, err := editorLaunch(runtime.GOOS, editor, []string{worktreePath}, false)
	if err != nil {
		return err
	}
	if err := startLaunch(l); err != nil {
		return formatOpenError(editor, err)
	}
	return nil
}

func openFileInEditor(path, editor string, line, column *uint32) error {
	if editor == "" {
		editor = "zed"
	}
	key, _ := editorFor(editor)
	l, err := editorLaunch(runtime.GOOS, editor, editorFileArgs(key, path, line, column), line != nil)
	if err != nil {
		return err
	}
	if err := startLaunch(l); err != nil {
		return formatOpenError(key, err)
	}
	return nil
}
