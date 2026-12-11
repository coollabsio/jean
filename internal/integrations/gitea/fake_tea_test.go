package gitea

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
)

// The fake tea is this test binary, copied to the Jean-managed tea path that
// tea.ResolveBinary returns by default. TestMain runs it in fake mode when it
// is invoked as "tea": it appends the call to calls.jsonl and answers from
// the first rule in rules.json whose Match is a substring of its argv. Like
// `tea api -i`, it writes the status line and headers to stderr and the body
// to stdout, and exits 0 whatever the status.

const fakeDirEnv = "FAKE_TEA_DIR"

type fakeRule struct {
	Match   string            `json:"match"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Stderr  string            `json:"stderr"` // replaces the status line: tea failed
	Exit    int               `json:"exit"`
}

type fakeCall struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
	Dir   string   `json:"dir"`
}

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "tea" {
		os.Exit(runFakeTea(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runFakeTea(args []string) int {
	dir := os.Getenv(fakeDirEnv)
	cwd, _ := os.Getwd()
	stdin := ""
	if len(args) >= 2 && args[len(args)-2] == "@-" {
		data, _ := io.ReadAll(os.Stdin)
		stdin = string(data)
	}
	call, _ := json.Marshal(fakeCall{Args: args, Stdin: stdin, Dir: cwd})
	f, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 98
	}
	fmt.Fprintf(f, "%s\n", call)
	f.Close()

	var rules []fakeRule
	data, _ := os.ReadFile(filepath.Join(dir, "rules.json"))
	_ = json.Unmarshal(data, &rules)
	joined := strings.Join(args, " ")
	for _, r := range rules {
		if !strings.Contains(joined, r.Match) {
			continue
		}
		if r.Stderr != "" {
			fmt.Fprint(os.Stderr, r.Stderr)
			return r.Exit
		}
		fmt.Fprintf(os.Stderr, "HTTP/1.1 %d Status\n", r.Status)
		for k, v := range r.Headers {
			fmt.Fprintf(os.Stderr, "%s: %s\n", k, v)
		}
		fmt.Fprintln(os.Stderr)
		fmt.Fprint(os.Stdout, r.Body)
		return 0
	}
	fmt.Fprintf(os.Stderr, "fake tea: no rule for %q", joined)
	return 99
}

type fixture struct {
	t     *testing.T
	rt    *core.Runtime
	repo  string
	dir   string
	rules []fakeRule
}

// newFixture makes a runtime with the fake tea installed, an empty tea
// config, and a git repo whose origin is origin.
func newFixture(t *testing.T, origin string) *fixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	installFakeTea(t, tea.ManagedBinaryPath(rt))
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	git(t, repo, "remote", "add", "origin", origin)
	f := &fixture{t: t, rt: rt, repo: repo, dir: t.TempDir()}
	t.Setenv(fakeDirEnv, f.dir)
	f.writeRules()
	return f
}

// withTeaLogins writes tea's config.yml.
func (f *fixture) withTeaLogins(yaml string) *fixture {
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "tea", "config.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return f
}

func installFakeTea(t *testing.T, dst string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, src); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// on answers requests whose argv contains match.
func (f *fixture) on(match string, status int, body string, headers ...string) *fixture {
	h := map[string]string{}
	for i := 0; i+1 < len(headers); i += 2 {
		h[headers[i]] = headers[i+1]
	}
	f.rules = append(f.rules, fakeRule{Match: match, Status: status, Body: body, Headers: h})
	f.writeRules()
	return f
}

// fail makes tea fail before any request, printing stderr.
func (f *fixture) fail(match, stderr string) *fixture {
	f.rules = append(f.rules, fakeRule{Match: match, Stderr: stderr, Exit: 1})
	f.writeRules()
	return f
}

func (f *fixture) writeRules() {
	data, _ := json.Marshal(f.rules)
	if err := os.WriteFile(filepath.Join(f.dir, "rules.json"), data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) calls() []fakeCall {
	f.t.Helper()
	file, err := os.Open(filepath.Join(f.dir, "calls.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	var calls []fakeCall
	sc := bufio.NewScanner(file)
	sc.Buffer(nil, 1<<22)
	for sc.Scan() {
		var c fakeCall
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			f.t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

// requests lists "<METHOD> <endpoint>" for every `tea api` call.
func (f *fixture) requests() []string {
	var out []string
	for _, c := range f.calls() {
		n := len(c.Args)
		for i, a := range c.Args {
			if a == "-X" && i+1 < n {
				out = append(out, c.Args[i+1]+" "+c.Args[n-1])
			}
		}
	}
	return out
}
