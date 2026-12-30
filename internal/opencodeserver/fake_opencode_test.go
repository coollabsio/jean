package opencodeserver

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// The test binary doubles as a fake `opencode` CLI. A wrapper script execs it
// with FAKE_OPENCODE=1; the env vars below pick the behavior.
const (
	envFake    = "FAKE_OPENCODE"
	envVersion = "FAKE_OPENCODE_VERSION" // `--version` output; "2" in it serves the 2.x API
	envRecord  = "FAKE_OPENCODE_RECORD"  // file that gets one JSON line per `serve`
	envCrash   = "FAKE_OPENCODE_CRASH"   // print to stderr and exit instead of serving
	envUsage   = "FAKE_OPENCODE_USAGE"   // body of the 2.x usage limits route
)

func TestMain(m *testing.M) {
	if os.Getenv(envFake) == "1" {
		os.Exit(runFakeOpenCode(os.Args[1:]))
	}
	os.Exit(m.Run())
}

type serveRecord struct {
	PID      int      `json:"pid"`
	Args     []string `json:"args"`
	Config   *string  `json:"config"`
	Password string   `json:"password"`
}

func runFakeOpenCode(args []string) int {
	version := os.Getenv(envVersion)
	if version == "" {
		version = "1.19.5"
	}
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println(version)
		return 0
	}
	if len(args) == 0 || args[0] != "serve" {
		return 2
	}
	if path := os.Getenv(envRecord); path != "" {
		record := serveRecord{PID: os.Getpid(), Args: args, Password: os.Getenv(serverPasswordEnv)}
		if config, ok := os.LookupEnv(configContentEnv); ok {
			record.Config = &config
		}
		data, _ := json.Marshal(record)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.Write(append(data, '\n'))
			_ = f.Close()
		}
	}
	if msg := os.Getenv(envCrash); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	var host, port string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--hostname":
			host = args[i+1]
		case "--port":
			port = args[i+1]
		}
	}
	v2 := strings.Contains(version, "v2")
	fmt.Println("opencode server listening")
	if err := http.ListenAndServe(net.JoinHostPort(host, port), fakeHandler(v2, os.Getenv(serverPasswordEnv))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// fakeHandler answers like OpenCode: 1.x serves JSON health; 2.x serves HTML
// there and a Basic-auth protected /api/info.
func fakeHandler(v2 bool, password string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/global/health", func(w http.ResponseWriter, _ *http.Request) {
		if v2 {
			_, _ = w.Write([]byte("<!doctype html><html></html>"))
			return
		}
		_, _ = w.Write([]byte(`{"healthy":true,"version":"1.19.5"}`))
	})
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		if !v2 {
			http.NotFound(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != Username || pass != password {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"_tag":"UnauthorizedError"}`))
			return
		}
		_, _ = w.Write([]byte(`{"version":"2.3.0","pid":1}`))
	})
	mux.HandleFunc(usageLimitsPath, func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); !v2 || user != Username || pass != password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(os.Getenv(envUsage)))
	})
	return mux
}

// fixture is one isolated Jean: data dir, fake CLI, and a manager on a free
// loopback port.
type fixture struct {
	t      *testing.T
	rt     *core.Runtime
	m      *manager
	record string
}

func newFixture(t *testing.T, version string) *fixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	cli := filepath.Join(binDir, "opencode")
	script := "#!/bin/sh\nexec " + shellQuote(exe) + " \"$@\"\n"
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, rt: rt, record: filepath.Join(binDir, "serves.jsonl")}
	t.Setenv(envFake, "1")
	t.Setenv(envVersion, version)
	t.Setenv(envRecord, f.record)
	t.Setenv(envCrash, "")
	t.Setenv(serverPasswordEnv, "")
	os.Unsetenv(serverPasswordEnv)
	f.m = f.newManager(freePort(t), cli)
	return f
}

// newManager is a second Jean process sharing the data dir and port.
func (f *fixture) newManager(port int, cli string) *manager {
	m := &manager{
		hostname:      defaultHostname,
		port:          port,
		idleTimeout:   time.Hour,
		startAttempts: 50,
		resolveBinary: func(*core.Runtime) string { return cli },
	}
	f.t.Cleanup(func() { m.stop() })
	return m
}

func (f *fixture) writePreferences(json string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.rt.DataDir, "preferences.json"), []byte(json), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) serves() []serveRecord {
	f.t.Helper()
	data, err := os.ReadFile(f.record)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var out []serveRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r serveRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			f.t.Fatalf("bad record %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

func (f *fixture) pidFile() (pidRecord, bool) {
	return readPIDFile(filepath.Join(f.rt.DataDir, pidFileName))
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
