package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

func reset(t *testing.T) {
	t.Helper()
	wipe := func() {
		cacheMu.Lock()
		cache = map[cacheKey]*cacheEntry{}
		refreshers = map[string]Refresher{}
		cacheMu.Unlock()
		loginMu.Lock()
		listServers = nil
		loginBinaries = map[string]LoginBinary{}
		loginMu.Unlock()
	}
	wipe()
	t.Cleanup(wipe)
}

// newRuntime returns a runtime and a function that counts the
// cache:invalidate events it emitted.
func newRuntime(t *testing.T) (*core.Runtime, func() int) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	invalidations := 0
	rt.Subscribe(func(name string, payload json.RawMessage) {
		if name == "cache:invalidate" && string(payload) == `{"keys":["mcp-servers"]}` {
			mu.Lock()
			invalidations++
			mu.Unlock()
		}
	})
	return rt, func() int {
		mu.Lock()
		defer mu.Unlock()
		return invalidations
	}
}

func status(s HealthStatus) *HealthStatus { return &s }

func TestJSONShapesMatchRust(t *testing.T) {
	data, _ := json.Marshal(HealthResult{Statuses: map[string]HealthStatus{"a": NeedsAuthentication}})
	if string(data) != `{"statuses":{"a":"needsAuthentication"}}` {
		t.Fatalf("HealthResult = %s", data)
	}
	data, _ = json.Marshal(ServerInfo{Name: "n", Config: json.RawMessage(`{}`), Scope: "user", Backend: "claude"})
	if string(data) != `{"name":"n","config":{},"scope":"user","disabled":false,"backend":"claude"}` {
		t.Fatalf("ServerInfo = %s", data)
	}
	data, _ = json.Marshal(PreparedLogin{Command: "c", CommandArgs: []string{"a"}, WorktreePath: "/w"})
	if string(data) != `{"command":"c","commandArgs":["a"],"worktreePath":"/w"}` {
		t.Fatalf("PreparedLogin = %s", data)
	}
}

func TestAppendAddsOnlyServersMissingFromConfigForThatWorktree(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	Store(rt, "test-append", "/wt/a/", []ExternalServer{
		{Name: "config-server", Scope: "cli"},
		{Name: "codex_apps", Target: "https://chatgpt.com", Scope: "apps"},
	})

	servers := []ServerInfo{{Name: "config-server", Config: json.RawMessage(`{"command":"x"}`), Scope: "user", Backend: "test-append"}}
	Append("test-append", "/wt/a", &servers)
	if len(servers) != 2 {
		t.Fatalf("servers = %+v", servers)
	}
	got := servers[1]
	if got.Name != "codex_apps" || got.Scope != "apps" || got.Backend != "test-append" || got.Disabled {
		t.Fatalf("appended = %+v", got)
	}
	if string(got.Config) != `{"jeanExternal":true,"target":"https://chatgpt.com"}` {
		t.Fatalf("config = %s", got.Config)
	}

	var other []ServerInfo
	Append("test-append", "/wt/b", &other)
	if len(other) != 0 {
		t.Fatalf("other worktree got %+v", other)
	}
}

func TestStoreInvalidatesOnlyWhenTheListingChanges(t *testing.T) {
	reset(t)
	rt, invalidations := newRuntime(t)
	list := []ExternalServer{{Name: "a", Target: "https://a", Scope: "plugin"}}
	Store(rt, "claude", "", list)
	if invalidations() != 1 {
		t.Fatalf("first store: %d invalidations", invalidations())
	}
	Store(rt, "claude", "", []ExternalServer{{Name: "a", Target: "https://a", Scope: "plugin", Status: status(Connected)}})
	if invalidations() != 1 {
		t.Fatal("health change invalidated mcp-servers")
	}
	Store(rt, "claude", "", []ExternalServer{{Name: "a", Target: "https://b", Scope: "plugin"}})
	if invalidations() != 2 {
		t.Fatal("target change did not invalidate")
	}
}

func TestMergeStatusesKeepsReportedHealth(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	Store(rt, "codex", "/wt", []ExternalServer{
		{Name: "reported", Status: status(CouldNotConnect)},
		{Name: "cached", Status: status(NeedsAuthentication)},
		{Name: "no-health"},
	})
	statuses := map[string]HealthStatus{"reported": Connected}
	MergeStatuses("codex", "/wt", statuses)
	want := map[string]HealthStatus{"reported": Connected, "cached": NeedsAuthentication}
	if !reflect.DeepEqual(statuses, want) {
		t.Fatalf("statuses = %v, want %v", statuses, want)
	}
}

func TestRefreshIfStaleRunsOnceAndWaitsForTheInterval(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	calls := make(chan string, 10)
	release := make(chan struct{})
	RegisterRefresher("claude", func(_ *core.Runtime, wt string) ([]ExternalServer, error) {
		calls <- wt
		<-release
		return []ExternalServer{{Name: "plugin:x", Scope: "plugin"}}, nil
	})

	RefreshIfStale(rt, "claude", "/wt/")
	if got := <-calls; got != "/wt/" {
		t.Fatalf("refresher got worktree %q", got)
	}
	RefreshIfStale(rt, "claude", "/wt") // same key, refresh in flight
	close(release)
	waitFor(t, func() bool {
		var servers []ServerInfo
		Append("claude", "/wt", &servers)
		return len(servers) == 1
	})
	waitFor(t, func() bool { return !refreshing("claude", "/wt") })

	RefreshIfStale(rt, "claude", "/wt") // fresh
	RefreshIfStale(rt, "grok", "/wt")   // no refresher
	select {
	case wt := <-calls:
		t.Fatalf("extra refresh for %q", wt)
	case <-time.After(50 * time.Millisecond):
	}

	ageCache("claude", "/wt")
	RefreshIfStale(rt, "claude", "/wt")
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("stale cache was not refreshed")
	}
}

func TestFailedRefreshWaitsForTheNextInterval(t *testing.T) {
	reset(t)
	rt, invalidations := newRuntime(t)
	var mu sync.Mutex
	calls := 0
	RegisterRefresher("cursor", func(*core.Runtime, string) ([]ExternalServer, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil, errors.New("cursor-agent not found")
	})
	RefreshIfStale(rt, "cursor", "")
	waitFor(t, func() bool { return !refreshing("cursor", "") })
	RefreshIfStale(rt, "cursor", "")
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 || invalidations() != 0 {
		t.Fatalf("calls = %d, invalidations = %d", calls, invalidations())
	}
}

func refreshing(backend, wt string) bool {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	return cache[key(backend, wt)].refreshing
}

func ageCache(backend, wt string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cache[key(backend, wt)].fetchedAt = time.Now().Add(-refreshInterval - time.Second)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLoginUsesHeadlessFlowForSupportedBackends(t *testing.T) {
	for _, backend := range []string{"claude", "codex"} {
		args, err := loginArgs(backend, "orbit-dev")
		if err != nil || !reflect.DeepEqual(args, []string{"mcp", "login", "--no-browser", "orbit-dev"}) {
			t.Fatalf("%s: %v, %v", backend, args, err)
		}
	}
}

func TestLoginKeepsServerNameAsOneArgument(t *testing.T) {
	name := "server with spaces; $(touch /tmp/unwanted)"
	args, err := loginArgs("claude", name)
	if err != nil || args[3] != name {
		t.Fatalf("%v, %v", args, err)
	}
}

func TestLoginRejectsFlagsAndControlCharacters(t *testing.T) {
	for _, name := range []string{"", "--help", "-x", "server\nname", "server\x00name", "server\u0085name"} {
		if _, err := loginArgs("claude", name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestLoginRejectsBackendsWithoutAHeadlessCallbackFlow(t *testing.T) {
	for _, backend := range []string{"opencode", "cursor", "grok", "kimi", "unknown"} {
		if _, err := loginArgs(backend, "orbit-dev"); err == nil || !strings.Contains(err.Error(), backend) {
			t.Errorf("%s: %v", backend, err)
		}
	}
}

func TestPrepareLoginWithoutDirectoryFails(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	_, err := PrepareLogin(context.Background(), rt, "claude", "x", "/definitely/not/here")
	if err == nil || err.Error() != "The MCP project directory does not exist" {
		t.Fatalf("err = %v", err)
	}
}
