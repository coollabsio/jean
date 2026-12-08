package proc

import (
	"strings"
	"testing"
)

func TestWSLClaudeScriptDetachesWithSetsid(t *testing.T) {
	script := buildWSLClaudeScript("/usr/bin/claude", []string{"--print", "hello world"},
		"/mnt/c/tmp/input.jsonl", "/mnt/c/tmp/output.jsonl", "/mnt/c/tmp/output.pid",
		[]string{"JEAN_MCP_TOKEN=secret"})

	// New session so Claude survives wsl.exe exiting, detached from stdin.
	if !strings.HasPrefix(script, "setsid sh -c ") {
		t.Fatalf("script must start with setsid: %s", script)
	}
	for _, want := range []string{
		"</dev/null &", "echo $$ >", "cat ", " | ", "env JEAN_MCP_TOKEN=", "secret",
		"/usr/bin/claude", "--print", "hello world", "input.jsonl", "output.jsonl", "2>&1",
		"while [ ! -s '/mnt/c/tmp/output.pid' ]", "cat '/mnt/c/tmp/output.pid'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
	for _, bad := range []string{
		" < '/mnt/c/tmp/input.jsonl'", // Claude --print rejects file stdin
		"echo $!",                     // $! of setsid is a short-lived forking parent
		"exec ",                       // the session shell must stay leader
	} {
		if strings.Contains(script, bad) {
			t.Errorf("script contains %q:\n%s", bad, script)
		}
	}
}

func TestWSLClaudeScriptExactShape(t *testing.T) {
	got := buildWSLClaudeScript("claude", []string{"it's"}, "/i", "/o", "/p", nil)
	want := `setsid sh -c 'echo $$ > '\''/p'\''; cat '\''/i'\'' | '\''claude'\'' '\''it'\''\'\'''\''s'\'' >> '\''/o'\'' 2>&1' </dev/null &
i=0; while [ ! -s '/p' ] && [ $i -lt 40 ]; do sleep 0.05; i=$((i+1)); done
cat '/p'
`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
