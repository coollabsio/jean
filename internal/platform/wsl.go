package platform

// WSL (Windows Subsystem for Linux) support. When WSL mode is enabled, CLI
// execution routes through wsl.exe with path translation. Native Windows
// stays the default.

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
)

// WSLConfig is the WSL mode from app preferences. Enabled implies a
// non-blank Distro.
type WSLConfig struct {
	Enabled bool
	Distro  string
}

var wslState struct {
	sync.RWMutex
	config      WSLConfig
	initialized bool
}

func normalizeWSLConfig(enabled bool, distro string) WSLConfig {
	if enabled && strings.TrimSpace(distro) == "" {
		return WSLConfig{}
	}
	return WSLConfig{Enabled: enabled, Distro: distro}
}

// InitWSLConfig sets the WSL config from app preferences at startup.
func InitWSLConfig(enabled bool, distro string) {
	wslState.Lock()
	defer wslState.Unlock()
	wslState.config = normalizeWSLConfig(enabled, distro)
	wslState.initialized = true
}

// UpdateWSLConfig changes the WSL config at runtime (preferences changed). It
// is a no-op before InitWSLConfig.
func UpdateWSLConfig(enabled bool, distro string) {
	wslState.Lock()
	defer wslState.Unlock()
	if wslState.initialized {
		wslState.config = normalizeWSLConfig(enabled, distro)
	}
}

// GetWSLConfig returns the current WSL config.
func GetWSLConfig() WSLConfig {
	wslState.RLock()
	defer wslState.RUnlock()
	return wslState.config
}

// IsRunningInWSL reports whether Jean itself runs inside a WSL distro (Linux
// only).
func IsRunningInWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, interop := os.LookupEnv("WSL_INTEROP")
	_, distro := os.LookupEnv("WSL_DISTRO_NAME")
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return detectWSLRuntime(interop, distro, string(release))
}

func detectWSLRuntime(hasInterop, hasDistroName bool, kernelRelease string) bool {
	return hasInterop || hasDistroName || strings.Contains(strings.ToLower(kernelRelease), "microsoft")
}

// WSLPathValueFlags are CLI flags whose next argument is a filesystem path
// the CLI opens. When the CLI runs inside WSL these must be WSL paths: a
// Windows-form value resolves relative to the Linux cwd and fails.
var WSLPathValueFlags = []string{"--add-dir", "--append-system-prompt-file", "--settings"}

// LooksLikeWindowsPath reports whether value is a UNC (`\\..`) or drive
// (`C:\..`, `C:/..`) path. Other values, such as models or inline --settings
// JSON, are never treated as paths.
func LooksLikeWindowsPath(value string) bool {
	if strings.HasPrefix(value, `\\`) {
		return true
	}
	return len(value) >= 3 && isASCIIAlpha(value[0]) && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

func isASCIIAlpha(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }

// WSLifyPathArgs translates Windows-form values that follow a
// WSLPathValueFlags flag into WSL paths and leaves every other argument
// untouched.
func WSLifyPathArgs(args []string) []string {
	out := make([]string, 0, len(args))
	translateNext := false
	for _, arg := range args {
		if translateNext {
			translateNext = false
			if LooksLikeWindowsPath(arg) {
				out = append(out, WinToWSLPath(arg))
				continue
			}
		}
		if slices.Contains(WSLPathValueFlags, arg) {
			translateNext = true
		}
		out = append(out, arg)
	}
	return out
}

// WinToWSLPath converts a Windows path to a WSL Unix path:
// `\\wsl.localhost\Ubuntu\home\u` and `\\wsl$\Ubuntu\home\u` -> /home/u,
// `C:\Users\foo` -> /mnt/c/Users/foo. Verbatim prefixes (`\\?\`,
// `\\?\UNC\`) are stripped first. Anything else is returned with forward
// slashes.
func WinToWSLPath(path string) string {
	normalized := strings.ReplaceAll(path, `\`, "/")
	if rest, ok := strings.CutPrefix(normalized, "//?/UNC/"); ok {
		normalized = "//" + rest
	} else if rest, ok := strings.CutPrefix(normalized, "//?/"); ok {
		normalized = rest
	}

	for _, prefix := range []string{"//wsl.localhost/", "//wsl$/"} {
		if rest, ok := strings.CutPrefix(normalized, prefix); ok {
			// rest is "<distro>/home/..."; drop the distro name.
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				return rest[i:]
			}
			return "/"
		}
	}

	if len(normalized) >= 3 && isASCIIAlpha(normalized[0]) && normalized[1:3] == ":/" {
		drive := strings.ToLower(normalized[:1])
		return "/mnt/" + drive + "/" + normalized[3:]
	}
	return normalized
}

// WSLToWinPath converts a WSL Unix path to a Windows path:
// /mnt/c/Users/foo -> C:\Users\foo, /home/u -> \\wsl.localhost\<distro>\home\u.
func WSLToWinPath(unixPath, distro string) string {
	if strings.HasPrefix(unixPath, "/mnt/") && len(unixPath) >= 6 {
		drive := strings.ToUpper(unixPath[5:6])
		rest := `\`
		if len(unixPath) > 6 {
			rest = unixPath[6:]
		}
		return drive + ":" + strings.ReplaceAll(rest, "/", `\`)
	}
	return `\\wsl.localhost\` + distro + strings.ReplaceAll(unixPath, "/", `\`)
}

// WSLAwareCommand runs program in cwd ("" for the current directory),
// through `wsl.exe -d <distro> --cd <cwd> -- <program>` when WSL mode is on
// (Windows only).
func WSLAwareCommand(program, cwd string, args ...string) *exec.Cmd {
	config := GetWSLConfig()
	if runtime.GOOS != "windows" || !config.Enabled {
		cmd := SilentCommand(program, args...)
		cmd.Dir = cwd
		return cmd
	}
	wslArgs := []string{"-d", config.Distro}
	if cwd != "" {
		wslArgs = append(wslArgs, "--cd", WinToWSLPath(cwd))
	}
	wslArgs = append(wslArgs, "--", program)
	return SilentCommand("wsl.exe", append(wslArgs, args...)...)
}

// cliLaunchPlan is the program, leading arguments, and working directory a
// CLI command resolves to before the caller's arguments are appended.
type cliLaunchPlan struct {
	Program string
	Args    []string
	Cwd     string
}

// batchLaunch chooses how a Windows .cmd/.bat shim is launched.
//
//   - batchCmdWrap runs `cmd.exe /C <shim> args...` with ordinary argument
//     quoting, so &, | and ^ in an argument act as cmd.exe separators, but
//     arguments may contain newlines. Agent backends pass whole prompts and
//     pretty-printed JSON as arguments to npm shims (pi.cmd), so they need it.
//   - batchEscaped keeps the shim as the program; the command line is built
//     with batch-safe escaping (makeBatCommandLine), which rejects CR/LF. The
//     npm/npx flows pass only package names and paths, so they use it.
type batchLaunch int

const (
	batchCmdWrap batchLaunch = iota
	batchEscaped
)

func planCLILaunch(program, cwd string, isWindows, wslEnabled bool, distro string, batch batchLaunch) cliLaunchPlan {
	if isWindows && wslEnabled {
		args := []string{"-d", distro}
		if cwd != "" {
			args = append(args, "--cd", WinToWSLPath(cwd))
		}
		return cliLaunchPlan{Program: "wsl.exe", Args: append(args, "--", program)}
	}
	if isWindows {
		// An extensionless npm shim is not launchable (os error 193, #265).
		program = PreferWindowsExecutableSibling(program)
		if batch == batchCmdWrap && isWindowsBatchFile(program) {
			return cliLaunchPlan{Program: "cmd.exe", Args: []string{"/C", program}, Cwd: cwd}
		}
	}
	return cliLaunchPlan{Program: program, Cwd: cwd}
}

func planWSLResolvedCLILaunch(program, cwd string, isWindows, wslEnabled bool, distro string) cliLaunchPlan {
	if !isWindows || !wslEnabled {
		return planCLILaunch(program, cwd, isWindows, false, distro, batchCmdWrap)
	}
	args := []string{"-d", distro}
	if cwd != "" {
		args = append(args, "--cd", WinToWSLPath(cwd))
	}
	// npm-installed CLIs use `#!/usr/bin/env node`. A login shell loads the
	// Homebrew/nvm/bun PATH and provider API keys from the user's profile.
	// Appended arguments become positional parameters; `exec "$@"` passes
	// them through without shell interpolation.
	args = append(args, "--exec", "bash", "-lc", `exec "$@"`, "jean-cli", program)
	return cliLaunchPlan{Program: "wsl.exe", Args: args}
}

func commandFromPlan(plan cliLaunchPlan, args []string) *exec.Cmd {
	cmd := newPlanCommand(plan.Program, slices.Concat(plan.Args, args))
	cmd.Dir = plan.Cwd
	return cmd
}

// CLICommand runs a resolved CLI path with args in cwd ("" for the current
// directory). In WSL mode it runs inside the distro. On Windows an
// extensionless npm shim becomes its .exe/.cmd/.bat sibling, and a batch shim
// runs through `cmd.exe /C`, because agent backends pass prompts containing
// newlines.
func CLICommand(program, cwd string, args ...string) *exec.Cmd {
	config := GetWSLConfig()
	return commandFromPlan(planCLILaunch(program, cwd, runtime.GOOS == "windows", config.Enabled, config.Distro, batchCmdWrap), args)
}

// HostCLICommand runs a resolved path on the Windows host, never in WSL. It
// applies CLICommand's shim redirect, but a .cmd/.bat shim gets batch-safe
// argument escaping, so args must not contain CR or LF (Start fails). Use it
// for tools whose arguments are Windows paths, such as
// `npm install --prefix <app data dir>`.
//
// Pass every argument here: for a batch shim the command line is fixed when
// the command is built, so arguments appended to cmd.Args later are ignored.
func HostCLICommand(program, cwd string, args ...string) *exec.Cmd {
	return commandFromPlan(planCLILaunch(program, cwd, runtime.GOOS == "windows", false, "", batchEscaped), args)
}

// WSLResolvedCLICommand runs a WSL-resolved CLI in the user's login
// environment, so npm shims that use `/usr/bin/env node` and provider
// environment variables work. Off WSL it behaves like CLICommand.
func WSLResolvedCLICommand(program, cwd string, args ...string) *exec.Cmd {
	config := GetWSLConfig()
	return commandFromPlan(planWSLResolvedCLILaunch(program, cwd, runtime.GOOS == "windows", config.Enabled, config.Distro), args)
}

// IsWSLUnixPath reports whether path is a Unix absolute path, which only
// exists inside WSL when Jean runs on Windows.
func IsWSLUnixPath(path string) bool { return strings.HasPrefix(path, "/") }

// ResolvedCLIExists reports whether a resolved CLI path or tool name is
// available. In WSL mode it checks inside the distro.
func ResolvedCLIExists(path string) bool {
	if config := GetWSLConfig(); runtime.GOOS == "windows" && config.Enabled {
		if strings.HasPrefix(path, "/") {
			return WSLFileExecutable(config.Distro, path)
		}
		return CheckWSLTool(config.Distro, path)
	}
	return Exists(path)
}

// ResolvedCLICommand runs a resolved CLI path or tool in cwd, through WSL
// when WSL mode is on.
func ResolvedCLICommand(path, cwd string, args ...string) *exec.Cmd {
	return WSLAwareCommand(path, cwd, args...)
}

// WSLDetectPackageManager maps a Unix path inside WSL to the package manager
// that installed it, or "". It inspects the string only.
func WSLDetectPackageManager(unixPath string) string {
	switch {
	case strings.Contains(unixPath, "/homebrew/") || strings.Contains(unixPath, "/linuxbrew/"):
		return "homebrew"
	case strings.Contains(unixPath, "/.bun/"):
		return "bun"
	case strings.Contains(unixPath, "/node_modules/") || strings.Contains(unixPath, "/.npm/"):
		return "npm"
	case strings.Contains(unixPath, "/.cargo/"):
		return "cargo"
	}
	return ""
}

// parseWSLDistroList parses `wsl -l -q` output, which is UTF-16LE on
// Windows (with or without a BOM).
func parseWSLDistroList(stdout []byte) []string {
	var text string
	switch {
	case len(stdout) >= 2 && stdout[0] == 0xFF && stdout[1] == 0xFE:
		text = decodeUTF16LE(stdout[2:])
	case slices.Contains(stdout, 0):
		text = decodeUTF16LE(stdout)
	default:
		text = string(stdout)
	}
	var distros []string
	for _, line := range strings.Split(text, "\n") {
		if name := strings.Trim(strings.TrimSpace(line), "\x00"); name != "" {
			distros = append(distros, name)
		}
	}
	return distros
}

// decodeUTF16LE decodes UTF-16LE bytes; a trailing odd byte is dropped and
// invalid surrogates become U+FFFD.
func decodeUTF16LE(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(units))
}

func selectWSLWhichCandidate(output, jeanManaged string) (string, bool) {
	jeanManaged = strings.TrimSpace(jeanManaged)
	for _, line := range strings.Split(output, "\n") {
		path := strings.TrimSpace(line)
		if path != "" && (jeanManaged == "" || path != jeanManaged) {
			return path, true
		}
	}
	return "", false
}

// buildWSLWhichScript lists tool's executables with `type -P -a`, then the
// common user bin dirs, and prints the first whose real path is not Jean's
// managed binary.
func buildWSLWhichScript(tool, jeanManaged string) string {
	jeanInit := "jean=''; jean_real='';"
	if managed := strings.TrimSpace(jeanManaged); managed != "" {
		jeanInit = fmt.Sprintf(`jean=%s; jean_real=$(readlink -f -- "$jean" 2>/dev/null || printf '%%s' "$jean");`, ShellEscape(managed))
	}
	return jeanInit + ` ` +
		`tool=` + ShellEscape(tool) + `; ` +
		`emit_candidate() { ` +
		`candidate="$1"; ` +
		`[ -n "$candidate" ] || return 0; ` +
		`[ -x "$candidate" ] || return 0; ` +
		`candidate_real=$(readlink -f -- "$candidate" 2>/dev/null || printf '%s' "$candidate"); ` +
		`if [ -z "$jean_real" ] || [ "$candidate_real" != "$jean_real" ]; then printf '%s\n' "$candidate"; exit 0; fi; ` +
		`}; ` +
		`while IFS= read -r candidate; do emit_candidate "$candidate"; done < <(type -P -a "$tool" 2>/dev/null); ` +
		`for dir in "$HOME/.local/bin" "$HOME/.npm-global/bin" "$HOME/.bun/bin"; do emit_candidate "$dir/$tool"; done; ` +
		`exit 1`
}

// wslArchKey maps `uname -m` to the Claude distribution manifest key.
func wslArchKey(uname string) (string, bool) {
	switch strings.TrimSpace(uname) {
	case "x86_64", "amd64":
		return "linux-x64", true
	case "aarch64", "arm64":
		return "linux-arm64", true
	}
	return "", false
}

func wslRemovePathScript(unixPath string) string { return "rm -rf -- " + ShellEscape(unixPath) }

func wslRemoveFileScript(unixPath string) string { return "rm -f -- " + ShellEscape(unixPath) }
