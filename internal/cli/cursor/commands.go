package cursor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// The Windows install is a `.cmd` shim that starts PowerShell and then Node.
// A cold start can take several seconds, so 5s produced false timeouts.
const authCheckTimeout = 15 * time.Second

const (
	unixInstaller    = "curl -fsSL https://cursor.com/install | bash"
	windowsInstaller = "irm 'https://cursor.com/install?win32=true' | iex"
)

// CLIStatus is the install status of the Cursor CLI.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus is the Cursor login state.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	TimedOut      bool    `json:"timed_out"`
}

// PathDetection describes a Cursor install found on PATH.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

// ModelInfo is one Cursor model.
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"is_default"`
	IsCurrent bool   `json:"is_current"`
}

// InstallCommand is the shell command that installs the Cursor CLI.
type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

func init() {
	core.Command("check_cursor_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (CLIStatus, error) {
		return checkInstalled(rt), nil
	})
	core.Command("detect_cursor_in_path", func(context.Context, *core.Runtime, struct{}) (PathDetection, error) {
		return detectInPath(), nil
	})
	core.Command("check_cursor_cli_auth", func(_ context.Context, rt *core.Runtime, _ struct{}) (AuthStatus, error) {
		return checkAuth(rt), nil
	})
	core.Command("list_cursor_models", func(_ context.Context, rt *core.Runtime, _ struct{}) ([]ModelInfo, error) {
		return listModels(rt)
	})
	core.Command("get_cursor_install_command", func(context.Context, *core.Runtime, struct{}) (InstallCommand, error) {
		if wsl := platform.GetWSLConfig(); wsl.Enabled {
			return installCommand(wsl.Distro, false), nil
		}
		return installCommand("", runtime.GOOS == "windows"), nil
	})
}

// StripANSI removes CSI escape sequences (ESC [ ... final byte) and lone ESC
// characters.
func StripANSI(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\x1b' {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i += 2
			for i < len(runes) && (runes[i] < '@' || runes[i] > '~') {
				i++
			}
		}
	}
	return out.String()
}

func parseVersion(stdout string) *string {
	v := strings.TrimSpace(stdout)
	if v == "" {
		return nil
	}
	v = strings.TrimLeft(v, "v")
	return &v
}

func looksAuthenticated(output string) bool {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "logged in as") {
		return true
	}
	for _, line := range strings.Split(lower, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "✓✔"))
		// `status` has printed both "✓ Login successful!" and "✓ Logged in".
		// Variants of "not logged in" are not success.
		if line == "logged in" ||
			strings.Contains(line, "login success") ||
			(strings.Contains(line, "user email") &&
				strings.Contains(line, "@") &&
				!strings.Contains(line, "not logged in") &&
				!strings.Contains(line, "unknown") &&
				!strings.HasSuffix(line, ":")) {
			return true
		}
	}
	return false
}

func parseModelsOutput(output string) []ModelInfo {
	models := []ModelInfo{}
	for _, line := range strings.Split(StripANSI(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "Available models" ||
			strings.HasPrefix(line, "Loading models") || strings.HasPrefix(line, "Tip:") {
			continue
		}
		id, rest, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		label := strings.TrimSpace(rest)
		isCurrent := strings.Contains(label, "(current)")
		isDefault := strings.Contains(label, "(default)")
		label = strings.ReplaceAll(label, "(current)", "")
		label = strings.TrimSpace(strings.ReplaceAll(label, "(default)", ""))
		models = append(models, ModelInfo{ID: strings.TrimSpace(id), Label: label, IsDefault: isDefault, IsCurrent: isCurrent})
	}
	sortModels(models)
	return models
}

func modelFamilyRank(id string) int {
	switch {
	case strings.HasPrefix(id, "composer-"):
		return 0
	case strings.HasPrefix(id, "gpt-"):
		return 1
	case strings.HasPrefix(id, "claude-"):
		return 2
	default:
		return 3
	}
}

func modelVersionNumbers(id string) []uint32 {
	var nums []uint32
	for _, part := range strings.FieldsFunc(id, func(r rune) bool { return r < '0' || r > '9' }) {
		if n, err := strconv.ParseUint(part, 10, 32); err == nil {
			nums = append(nums, uint32(n))
		}
	}
	return nums
}

// sortModels groups composer, gpt, then claude models, newest version first
// and the fast variant before its base. Other models keep their order last.
func sortModels(models []ModelInfo) {
	slices.SortStableFunc(models, func(a, b ModelInfo) int {
		ra, rb := modelFamilyRank(a.ID), modelFamilyRank(b.ID)
		if ra != rb {
			return ra - rb
		}
		if ra == 3 {
			return 0
		}
		if c := slices.Compare(modelVersionNumbers(b.ID), modelVersionNumbers(a.ID)); c != 0 {
			return c
		}
		return boolRank(strings.HasSuffix(b.ID, "-fast")) - boolRank(strings.HasSuffix(a.ID, "-fast"))
	})
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// output is a finished process. err from run is set only when it could not start.
type output struct {
	stdout, stderr string
	success        bool
}

func run(cmd *exec.Cmd) (output, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return output{}, err
	}
	return output{stdout: stdout.String(), stderr: stderr.String(), success: err == nil}, nil
}

// wslInstalled checks a resolved path (absolute) or tool name inside the distro.
func wslInstalled(distro, tool string) bool {
	if strings.HasPrefix(tool, "/") {
		return platform.WSLFileExecutable(distro, tool)
	}
	return platform.CheckWSLTool(distro, tool)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !wslInstalled(wsl.Distro, binary) {
			return CLIStatus{}
		}
		var version *string
		if v, ok := platform.WSLToolVersion(wsl.Distro, binary); ok {
			version = parseVersion(v)
		}
		return CLIStatus{Installed: true, Version: version, Path: &binary}
	}

	if !platform.Exists(binary) {
		return CLIStatus{}
	}
	var version *string
	out, err := run(platform.CLICommand(binary, "", "--version"))
	switch {
	case err != nil:
		log.Printf("Failed to execute Cursor CLI: %v", err)
	case out.success:
		version = parseVersion(out.stdout)
	default:
		log.Printf("Cursor CLI version command failed: %s", strings.TrimSpace(out.stderr))
	}
	return CLIStatus{Installed: true, Version: version, Path: &binary}
}

func authFailure(msg string) AuthStatus { return AuthStatus{Error: &msg} }

func checkAuth(rt *core.Runtime) AuthStatus {
	wsl := platform.GetWSLConfig()
	binary := ResolveBinary(rt)
	if !wsl.Enabled && !platform.Exists(binary) {
		return authFailure("Cursor CLI not found in PATH")
	}
	if wsl.Enabled && !wslInstalled(wsl.Distro, binary) {
		return authFailure("Cursor CLI not installed inside WSL")
	}

	for _, arg := range []string{"status", "about"} {
		cmd := platform.CLICommand(binary, "", arg)
		res, err := platform.OutputWithTimeout(cmd, authCheckTimeout)
		if err != nil {
			log.Printf("Failed to execute Cursor CLI auth check [%q]: %v", arg, err)
			continue
		}
		if res.TimedOut {
			log.Printf("Cursor CLI auth check [%q] timed out", arg)
			status := authFailure("Cursor auth check timed out. Try again or run `agent login`.")
			status.TimedOut = true
			return status
		}
		cleaned := StripANSI(string(res.Stdout) + "\n" + string(res.Stderr))
		if looksAuthenticated(cleaned) {
			return AuthStatus{Authenticated: true}
		}
		if !cmd.ProcessState.Success() {
			if msg := strings.TrimSpace(cleaned); msg != "" {
				return authFailure(msg)
			}
			return authFailure("Not authenticated. Run `agent login`.")
		}
	}
	return authFailure("Not authenticated. Run `agent login`.")
}

func detectInPath() PathDetection {
	d := platform.DetectCLIInPath(cliToolName, "", "")
	if !d.Found {
		return PathDetection{}
	}
	return PathDetection{
		Found:          true,
		Path:           core.OptionalString(d.Path),
		Version:        parseVersion(d.Version),
		PackageManager: core.OptionalString(d.PackageManager),
	}
}

// debugArgs formats args as a quoted list for error messages, e.g.
// ["--list-models"].
func debugArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = strconv.Quote(a)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func listModels(rt *core.Runtime) ([]ModelInfo, error) {
	wsl := platform.GetWSLConfig()
	binary := ResolveBinary(rt)
	if !wsl.Enabled && !platform.Exists(binary) {
		return nil, errors.New("Cursor CLI not found in PATH")
	}
	if wsl.Enabled && !platform.CheckWSLTool(wsl.Distro, binary) {
		return nil, errors.New("Cursor CLI not installed inside WSL")
	}

	var errs []string
	listed := false
	for _, args := range [][]string{{"models"}, {"--list-models"}} {
		out, err := run(platform.WSLAwareCommand(binary, "", args...))
		if err != nil {
			return nil, fmt.Errorf("Failed to run Cursor models command %s: %v", debugArgs(args), err)
		}
		if !out.success {
			errs = append(errs, fmt.Sprintf("%s: %s", debugArgs(args), strings.TrimSpace(out.stderr)))
			continue
		}
		listed = true
		if models := parseModelsOutput(out.stdout + "\n" + out.stderr); len(models) > 0 {
			return models, nil
		}
		errs = append(errs, debugArgs(args)+": no parseable models")
	}
	if listed {
		return []ModelInfo{{ID: "auto", Label: "Auto"}}, nil
	}
	return nil, fmt.Errorf("Cursor model listing failed. Tried `models` and `--list-models`: %s", strings.Join(errs, "; "))
}

// installCommand returns Cursor's official installer command. A non-empty
// wslDistro runs the Linux installer inside that distro.
func installCommand(wslDistro string, isWindows bool) InstallCommand {
	switch {
	case wslDistro != "":
		return InstallCommand{
			Command:     "wsl.exe",
			Args:        []string{"-d", wslDistro, "--", "bash", "-lc", unixInstaller},
			Description: "Installs Cursor Agent inside your WSL distro using Cursor's official installer",
		}
	case isWindows:
		return InstallCommand{
			Command:     "powershell",
			Args:        []string{"-NoProfile", "-Command", windowsInstaller},
			Description: "Installs Cursor Agent using Cursor's official installer",
		}
	default:
		return InstallCommand{
			Command:     "/bin/sh",
			Args:        []string{"-c", unixInstaller},
			Description: "Installs Cursor Agent using Cursor's official installer",
		}
	}
}
