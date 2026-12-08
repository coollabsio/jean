package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// Package vars so tests can point them at a local server.
var (
	usageURL   = "https://api.anthropic.com/api/oauth/usage"
	refreshURL = "https://platform.claude.com/v1/oauth/token"
)

const (
	oauthClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	// Matches Claude Code / OpenUsage refresh scopes (includes file_upload).
	oauthScopes    = "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"
	usageUserAgent = "claude-code/2.1.69"

	usageCacheTTLSecs = 5 * 60
	// Max age of the last API fetch while rate_limit_events from runs keep
	// session/weekly fresh (sonnet weekly and extra usage come only from the API).
	usageAPITTLSecs = 30 * 60
	// Stale cache is still served on 429 and transient API failures.
	usageStaleCacheMaxSecs = 24 * 60 * 60
	// Cooldown after a 429 without a usable Retry-After header.
	usageDefaultCooldownSecs = 5 * 60

	errUsageRateLimited = "Claude usage API is rate-limiting requests. Usage updates after your next Claude message, or try again in a few minutes."
)

var (
	// usageFetchMu serializes usage fetches, so UI and background polls never
	// refresh the token at the same time.
	usageFetchMu sync.Mutex
	// usageCooldownUntil is the epoch second before which the usage and
	// refresh endpoints must not be called (after a 429).
	usageCooldownUntil atomic.Uint64
	cacheWriteSeq      atomic.Uint64
)

// UsageWindow mirrors ClaudeUsageWindowSnapshot.
type UsageWindow struct {
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    *uint64 `json:"resetsAt"`
}

// UsageSnapshot mirrors ClaudeUsageSnapshot.
type UsageSnapshot struct {
	PlanType *string `json:"planType"`
	// PlanTier is the raw OAuth rateLimitTier (e.g. default_claude_max_20x).
	PlanTier        *string      `json:"planTier"`
	Session         *UsageWindow `json:"session"`
	Weekly          *UsageWindow `json:"weekly"`
	SonnetWeekly    *UsageWindow `json:"sonnetWeekly"`
	ExtraUsageSpent *float64     `json:"extraUsageSpent"`
	ExtraUsageLimit *float64     `json:"extraUsageLimit"`
	FetchedAt       uint64       `json:"fetchedAt"`
}

// usageCacheEntry is <cache dir>/jean/usage-cache/claude.json.
type usageCacheEntry struct {
	// CachedAt is the last update from any source (API or rate_limit_event).
	CachedAt uint64 `json:"cachedAt"`
	// APIFetchedAt is the last successful API fetch (0 = never).
	APIFetchedAt uint64        `json:"apiFetchedAt"`
	Snapshot     UsageSnapshot `json:"snapshot"`
}

func nowMs() uint64 { return uint64(time.Now().UnixMilli()) }

// usageCachePath mirrors dirs::cache_dir()/jean/usage-cache/claude.json, with
// ~/.cache as the fallback.
func usageCachePath() (string, bool) {
	base, err := os.UserCacheDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "jean", "usage-cache", "claude.json"), true
}

func readUsageCache() (usageCacheEntry, bool) {
	var entry usageCacheEntry
	path, ok := usageCachePath()
	if !ok {
		return entry, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return entry, false
	}
	return entry, json.Unmarshal(data, &entry) == nil
}

// writeUsageCache writes through a unique temp file and a rename: run streams
// update the cache on every rate_limit_event while the UI reads it, and a
// reader must never see an empty file.
func writeUsageCache(entry usageCacheEntry) {
	path, ok := usageCachePath()
	if !ok {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.%d.tmp", path, os.Getpid(), cacheWriteSeq.Add(1)-1)
	if os.WriteFile(tmp, data, 0o644) != nil || os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

// usageCacheFresh: recently updated (API or run event) and the API data is
// not too old.
func usageCacheFresh(entry usageCacheEntry, now uint64) bool {
	return satSub(now, entry.CachedAt) <= usageCacheTTLSecs && satSub(now, entry.APIFetchedAt) <= usageAPITTLSecs
}

func freshCachedUsage(now uint64) (UsageSnapshot, bool) {
	entry, ok := readUsageCache()
	if !ok || !usageCacheFresh(entry, now) {
		return UsageSnapshot{}, false
	}
	return entry.Snapshot, true
}

// staleCachedUsage serves last-good usage during 429s and transient failures.
func staleCachedUsage(now uint64) (UsageSnapshot, bool) {
	entry, ok := readUsageCache()
	if !ok || satSub(now, entry.CachedAt) > usageStaleCacheMaxSecs {
		return UsageSnapshot{}, false
	}
	return entry.Snapshot, true
}

// rateLimitWindow parses unifiedWindows.<name> of a rate_limit_event, whose
// utilization is a 0..1 fraction (the API reports 0..100).
func rateLimitWindow(windows map[string]json.RawMessage, name string) *UsageWindow {
	var w struct {
		Utilization json.RawMessage `json:"utilization"`
		ResetsAt    json.RawMessage `json:"resetsAt"`
	}
	if json.Unmarshal(windows[name], &w) != nil {
		return nil
	}
	var util float64
	if json.Unmarshal(w.Utilization, &util) != nil || len(w.Utilization) == 0 || string(w.Utilization) == "null" {
		return nil
	}
	var resets *uint64
	if n, err := strconv.ParseUint(string(w.ResetsAt), 10, 64); err == nil {
		resets = &n
	}
	return &UsageWindow{UsedPercent: util * 100, ResetsAt: resets}
}

// mergeUsageWindow merges a run event's window into the cached one. Within
// one reset window utilization only grows, so replayed events never lower it.
func mergeUsageWindow(cached, incoming *UsageWindow) *UsageWindow {
	if cached != nil && incoming != nil && cached.ResetsAt != nil && incoming.ResetsAt != nil {
		old, next := *cached.ResetsAt, *incoming.ResetsAt
		if next < old || (next == old && cached.UsedPercent > incoming.UsedPercent) {
			return cached
		}
	}
	if incoming != nil {
		return incoming
	}
	return cached
}

func windowsEqual(a, b *UsageWindow) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.UsedPercent != b.UsedPercent || (a.ResetsAt == nil) != (b.ResetsAt == nil) {
		return false
	}
	return a.ResetsAt == nil || *a.ResetsAt == *b.ResetsAt
}

// RecordRateLimitEvent applies a Claude stream-json rate_limit_event line to
// the usage cache, so the Usage UI updates without calling the rate-limited
// API. It reports whether the cached snapshot changed.
func RecordRateLimitEvent(msg []byte) bool {
	var event struct {
		RateLimitInfo *struct {
			UnifiedWindows map[string]json.RawMessage `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(msg, &event) != nil || event.RateLimitInfo == nil || event.RateLimitInfo.UnifiedWindows == nil {
		return false
	}
	windows := event.RateLimitInfo.UnifiedWindows
	session := rateLimitWindow(windows, "five_hour")
	weekly := rateLimitWindow(windows, "seven_day")
	if session == nil && weekly == nil {
		return false
	}

	now := core.NowSecs()
	entry, ok := readUsageCache()
	if !ok {
		entry = usageCacheEntry{}
	}
	mergedSession := mergeUsageWindow(entry.Snapshot.Session, session)
	mergedWeekly := mergeUsageWindow(entry.Snapshot.Weekly, weekly)
	changed := !windowsEqual(mergedSession, entry.Snapshot.Session) || !windowsEqual(mergedWeekly, entry.Snapshot.Weekly)

	entry.Snapshot.Session = mergedSession
	entry.Snapshot.Weekly = mergedWeekly
	entry.Snapshot.FetchedAt = now
	entry.CachedAt = now
	writeUsageCache(entry)
	return changed
}

// dropExpiredWindows hides windows whose reset time passed: their usage is
// unknown, and Claude stops sending windows it no longer enforces.
func dropExpiredWindows(s UsageSnapshot, now uint64) UsageSnapshot {
	for _, w := range []**UsageWindow{&s.Session, &s.Weekly, &s.SonnetWeekly} {
		if *w != nil && (*w).ResetsAt != nil && *(*w).ResetsAt <= now {
			*w = nil
		}
	}
	return s
}

// UsageWithSource mirrors get_claude_usage_with_source; source ("ui",
// "background") is for logs only.
func UsageWithSource(ctx context.Context, source string) (UsageSnapshot, error) {
	snapshot, err := fetchUsageSnapshot(ctx, source)
	if err != nil {
		return UsageSnapshot{}, err
	}
	return dropExpiredWindows(snapshot, core.NowSecs()), nil
}

func fetchUsageSnapshot(ctx context.Context, source string) (UsageSnapshot, error) {
	usageFetchMu.Lock()
	defer usageFetchMu.Unlock()

	now := core.NowSecs()
	if cached, ok := freshCachedUsage(now); ok {
		return cached, nil
	}
	if now < usageCooldownUntil.Load() {
		if stale, ok := staleCachedUsage(now); ok {
			return stale, nil
		}
		return UsageSnapshot{}, fmt.Errorf(errUsageRateLimited)
	}
	// Runs keep session/weekly fresh through rate_limit_event, so any API
	// or refresh failure falls back to that cache.
	snapshot, err := fetchUsageFromAPI(ctx, source, now)
	if err != nil {
		if stale, ok := staleCachedUsage(now); ok {
			log.Printf("Claude usage fetch failed (%v); serving cache (source=%s)", err, source)
			return stale, nil
		}
		return UsageSnapshot{}, err
	}
	return snapshot, nil
}

var usageClient = &http.Client{Timeout: 15 * time.Second}

func retryAfterSecs(resp *http.Response) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(resp.Header.Get("Retry-After")), 10, 64)
	return n, err == nil
}

func startCooldown(resp *http.Response, now uint64) uint64 {
	secs, ok := retryAfterSecs(resp)
	if !ok {
		secs = usageDefaultCooldownSecs
	}
	usageCooldownUntil.Store(now + secs)
	return secs
}

func usageRequest(ctx context.Context, accessToken string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(accessToken))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", usageUserAgent)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	return usageClient.Do(req)
}

// refreshAccessToken rotates the OAuth token. It returns "" (no error) when
// the refresh was skipped or failed in a way that does not prove the login
// expired (429, WAF/proxy 400/401, other statuses).
func refreshAccessToken(ctx context.Context, source credentialSource, data *credentialsFileData) (string, error) {
	now := core.NowSecs()
	if now < usageCooldownUntil.Load() {
		return "", nil
	}
	if data.ClaudeAiOauth == nil {
		return "", fmt.Errorf("Claude OAuth credentials missing. Run `claude` to authenticate.")
	}
	oauth := *data.ClaudeAiOauth
	if oauth.RefreshToken == nil {
		return "", fmt.Errorf("Claude refresh token missing. Run `claude` to authenticate.")
	}
	expectedAccess, expectedRefresh := oauth.AccessToken, oauth.RefreshToken

	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": *oauth.RefreshToken,
		"client_id":     oauthClientID,
		"scope":         oauthScopes,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshURL, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("Failed to refresh Claude token: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", usageUserAgent)
	resp, err := usageClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Failed to refresh Claude token: %v", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		secs := startCooldown(resp, now)
		log.Printf("Claude token refresh rate-limited (429, cooldown %ds)", secs)
		return "", nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest:
		// OAuth bodies use {"error": "invalid_grant"}; Anthropic API bodies
		// nest it as {"error": {"type": "invalid_grant"}}.
		var errBody struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		var code string
		if json.Unmarshal(errBody.Error, &code) != nil {
			var nested struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(errBody.Error, &nested)
			code = nested.Type
		}
		if code == "invalid_grant" {
			return "", fmt.Errorf("Claude session expired. Run `claude` to log in again.")
		}
		return "", nil
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return "", nil
	}

	var refreshed struct {
		AccessToken  *string `json:"access_token"`
		RefreshToken *string `json:"refresh_token"`
		ExpiresIn    *uint64 `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&refreshed); err != nil {
		return "", fmt.Errorf("Failed to parse Claude refresh response JSON: %v", err)
	}
	if refreshed.AccessToken == nil {
		return "", fmt.Errorf("Failed to parse Claude refresh response JSON: missing field `access_token`")
	}

	// Update the copy in place so Extra, scopes and rateLimitTier survive.
	oauth.AccessToken = refreshed.AccessToken
	if refreshed.RefreshToken != nil {
		oauth.RefreshToken = refreshed.RefreshToken
	}
	if refreshed.ExpiresIn != nil {
		expires := satAdd(nowMs(), satMul(*refreshed.ExpiresIn, 1000))
		oauth.ExpiresAt = &expires
	}
	data.ClaudeAiOauth = &oauth
	switch wrote, err := persistIfUnchanged(source, expectedAccess, expectedRefresh, *data); {
	case err != nil:
		log.Printf("Claude token refresh succeeded but failed to persist credentials: %v", err)
	case !wrote:
		log.Printf("Claude token refresh: using rotated token in-memory only (disk login changed)")
	}
	return *oauth.AccessToken, nil
}

func fetchUsageFromAPI(ctx context.Context, source string, now uint64) (UsageSnapshot, error) {
	credSource, creds, err := loadCredentials()
	if err != nil {
		return UsageSnapshot{}, err
	}
	if creds.ClaudeAiOauth == nil {
		return UsageSnapshot{}, fmt.Errorf("Claude OAuth credentials missing. Run `claude` to authenticate.")
	}
	oauth := creds.ClaudeAiOauth
	if !oauthHasUsageScope(oauth) {
		return UsageSnapshot{}, fmt.Errorf("Claude login can run models but lacks usage access (missing user:profile scope). Run `claude` and sign in again.")
	}
	if oauth.AccessToken == nil {
		return UsageSnapshot{}, fmt.Errorf("Claude access token missing. Run `claude` to authenticate.")
	}
	accessToken := *oauth.AccessToken

	if tokenNeedsRefresh(oauth, nowMs()) {
		token, err := refreshAccessToken(ctx, credSource, &creds)
		if err != nil {
			return UsageSnapshot{}, err
		}
		if token != "" {
			accessToken = token
		}
	}

	resp, err := usageRequest(ctx, accessToken)
	if err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to fetch Claude usage: %v", err)
	}
	defer func() { resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		// The CLI rotates tokens on its own; a newer token on disk makes our
		// own refresh unnecessary.
		retryToken := ""
		if disk, err := reloadCredentials(credSource); err == nil && disk.accessToken() != "" && disk.accessToken() != strings.TrimSpace(accessToken) {
			retryToken = disk.accessToken()
		} else {
			retryToken, err = refreshAccessToken(ctx, credSource, &creds)
			if err != nil {
				return UsageSnapshot{}, err
			}
		}
		if retryToken != "" {
			resp.Body.Close()
			resp, err = usageRequest(ctx, retryToken)
			if err != nil {
				return UsageSnapshot{}, fmt.Errorf("Failed to fetch Claude usage: %v", err)
			}
		}
	}

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		secs := startCooldown(resp, now)
		log.Printf("Claude usage rate-limited (429, cooldown %ds) (source=%s)", secs, source)
		return UsageSnapshot{}, fmt.Errorf(errUsageRateLimited)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// A rate-limited refresh means the login may still be valid.
		if now < usageCooldownUntil.Load() {
			return UsageSnapshot{}, fmt.Errorf(errUsageRateLimited)
		}
		return UsageSnapshot{}, fmt.Errorf("Claude token expired. Run `claude` to log in again.")
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return UsageSnapshot{}, fmt.Errorf("Claude usage request failed (HTTP %s).", statusText(resp.StatusCode))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to read Claude usage response body: %v", err)
	}
	fetchedAt := core.NowSecs()
	snapshot, err := usageSnapshotFromBody(body, creds.ClaudeAiOauth.SubscriptionType, creds.ClaudeAiOauth.RateLimitTier, fetchedAt)
	if err != nil {
		return UsageSnapshot{}, err
	}
	writeUsageCache(usageCacheEntry{CachedAt: fetchedAt, APIFetchedAt: fetchedAt, Snapshot: snapshot})
	return snapshot, nil
}

// apiWindow is one window of the api/oauth/usage response.
type apiWindow struct {
	Utilization json.RawMessage `json:"utilization"`
	// ResetsAt is an RFC 3339 timestamp; epoch numbers are accepted too.
	ResetsAt json.RawMessage `json:"resets_at"`
}

func (w *apiWindow) snapshot() *UsageWindow {
	if w == nil {
		return nil
	}
	util := optF64(w.Utilization)
	if util == nil {
		return nil
	}
	return &UsageWindow{UsedPercent: *util, ResetsAt: optEpochSecs(w.ResetsAt)}
}

// optEpochSecs mirrors de_opt_epoch_secs: an epoch number, a numeric
// string, or an RFC 3339 timestamp.
func optEpochSecs(raw json.RawMessage) *uint64 {
	if n := optU64(raw); n != nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Unix() < 0 {
		return nil
	}
	secs := uint64(t.Unix())
	return &secs
}

// usageSnapshotFromBody parses an api/oauth/usage response body.
func usageSnapshotFromBody(body []byte, planType, planTier *string, fetchedAt uint64) (UsageSnapshot, error) {
	var usage struct {
		FiveHour       *apiWindow `json:"five_hour"`
		SevenDay       *apiWindow `json:"seven_day"`
		SevenDaySonnet *apiWindow `json:"seven_day_sonnet"`
		ExtraUsage     *struct {
			IsEnabled    *bool           `json:"is_enabled"`
			UsedCredits  json.RawMessage `json:"used_credits"`
			MonthlyLimit json.RawMessage `json:"monthly_limit"`
		} `json:"extra_usage"`
	}
	if err := json.Unmarshal(body, &usage); err != nil {
		snippet := []rune(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return UsageSnapshot{}, fmt.Errorf("Failed to parse Claude usage response JSON: %v. Body starts with: %s", err, string(snippet))
	}
	snapshot := UsageSnapshot{
		PlanType:     planType,
		PlanTier:     planTier,
		Session:      usage.FiveHour.snapshot(),
		Weekly:       usage.SevenDay.snapshot(),
		SonnetWeekly: usage.SevenDaySonnet.snapshot(),
		FetchedAt:    fetchedAt,
	}
	if e := usage.ExtraUsage; e != nil && e.IsEnabled != nil && *e.IsEnabled {
		snapshot.ExtraUsageSpent = optF64(e.UsedCredits)
		snapshot.ExtraUsageLimit = optF64(e.MonthlyLimit)
	}
	return snapshot, nil
}
