package opencodeserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

const goAPIBody = `{"usage":{
	"rolling":{"status":"ok","percent":12,"resetsAt":"2026-12-30T20:43:17.000Z"},
	"weekly":{"status":"ok","percent":4,"resetsAt":"2027-01-04T00:00:00.000Z"},
	"monthly":{"status":"rate-limited","percent":120,"resetsAt":"2027-01-30T15:40:34.000Z"}}}`

// useGoAPI points the key path at a fake Go API and saves an auth.json key.
func useGoAPI(t *testing.T, status int) (calls *int) {
	t.Helper()
	calls = new(int)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if r.Header.Get("Authorization") != "Bearer go-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(goAPIBody))
	}))
	t.Cleanup(api.Close)
	previous := goUsageURL
	goUsageURL = api.URL
	t.Cleanup(func() { goUsageURL = previous })
	writeAuth(t, `{"openai":{"type":"oauth"},"opencode-go":{"type":"api","key":"go-key"}}`)
	return calls
}

func writeAuth(t *testing.T, content string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("OPENCODE_API_KEY", "")
	if err := os.MkdirAll(filepath.Join(dir, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode", "auth.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkWindow(t *testing.T, name string, got UsageWindow, percent float64, resetsAt int64) {
	t.Helper()
	if got.UsedPercent != percent || got.ResetsAt == nil || *got.ResetsAt != resetsAt {
		t.Errorf("%s = %+v, want %v%% resetting at %d", name, got, percent, resetsAt)
	}
}

func TestGoUsageOnV1UsesTheSavedKeyWithoutAServer(t *testing.T) {
	f := newFixture(t, "1.19.5")
	useGoAPI(t, http.StatusOK)
	usage, err := f.m.goUsage(context.Background(), f.rt)
	if err != nil || usage == nil {
		t.Fatalf("usage = %v, %v", usage, err)
	}
	checkWindow(t, "session", usage.Session, 12, 1798663397)
	checkWindow(t, "weekly", usage.Weekly, 4, 1799020800)
	checkWindow(t, "monthly", usage.Monthly, 100, 1801323634)
	if n := len(f.serves()); n != 0 {
		t.Errorf("started %d servers, want none", n)
	}
}

func TestGoUsageOnV2ReadsTheServer(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	t.Setenv(envUsage, `{"location":{"directory":"/"},"data":{"go":{
		"rolling":{"percent":31,"limited":false,"resetsAt":1798663397000},
		"weekly":{"percent":4,"limited":false,"resetsAt":1799020800000},
		"monthly":{"percent":2,"limited":false,"resetsAt":1801323634000}},"budgets":[]}}`)
	calls := useGoAPI(t, http.StatusOK)
	usage, err := f.m.goUsage(context.Background(), f.rt)
	if err != nil || usage == nil {
		t.Fatalf("usage = %v, %v", usage, err)
	}
	checkWindow(t, "session", usage.Session, 31, 1798663397)
	checkWindow(t, "monthly", usage.Monthly, 2, 1801323634)
	if *calls != 0 {
		t.Error("the signed-in workspace must win over the saved key")
	}
	if n := f.m.usage.Load(); n != 0 {
		t.Errorf("server references left = %d", n)
	}
}

func TestGoUsageOnV2FallsBackToTheKeyWithoutAConsoleLogin(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	t.Setenv(envUsage, `{"location":{"directory":"/"},"data":null}`)
	useGoAPI(t, http.StatusOK)
	usage, err := f.m.goUsage(context.Background(), f.rt)
	if err != nil || usage == nil || usage.Session.UsedPercent != 12 {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
}

func TestGoUsageIsNilWithoutASubscription(t *testing.T) {
	f := newFixture(t, "1.19.5")
	useGoAPI(t, http.StatusForbidden)
	if usage, err := f.m.goUsage(context.Background(), f.rt); usage != nil || err != nil {
		t.Errorf("refused workspace: %v, %v", usage, err)
	}
	writeAuth(t, `{"openai":{"type":"api","key":"other"}}`)
	if usage, err := f.m.goUsage(context.Background(), f.rt); usage != nil || err != nil {
		t.Errorf("no Go key: %v, %v", usage, err)
	}
}

func TestGoUsageReportsARejectedKey(t *testing.T) {
	f := newFixture(t, "1.19.5")
	useGoAPI(t, http.StatusOK)
	t.Setenv("OPENCODE_API_KEY", "revoked")
	if usage, err := f.m.goUsage(context.Background(), f.rt); usage != nil || err == nil {
		t.Errorf("usage = %v, %v; want an error", usage, err)
	}
}

// useCacheDir gives the test its own user cache dir on every OS.
func useCacheDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LocalAppData", dir)
}

func TestCachedGoUsageAsksAgainOnlyAfterTheCacheExpires(t *testing.T) {
	for name, status := range map[string]int{
		"subscription":    http.StatusOK,
		"no subscription": http.StatusForbidden,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "1.19.5")
			useCacheDir(t)
			calls := useGoAPI(t, status)
			fetch := func() {
				t.Helper()
				usage, err := f.m.cachedGoUsage(context.Background(), f.rt)
				if err != nil || (usage != nil) != (status == http.StatusOK) {
					t.Fatalf("usage = %v, %v", usage, err)
				}
				if usage != nil {
					checkWindow(t, "session", usage.Session, 12, 1798663397)
				}
			}
			fetch()
			fetch()
			if *calls != 1 {
				t.Errorf("API calls with a fresh cache = %d, want 1", *calls)
			}
			usage, _ := loadCachedUsage(core.NowSecs())
			saveCachedUsage(usage, core.NowSecs()-usageCacheTTLSecs-1)
			fetch()
			if *calls != 2 {
				t.Errorf("API calls after expiry = %d, want 2", *calls)
			}
		})
	}
}

func TestCachedGoUsageDoesNotKeepErrors(t *testing.T) {
	f := newFixture(t, "1.19.5")
	useCacheDir(t)
	useGoAPI(t, http.StatusOK)
	t.Setenv("OPENCODE_API_KEY", "revoked")
	if _, err := f.m.cachedGoUsage(context.Background(), f.rt); err == nil {
		t.Fatal("want an error for a rejected key")
	}
	t.Setenv("OPENCODE_API_KEY", "")
	if usage, err := f.m.cachedGoUsage(context.Background(), f.rt); usage == nil || err != nil {
		t.Errorf("usage after the key is fixed = %v, %v", usage, err)
	}
}
