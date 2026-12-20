package proc

import (
	"context"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

func eqArgs(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseEmptyAndWhitespaceIsEmpty(t *testing.T) {
	for _, raw := range []string{"", "   \t "} {
		got, err := ParseExtraArgs(raw)
		if err != nil || len(got) != 0 {
			t.Fatalf("%q: %q %v", raw, got, err)
		}
	}
}

func TestParseSplitsFlagsAndValues(t *testing.T) {
	got, err := ParseExtraArgs("--pure --log-level debug")
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "--pure", "--log-level", "debug")
}

func TestParseHonorsQuotes(t *testing.T) {
	got, err := ParseExtraArgs(`--agent 'my agent' --title="a b"`)
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "--agent", "my agent", "--title=a b")
}

func TestParseRejectsUnmatchedQuote(t *testing.T) {
	_, err := ParseExtraArgs("--agent 'oops")
	if err == nil || err.Error() != "Invalid quoting: missing closing quote" {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRejectsShellMetacharacters(t *testing.T) {
	for _, raw := range []string{"--x a&b", "--x 'a|b'", "--x '%PATH%'", "--x 'a\nb'", "--x '>out'"} {
		if _, err := ParseExtraArgs(raw); err == nil {
			t.Errorf("%q should be rejected", raw)
		}
	}
	_, err := ParseExtraArgs("--x a&b")
	if err == nil || err.Error() != "Argument 'a&b' contains the forbidden character '&'" {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRejectsPositionalAndSeparator(t *testing.T) {
	for _, raw := range []string{"hello", "--flag value extra", "--pure --"} {
		if _, err := ParseExtraArgs(raw); err == nil {
			t.Errorf("%q should be rejected", raw)
		}
	}
}

func TestFilterDropsReservedFlagAndItsValue(t *testing.T) {
	eqArgs(t, FilterExtraArgs([]string{"--output-format", "text", "--verbose"}, nil, model.BackendClaude), "--verbose")
}

func TestFilterDropsFlagJeanAlreadyPasses(t *testing.T) {
	jean := []string{"exec", "--model", "gpt-5", "-"}
	eqArgs(t, FilterExtraArgs([]string{"--model=o3", "--profile", "work"}, jean, model.BackendCodex), "--profile", "work")
}

func TestFilterKeepsRepeatableCodexConfigOverrides(t *testing.T) {
	jean := []string{"exec", "-c", `model_verbosity="low"`}
	eqArgs(t, FilterExtraArgs([]string{"-c", `web_search="live"`}, jean, model.BackendCodex), "-c", `web_search="live"`)
}

func TestBuildOpencodeServeArgsKeepPureAndDropPort(t *testing.T) {
	jean := []string{"serve", "--hostname", "127.0.0.1", "--port", "4096"}
	got, err := BuildExtraArgs("--pure --port 9999", jean, model.BackendOpencode)
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "--pure")
}

func TestBuildClaudeArgsDropPermissionBypass(t *testing.T) {
	got, err := BuildExtraArgs("--dangerously-skip-permissions --model opus --debug api",
		[]string{"--print", "--model", "sonnet"}, model.BackendClaude)
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "--debug", "api")
}

func TestBuildReportsBackendOnInvalidInput(t *testing.T) {
	_, err := BuildExtraArgs("'", nil, model.BackendPi)
	if err == nil || err.Error() != "Invalid extra CLI arguments for pi (Settings > Backends): Invalid quoting: missing closing quote" {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildWithoutPreferenceIsEmpty(t *testing.T) {
	got, err := BuildExtraArgs("", nil, model.BackendCursor)
	if err != nil || len(got) != 0 {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAntigravityDropsResumeAliasesAndPrint(t *testing.T) {
	user := []string{"-r", "abc", "--resume=x", "--print", "--input-format", "stream-json", "--add-dir", "/p"}
	eqArgs(t, FilterExtraArgs(user, nil, model.BackendAntigravity), "--add-dir", "/p")
}

func TestEveryBackendHasReservedFlags(t *testing.T) {
	for _, b := range model.Backends {
		if len(reservedFlags[b]) == 0 {
			t.Errorf("backend %s has no reserved flags", b)
		}
	}
}

func TestSpliceInsertsAfterSubcommand(t *testing.T) {
	args := []string{"exec", "--json", "--model", "gpt-5.4", "-"}
	got, err := SpliceExtraArgs(`--profile work -c 'web_search="live"' --sandbox danger-full-access --model o3`,
		model.BackendCodex, args, 1)
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "exec", "--profile", "work", "-c", `web_search="live"`, "--json", "--model", "gpt-5.4", "-")
	eqArgs(t, args, "exec", "--json", "--model", "gpt-5.4", "-") // input not mutated
}

func newRuntimeWithExtraArgs(t *testing.T, extra map[string]string) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	p := preferences.Default()
	p.CLIExtraArgs = extra
	if err := preferences.Save(context.Background(), rt, p); err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestExtraArgsReadPreferences(t *testing.T) {
	rt := newRuntimeWithExtraArgs(t, map[string]string{"opencode": "--pure --port 1", "pi": "'"})

	got, err := ExtraArgsFor(rt, model.BackendOpencode, []string{"serve"})
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, got, "--pure")

	cmd := exec.Command("opencode", "serve", "--hostname", "127.0.0.1")
	if err := ApplyExtraArgs(rt, model.BackendOpencode, cmd); err != nil {
		t.Fatal(err)
	}
	eqArgs(t, cmd.Args, "opencode", "serve", "--hostname", "127.0.0.1", "--pure")

	args, err := InsertExtraArgs(rt, model.BackendOpencode, []string{"serve", "--hostname", "h"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	eqArgs(t, args, "serve", "--pure", "--hostname", "h")

	if got, err := ExtraArgsFor(rt, model.BackendClaude, nil); err != nil || len(got) != 0 {
		t.Fatalf("unset backend: %q %v", got, err)
	}
	if _, err := ExtraArgsFor(rt, model.BackendPi, nil); err == nil || !strings.Contains(err.Error(), "for pi") {
		t.Fatalf("invalid pi preference: %v", err)
	}
}

func TestSplitShellWordsMatchesShellWordsCrate(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{`a b  c`, []string{"a", "b", "c"}},
		{`'a b'"c d"e`, []string{"a bc de"}},
		{`a\ b`, []string{"a b"}},
		{`"a\"b\$c\d"`, []string{`a"b$c\d`}},
		{"a\\\nb", []string{"ab"}},
		{"a #comment\nb", []string{"a", "b"}},
		{"a#b", []string{"a#b"}},
		{`trailing\`, []string{`trailing\`}},
		{`\`, []string{`\`}},
		{`''`, []string{""}},
		{"", nil},
	} {
		got, err := splitShellWords(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("split(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{`'a`, `"a`, `"a\`} {
		if _, err := splitShellWords(bad); err == nil {
			t.Errorf("split(%q) should fail", bad)
		}
	}
}

func TestKiroDropsEngineAuthTrustAndACPOwnedFlags(t *testing.T) {
	jean := []string{"acp", "--agent-engine=v3", "--auth-method=cli"}
	for raw, want := range map[string][]string{
		"--agent-engine v2 --auth-method=client --verbose --model x":        {"--verbose"},
		"--agent dev --model=x --effort high --verbose":                     {"--verbose"},
		"--authMethod client -a --trust-all-tools --trust-tools fs_read -v": {"-v"},
		"--login --workspace-trust untrusted":                               {"--workspace-trust", "untrusted"},
		"-av -va -vv":                                                       {"-vv"},
	} {
		got, err := BuildExtraArgs(raw, jean, model.BackendKiro)
		if err != nil {
			t.Fatal(err)
		}
		eqArgs(t, got, want...)
	}
}

func TestShortTokensWithAttachedValuesAreNotScannedOutsideKiro(t *testing.T) {
	// Codex reserves -o and -s; -cmodel=x is -c with a value, not a cluster.
	eqArgs(t, FilterExtraArgs([]string{"-cmodel=x"}, nil, model.BackendCodex), "-cmodel=x")
}
