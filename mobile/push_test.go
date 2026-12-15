package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPushDeviceAsksTheRelayOnlyWhenTheTokenOrEnvironmentChanges(t *testing.T) {
	var calls []map[string]string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/push/v1/devices" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, body)
		_ = json.NewEncoder(w).Encode(map[string]string{"device": "blob-" + body["token"] + "-" + body["environment"]})
	}))
	defer relay.Close()
	dir := t.TempDir()
	ctx := context.Background()

	steps := []struct {
		token, env, want string
		calls            int
	}{
		{"aa", "production", "blob-aa-production", 1},
		{"aa", "production", "blob-aa-production", 1},
		{"aa", "sandbox", "blob-aa-sandbox", 2},
		{"bb", "sandbox", "blob-bb-sandbox", 3},
		{"bb", "sandbox", "blob-bb-sandbox", 3},
	}
	for i, s := range steps {
		got, err := pushDeviceFor(ctx, dir, relay.URL, s.token, s.env)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got != s.want || len(calls) != s.calls {
			t.Fatalf("step %d: device %q after %d relay calls, want %q after %d", i, got, len(calls), s.want, s.calls)
		}
	}
	info, err := os.Stat(filepath.Join(dir, pushDeviceFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("cache mode = %v, want 0600", info.Mode().Perm())
	}

	if forgetChangedPushToken(dir, "bb") {
		t.Fatal("the same token dropped the cache")
	}
	if !forgetChangedPushToken(dir, "cc") {
		t.Fatal("a new token kept the cache")
	}
	if _, ok := loadPushDevice(dir); ok {
		t.Fatal("cache still there after a token change")
	}
	if forgetChangedPushToken(dir, "dd") {
		t.Fatal("no cache, but reported a change")
	}
}

func TestPushDeviceReportsRelayErrors(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer relay.Close()
	dir := t.TempDir()
	if _, err := pushDeviceFor(context.Background(), dir, relay.URL, "aa", "production"); err == nil {
		t.Fatal("no error for a refused registration")
	}
	if _, ok := loadPushDevice(dir); ok {
		t.Fatal("a refused registration was cached")
	}
}

func TestParsePushOpen(t *testing.T) {
	data := []byte(`{"aps":{"alert":{"title":"Session finished"}},"server_ref":"srv","session_id":"s1","worktree_id":"w1"}`)
	got, ok := parsePushOpen(data)
	if !ok || got != (pushOpen{ServerRef: "srv", SessionID: "s1", WorktreeID: "w1"}) {
		t.Fatalf("parsePushOpen = %+v, %v", got, ok)
	}
	for _, bad := range []string{
		`{"session_id":"s1"}`,  // older server: no server_ref
		`{"server_ref":"srv"}`, // nothing to open
		`not json`,
	} {
		if _, ok := parsePushOpen([]byte(bad)); ok {
			t.Errorf("parsePushOpen(%s) ok, want false", bad)
		}
	}
}
