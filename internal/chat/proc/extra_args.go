package proc

import (
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// User-defined extra CLI arguments per backend (issue #335), for example
// `opencode --pure`. The preference is one string per backend in
// AppPreferences.CLIExtraArgs, keyed by the backend name. It is split with
// shell-words rules and passed as separate argv items, never as a shell
// string. Jean's own flags win. See docs/developer/cli-extra-args.md.

// forbiddenChars are cmd.exe operators. On Windows, npm .cmd shims run
// through `cmd.exe /C`, so these must never reach argv.
const forbiddenChars = "&|^<>%\r\n\x00"

// reservedFlags are the flags Jean controls per backend. A user value would
// change the output format Jean parses, bypass the execution mode, or break
// the session and transport wiring, so they are always dropped.
var reservedFlags = map[model.Backend][]string{
	model.BackendClaude: {
		"-p", "--print", "--output-format", "--input-format", "--json-schema",
		"--replay-user-messages", "--include-partial-messages", "-r", "--resume",
		"-c", "--continue", "--session-id", "--fork-session", "--permission-mode",
		"--dangerously-skip-permissions", "--allow-dangerously-skip-permissions",
		"--permission-prompt-tool",
	},
	model.BackendCodex: {
		"--json", "--experimental-json", "--output-schema", "-o", "--output-last-message",
		"-s", "--sandbox", "-a", "--ask-for-approval", "--full-auto",
		"--dangerously-bypass-approvals-and-sandbox", "--yolo", "--listen",
		"--print-startup-config", "--startup-sign-out",
	},
	model.BackendOpencode: {"--hostname", "--port", "--stdio", "--service", "--cors"},
	model.BackendCursor: {
		"-p", "--print", "--output-format", "--stream-partial-output", "--resume",
		"-f", "--force", "--yolo", "--mode", "--sandbox", "--trust", "--workspace",
	},
	model.BackendPi: {"--mode", "-p", "--print", "--session", "--no-session", "--continue", "-c"},
	model.BackendCommandcode: {
		"-p", "--print", "--output-format", "--resume", "--continue", "--yolo",
		"--auto-accept", "--dangerously-skip-permissions", "--permission-mode",
	},
	model.BackendGrok: {
		"-p", "--print", "--output-format", "--resume", "--yolo", "--permission-mode",
		"--sandbox", "--always-approve", "--cwd", "--prompt-file", "--no-plan",
		"--leader", "--no-leader",
	},
	model.BackendKimi: {
		"--print", "--output-format", "--input-format", "--yolo", "--yes", "-y",
		"--session", "--continue",
	},
	model.BackendDevin: {
		"-p", "--print", "--output-format", "--permission-mode",
		"--dangerously-skip-permissions", "--resume", "--continue", "--cloud",
	},
	// From `agy --help` (agy 1.5.22).
	model.BackendAntigravity: {
		"-p", "--print", "--prompt", "--input-format", "--output-format", "--mode", "--sandbox",
		"--dangerously-skip-permissions", "-r", "--resume", "--conversation", "--json-schema",
	},
	// From `kiro-cli acp --help` (kiro-cli 3.9.0). The trust flags bypass
	// Jean's permission prompts. Jean sets the agent, model and effort over
	// ACP: `--agent` fails the V3 spawn, `--model` and `--effort` would be
	// overridden. `--login` logs in and exits instead of serving ACP.
	model.BackendKiro: {
		"acp", "--agent-engine", "--auth-method", "--authMethod", "-a",
		"--trust-all-tools", "--trust-tools", "--agent", "--model", "--effort",
		"--login",
	},
	// From the Copilot CLI command reference (copilot 1.0.124). Jean serves
	// ACP over stdio and sets mode, permissions, model and effort over ACP;
	// the allow-all flags bypass Jean's permission prompts.
	model.BackendCopilot: {
		"--acp", "--stdio", "--port", "-p", "--prompt", "--output-format",
		"--resume", "--continue", "--mode", "--plan", "--autopilot",
		"--allow-all", "--allow-all-tools", "--allow-all-paths", "--allow-all-urls",
		"--yolo", "--model", "--effort", "--reasoning-effort",
	},
	model.BackendMuse: {
		"--json", "--permission-profile", "--output-schema", "--trust-workspace",
		"--disable-request-user-input", "--disable-sandbox", "--yolo",
	},
}

// repeatableFlags are flags a CLI accepts many times, where a user value
// does not replace Jean's. Codex `-c key=value` overrides apply in order and
// Jean's come after the user's, so Jean still wins for the same key.
var repeatableFlags = map[model.Backend][]string{
	model.BackendClaude: {"--add-dir", "--allowedTools", "--disallowedTools"},
	model.BackendCodex:  {"-c", "--config", "--enable", "--disable"},
	model.BackendMuse:   {"-c", "--config"},
}

func isFlag(token string) bool { return len(token) > 1 && token[0] == '-' }

func flagName(token string) string {
	name, _, _ := strings.Cut(token, "=")
	return name
}

// ParseExtraArgs splits the preference string with shell-words rules and
// validates it. Only flags are accepted; a bare word is allowed only as the
// value directly after a flag (`--log-level debug`), so a user value can
// never become the prompt or a subcommand.
func ParseExtraArgs(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	tokens, err := splitShellWords(raw)
	if err != nil {
		return nil, fmt.Errorf("Invalid quoting: %w", err)
	}
	previousWasFlag := false
	for _, token := range tokens {
		if i := strings.IndexAny(token, forbiddenChars); i >= 0 {
			c, _ := utf8.DecodeRuneInString(token[i:])
			return nil, fmt.Errorf("Argument '%s' contains the forbidden character '%c'", token, c)
		}
		switch {
		case token == "--":
			return nil, errors.New("The '--' separator is not allowed")
		case isFlag(token):
			previousWasFlag = true
		case previousWasFlag:
			previousWasFlag = false
		default:
			return nil, fmt.Errorf("Argument '%s' must be a flag (start with '-') or the value of the flag before it", token)
		}
	}
	return tokens, nil
}

// FilterExtraArgs removes the user flags Jean must control: reserved flags,
// and flags Jean already passes in jeanArgs unless they are repeatable. A
// dropped flag also drops its bare value (`--model x` drops both).
func FilterExtraArgs(user, jeanArgs []string, backend model.Backend) []string {
	reserved, repeatable := reservedFlags[backend], repeatableFlags[backend]
	var jeanFlags []string
	for _, arg := range jeanArgs {
		if isFlag(arg) {
			jeanFlags = append(jeanFlags, flagName(arg))
		}
	}
	kept := make([]string, 0, len(user))
	dropping := false
	for _, token := range user {
		if !isFlag(token) {
			if !dropping {
				kept = append(kept, token)
			}
			dropping = false
			continue
		}
		name := flagName(token)
		dropping = slices.Contains(reserved, name) ||
			(slices.Contains(jeanFlags, name) && !slices.Contains(repeatable, name)) ||
			(backend == model.BackendKiro && clusterHasReserved(name, reserved))
		if dropping {
			log.Printf("Ignoring extra %s CLI argument '%s': Jean controls this flag", backend, name)
		} else {
			kept = append(kept, token)
		}
	}
	return kept
}

// clusterHasReserved reports a single-dash cluster (`-av`) that holds a
// reserved short flag (`-a`). Only Kiro is scanned: its short flags take no
// value. Other CLIs attach values to short flags (Codex `-ckey=value`).
func clusterHasReserved(name string, reserved []string) bool {
	cluster, ok := strings.CutPrefix(name, "-")
	if !ok || strings.HasPrefix(cluster, "-") || len(cluster) < 2 {
		return false
	}
	for _, c := range cluster {
		if slices.Contains(reserved, "-"+string(c)) {
			return true
		}
	}
	return false
}

// BuildExtraArgs parses and filters a raw preference value ("" when unset)
// for one spawn.
func BuildExtraArgs(raw string, jeanArgs []string, backend model.Backend) ([]string, error) {
	user, err := ParseExtraArgs(raw)
	if err != nil {
		return nil, fmt.Errorf("Invalid extra CLI arguments for %s (Settings > Backends): %w", backend, err)
	}
	return FilterExtraArgs(user, jeanArgs, backend), nil
}

// ExtraArgsFor returns the user's extra args for backend, filtered against
// jeanArgs (the args Jean passes on this spawn). An invalid preference is an
// error, so the run fails clearly instead of running without the flags.
func ExtraArgsFor(rt *core.Runtime, backend model.Backend, jeanArgs []string) ([]string, error) {
	raw, err := rawExtraArgs(rt, backend)
	if err != nil {
		return nil, err
	}
	return BuildExtraArgs(raw, jeanArgs, backend)
}

// ApplyExtraArgs appends the user's extra args to cmd, filtered against the
// args already on it. Call it after Jean's flags; on CLIs with a trailing
// positional prompt, call it before that positional.
func ApplyExtraArgs(rt *core.Runtime, backend model.Backend, cmd *exec.Cmd) error {
	extra, err := ExtraArgsFor(rt, backend, cmd.Args[1:])
	if err != nil {
		return err
	}
	cmd.Args = append(cmd.Args, extra...)
	return nil
}

// InsertExtraArgs returns args with the user's extra args inserted at index
// (after a subcommand such as `exec`), so Jean's later flags are parsed after
// the user's.
func InsertExtraArgs(rt *core.Runtime, backend model.Backend, args []string, index int) ([]string, error) {
	raw, err := rawExtraArgs(rt, backend)
	if err != nil {
		return nil, err
	}
	return SpliceExtraArgs(raw, backend, args, index)
}

// SpliceExtraArgs is the pure part of InsertExtraArgs.
func SpliceExtraArgs(raw string, backend model.Backend, args []string, index int) ([]string, error) {
	extra, err := BuildExtraArgs(raw, args, backend)
	if err != nil {
		return nil, err
	}
	return slices.Insert(slices.Clone(args), index, extra...), nil
}

func rawExtraArgs(rt *core.Runtime, backend model.Backend) (string, error) {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return "", err
	}
	return prefs.CLIExtraArgs[backend.String()], nil
}
