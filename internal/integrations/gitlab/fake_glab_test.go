package gitlab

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

	"github.com/coollabsio/jean/internal/cli/glab"
	"github.com/coollabsio/jean/internal/core"
)

// The fake glab is this test binary, copied to the Jean-managed glab path that
// glab.ResolveBinary returns by default. TestMain runs it in fake mode when it
// is invoked as "glab": it appends the call to calls.jsonl and answers from
// the first rule in rules.json whose Match is a substring of its argv.

const fakeDirEnv = "FAKE_GLAB_DIR"

type fakeRule struct {
	Match  string `json:"match"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Exit   int    `json:"exit"`
}

type fakeCall struct {
	Args       []string `json:"args"`
	GitLabHost string   `json:"gitlabHost"`
	Dir        string   `json:"dir"`
	Stdin      string   `json:"stdin"`
}

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "glab" {
		os.Exit(runFakeGlab(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runFakeGlab(args []string) int {
	dir := os.Getenv(fakeDirEnv)
	cwd, _ := os.Getwd()
	stdin := ""
	for i, a := range args {
		if (a == "--input" || a == "-d") && i+1 < len(args) &&
			(args[i+1] == "-" || args[i+1] == "@-") {
			data, _ := io.ReadAll(os.Stdin)
			stdin = string(data)
			break
		}
	}
	call, _ := json.Marshal(fakeCall{Args: args, GitLabHost: os.Getenv("GITLAB_HOST"), Dir: cwd, Stdin: stdin})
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
		if strings.Contains(joined, r.Match) {
			fmt.Fprint(os.Stdout, r.Stdout)
			fmt.Fprint(os.Stderr, r.Stderr)
			return r.Exit
		}
	}
	fmt.Fprintf(os.Stderr, "fake glab: no rule for %q", joined)
	return 99
}

type fixture struct {
	t     *testing.T
	rt    *core.Runtime
	repo  string
	dir   string
	rules []fakeRule
}

// newFixture makes a runtime with the fake glab installed and a git repo
// whose origin is origin ("" for no origin remote).
func newFixture(t *testing.T, origin string) *fixture {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	installFakeGlab(t, glab.ManagedBinaryPath(rt))

	repo := t.TempDir()
	git(t, repo, "init", "-q")
	if origin != "" {
		git(t, repo, "remote", "add", "origin", origin)
	}
	f := &fixture{t: t, rt: rt, repo: repo, dir: t.TempDir()}
	t.Setenv(fakeDirEnv, f.dir)
	f.writeRules()
	return f
}

func installFakeGlab(t *testing.T, dst string) {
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

// on answers calls whose argv contains match with stdout and exit 0.
func (f *fixture) on(match, stdout string) *fixture {
	f.rules = append(f.rules, fakeRule{Match: match, Stdout: stdout})
	f.writeRules()
	return f
}

// fail answers calls whose argv contains match with stderr and exit 1.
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
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var c fakeCall
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			f.t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

// apiPaths lists "<METHOD> <path>" for every `glab api` call.
func (f *fixture) apiPaths() []string {
	var paths []string
	for _, c := range f.calls() {
		if len(c.Args) >= 4 && c.Args[0] == "api" {
			paths = append(paths, c.Args[2]+" "+c.Args[3])
		}
	}
	return paths
}
