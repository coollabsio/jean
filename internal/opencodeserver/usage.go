package opencodeserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// OpenCode Go subscription usage. A 2.x server reports it for the signed-in
// OpenCode Console workspace and refreshes that login itself. An API key (all
// 1.x logins) asks the OpenCode Go API directly.

const (
	usageLimitsPath   = "/api/experimental/usage/limits"
	usageTimeout      = 20 * time.Second
	usageMaxBody      = 1 << 20
	usageCacheTTLSecs = 5 * 60
	rollingWindowSecs = 5 * 60 * 60
	weeklyWindowSecs  = 7 * 24 * 60 * 60
)

// goUsageURL is a var so tests can point it at a local server.
var goUsageURL = "https://opencode.ai/zen/go/v1/usage"

// UsageWindow is the usage of one window.
type UsageWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	ResetsAt           *int64  `json:"resetsAt"`
	LimitWindowSeconds *int64  `json:"limitWindowSeconds"`
}

// GoUsage is the OpenCode Go allowance. Session is the rolling 5-hour window.
// Monthly has no fixed length: it follows the billing month.
type GoUsage struct {
	Session   UsageWindow `json:"session"`
	Weekly    UsageWindow `json:"weekly"`
	Monthly   UsageWindow `json:"monthly"`
	FetchedAt int64       `json:"fetchedAt"`
}

// goMeters is the allowance as OpenCode sends it. The server sends resetsAt in
// epoch milliseconds, the Go API as RFC 3339.
type goMeters[T any] struct {
	Rolling goMeter[T] `json:"rolling"`
	Weekly  goMeter[T] `json:"weekly"`
	Monthly goMeter[T] `json:"monthly"`
}

type goMeter[T any] struct {
	Percent  float64 `json:"percent"`
	ResetsAt T       `json:"resetsAt"`
}

func (g goMeters[T]) usage(unix func(T) int64) *GoUsage {
	window := func(m goMeter[T], seconds int64) UsageWindow {
		w := UsageWindow{UsedPercent: math.Min(math.Max(m.Percent, 0), 100)}
		if at := unix(m.ResetsAt); at > 0 {
			w.ResetsAt = &at
		}
		if seconds > 0 {
			w.LimitWindowSeconds = &seconds
		}
		return w
	}
	return &GoUsage{
		Session:   window(g.Rolling, rollingWindowSecs),
		Weekly:    window(g.Weekly, weeklyWindowSecs),
		Monthly:   window(g.Monthly, 0),
		FetchedAt: time.Now().Unix(),
	}
}

// usageCacheEntry stores a nil Snapshot too: "no Go subscription" costs the same
// requests to find out.
type usageCacheEntry struct {
	CachedAt uint64   `json:"cachedAt"`
	Snapshot *GoUsage `json:"snapshot"`
}

// usageCachePath is <cache dir>/jean/usage-cache/opencode.json.
func usageCachePath() (string, bool) {
	base, err := os.UserCacheDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "jean", "usage-cache", "opencode.json"), true
}

func loadCachedUsage(now uint64) (usage *GoUsage, ok bool) {
	path, ok := usageCachePath()
	if !ok {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var entry usageCacheEntry
	if json.Unmarshal(data, &entry) != nil || now-min(now, entry.CachedAt) > usageCacheTTLSecs {
		return nil, false
	}
	return entry.Snapshot, true
}

func saveCachedUsage(usage *GoUsage, now uint64) {
	path, ok := usageCachePath()
	if !ok {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if data, err := json.MarshalIndent(usageCacheEntry{CachedAt: now, Snapshot: usage}, "", "  "); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

// cachedGoUsage is goUsage behind a five-minute disk cache. Errors are not
// cached.
func (m *manager) cachedGoUsage(ctx context.Context, rt *core.Runtime) (*GoUsage, error) {
	if usage, ok := loadCachedUsage(core.NowSecs()); ok {
		return usage, nil
	}
	usage, err := m.goUsage(ctx, rt)
	if err != nil {
		return nil, err
	}
	saveCachedUsage(usage, core.NowSecs())
	return usage, nil
}

// goUsage returns the OpenCode Go usage, or nil without a Go subscription.
func (m *manager) goUsage(ctx context.Context, rt *core.Runtime) (*GoUsage, error) {
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	// Only a 2.x server has the usage route, so do not start a 1.x one.
	if major, ok := cliMajorVersion(m.resolveBinary(rt)); ok && major == 2 {
		usage, err := m.serverGoUsage(ctx, rt)
		if usage != nil || err != nil {
			return usage, err
		}
	}
	key := goAPIKey()
	if key == "" {
		return nil, nil
	}
	return keyGoUsage(ctx, key)
}

// serverGoUsage returns nil when the server is not signed in to a Console
// workspace with OpenCode Go.
func (m *manager) serverGoUsage(ctx context.Context, rt *core.Runtime) (*GoUsage, error) {
	server, err := m.acquire(rt)
	if err != nil {
		return nil, err
	}
	defer m.release(rt)
	if server.API != APIV2 {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+usageLimitsPath, nil)
	if err != nil {
		return nil, err
	}
	server.Authorize(req)
	status, body, err := usageGet(req)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusNotFound: // the route is experimental
		return nil, nil
	case status != http.StatusOK:
		var problem struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &problem) == nil && problem.Message != "" {
			return nil, errors.New(problem.Message)
		}
		return nil, fmt.Errorf("OpenCode usage request failed (HTTP %d).", status)
	}
	var payload struct {
		Data *struct {
			Go *goMeters[float64] `json:"go"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("Failed to parse OpenCode usage: %w", err)
	}
	if payload.Data == nil || payload.Data.Go == nil {
		return nil, nil
	}
	return payload.Data.Go.usage(func(ms float64) int64 { return int64(ms / 1000) }), nil
}

func keyGoUsage(ctx context.Context, key string) (*GoUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, goUsageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	status, body, err := usageGet(req)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusForbidden: // the workspace has no Go subscription
		return nil, nil
	case status == http.StatusUnauthorized:
		return nil, errors.New("OpenCode Go rejected the API key. Run `opencode auth login` again.")
	case status != http.StatusOK:
		return nil, fmt.Errorf("OpenCode Go usage request failed (HTTP %d).", status)
	}
	var payload struct {
		Usage *goMeters[time.Time] `json:"usage"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("Failed to parse OpenCode Go usage: %w", err)
	}
	if payload.Usage == nil {
		return nil, errors.New("OpenCode Go returned no usage data.")
	}
	return payload.Usage.usage(time.Time.Unix), nil
}

func usageGet(req *http.Request) (int, []byte, error) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("Failed to fetch OpenCode usage: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, usageMaxBody))
	if err != nil {
		return 0, nil, fmt.Errorf("Failed to read OpenCode usage: %w", err)
	}
	return resp.StatusCode, body, nil
}

// goAPIKey is the OpenCode Go key OpenCode itself uses: OPENCODE_API_KEY, else
// the opencode-go entry of auth.json. "" when there is none.
func goAPIKey() string {
	if key := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); key != "" {
		return key
	}
	// OpenCode uses the XDG layout on every OS.
	dataDir := os.Getenv("XDG_DATA_HOME")
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "opencode", "auth.json"))
	if err != nil {
		return ""
	}
	var auth map[string]json.RawMessage
	if json.Unmarshal(data, &auth) != nil {
		return ""
	}
	var entry struct {
		Type string `json:"type"`
		Key  string `json:"key"`
	}
	if json.Unmarshal(auth["opencode-go"], &entry) != nil || entry.Type != "api" {
		return ""
	}
	return strings.TrimSpace(entry.Key)
}
