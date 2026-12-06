package codex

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
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

const usageCacheTTLSecs = 5 * 60

// optF64 decodes a number or a numeric string; anything else is absent
// (Rust de_opt_f64).
type optF64 struct{ v *float64 }

func (o *optF64) UnmarshalJSON(data []byte) error {
	o.v = nil
	text := string(data)
	if s, ok := jsonString(data); ok {
		text = s
	} else if len(data) == 0 || (data[0] != '-' && (data[0] < '0' || data[0] > '9')) {
		return nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		o.v = &f
	}
	return nil
}

// optU64 decodes a non-negative integer or an integer string; anything else
// is absent (Rust de_opt_u64).
type optU64 struct{ v *uint64 }

func (o *optU64) UnmarshalJSON(data []byte) error {
	o.v = nil
	text := string(data)
	if s, ok := jsonString(data); ok {
		text = s
	}
	if n, err := strconv.ParseUint(text, 10, 64); err == nil {
		o.v = &n
	}
	return nil
}

type usageWindow struct {
	UsedPercent        optF64 `json:"used_percent"`
	ResetAt            optU64 `json:"reset_at"`
	ResetAfterSeconds  optU64 `json:"reset_after_seconds"`
	LimitWindowSeconds optU64 `json:"limit_window_seconds"`
}

type usageRateLimit struct {
	PrimaryWindow   *usageWindow `json:"primary_window"`
	SecondaryWindow *usageWindow `json:"secondary_window"`
}

type usageAPIResponse struct {
	PlanType             *string         `json:"plan_type"`
	RateLimit            *usageRateLimit `json:"rate_limit"`
	CodeReviewRateLimit  *usageRateLimit `json:"code_review_rate_limit"`
	AdditionalRateLimits []struct {
		LimitName *string         `json:"limit_name"`
		RateLimit *usageRateLimit `json:"rate_limit"`
	} `json:"additional_rate_limits"`
	Credits *struct {
		Balance optF64 `json:"balance"`
	} `json:"credits"`
}

type appServerRateLimitWindow struct {
	UsedPercent        optF64 `json:"usedPercent"`
	ResetsAt           optU64 `json:"resetsAt"`
	WindowDurationMins optU64 `json:"windowDurationMins"`
}

type appServerRateLimitSnapshot struct {
	PlanType  *string                   `json:"planType"`
	Primary   *appServerRateLimitWindow `json:"primary"`
	Secondary *appServerRateLimitWindow `json:"secondary"`
	Credits   *struct {
		Balance optF64 `json:"balance"`
	} `json:"credits"`
	RateLimitReachedType *string `json:"rateLimitReachedType"`
}

func resolveResetTimestamp(now uint64, w *usageWindow) *uint64 {
	if w.ResetAt.v != nil {
		return w.ResetAt.v
	}
	if w.ResetAfterSeconds.v != nil {
		return core.Ptr(saturatingAdd(now, *w.ResetAfterSeconds.v))
	}
	return nil
}

func saturatingAdd(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

func mapUsageWindow(now uint64, w *usageWindow) *UsageWindowSnapshot {
	if w == nil || w.UsedPercent.v == nil {
		return nil
	}
	return &UsageWindowSnapshot{
		UsedPercent:        *w.UsedPercent.v,
		ResetsAt:           resolveResetTimestamp(now, w),
		LimitWindowSeconds: w.LimitWindowSeconds.v,
	}
}

// splitSessionWeekly classifies windows by length, not position: plans with
// only a weekly limit send it as the primary window.
func splitSessionWeekly(primary, secondary *UsageWindowSnapshot) (session, weekly *UsageWindowSnapshot) {
	const daySecs = 24 * 60 * 60
	isLong := func(w *UsageWindowSnapshot) bool {
		return w != nil && w.LimitWindowSeconds != nil && *w.LimitWindowSeconds >= daySecs
	}
	if isLong(primary) && !isLong(secondary) {
		return secondary, primary
	}
	return primary, secondary
}

func primaryWindow(r *usageRateLimit) *usageWindow {
	if r == nil {
		return nil
	}
	return r.PrimaryWindow
}

func secondaryWindow(r *usageRateLimit) *usageWindow {
	if r == nil {
		return nil
	}
	return r.SecondaryWindow
}

func headerF64(h http.Header, name string) *float64 {
	f, err := strconv.ParseFloat(h.Get(name), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// windowWithHeader uses the x-codex-*-used-percent header when present and
// takes the reset time and length from the body window.
func windowWithHeader(h http.Header, header string, now uint64, w *usageWindow) *UsageWindowSnapshot {
	percent := headerF64(h, header)
	if percent == nil {
		return mapUsageWindow(now, w)
	}
	snap := &UsageWindowSnapshot{UsedPercent: *percent}
	if w != nil {
		snap.ResetsAt = resolveResetTimestamp(now, w)
		snap.LimitWindowSeconds = w.LimitWindowSeconds.v
	}
	return snap
}

func trimAllPrefix(s, prefix string) string {
	for strings.HasPrefix(s, prefix) {
		s = s[len(prefix):]
	}
	return s
}

// usageSnapshotFromResponse parses a wham/usage response (body plus
// x-codex-* headers).
func usageSnapshotFromResponse(h http.Header, body string, now uint64) (UsageSnapshot, error) {
	var usage usageAPIResponse
	if err := json.Unmarshal([]byte(body), &usage); err != nil {
		snippet := []rune(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return UsageSnapshot{}, fmt.Errorf("Failed to parse Codex usage response JSON: %v. Body starts with: %s", err, string(snippet))
	}

	session := windowWithHeader(h, "x-codex-primary-used-percent", now, primaryWindow(usage.RateLimit))
	weekly := windowWithHeader(h, "x-codex-secondary-used-percent", now, secondaryWindow(usage.RateLimit))
	session, weekly = splitSessionWeekly(session, weekly)

	credits := headerF64(h, "x-codex-credits-balance")
	if credits == nil && usage.Credits != nil {
		credits = usage.Credits.Balance.v
	}

	modelLimits := []AdditionalUsageLimit{}
	for _, entry := range usage.AdditionalRateLimits {
		if entry.RateLimit == nil {
			continue
		}
		label := "Model"
		if entry.LimitName != nil {
			label = *entry.LimitName
		}
		label = trimAllPrefix(trimAllPrefix(label, "GPT-"), "gpt-")
		label = strings.ReplaceAll(strings.ReplaceAll(label, "-Codex", ""), "-codex", "")
		s, w := splitSessionWeekly(
			mapUsageWindow(now, entry.RateLimit.PrimaryWindow),
			mapUsageWindow(now, entry.RateLimit.SecondaryWindow))
		if s == nil && w == nil {
			continue
		}
		if label == "" {
			label = "Model"
		}
		modelLimits = append(modelLimits, AdditionalUsageLimit{Label: label, Session: s, Weekly: w})
	}

	return UsageSnapshot{
		PlanType:         usage.PlanType,
		Session:          session,
		Weekly:           weekly,
		Reviews:          mapUsageWindow(now, primaryWindow(usage.CodeReviewRateLimit)),
		CreditsRemaining: credits,
		ModelLimits:      modelLimits,
		FetchedAt:        now,
	}, nil
}

func mapAppServerWindow(w *appServerRateLimitWindow) *UsageWindowSnapshot {
	if w == nil || w.UsedPercent.v == nil {
		return nil
	}
	snap := &UsageWindowSnapshot{UsedPercent: *w.UsedPercent.v, ResetsAt: w.ResetsAt.v}
	if mins := w.WindowDurationMins.v; mins != nil {
		secs := uint64(math.MaxUint64)
		if *mins <= math.MaxUint64/60 {
			secs = *mins * 60
		}
		snap.LimitWindowSeconds = &secs
	}
	return snap
}

// usageSnapshotFromAppServerRateLimits converts the params of the app-server
// account/rateLimits/updated notification.
func usageSnapshotFromAppServerRateLimits(params json.RawMessage, fetchedAt uint64) (UsageSnapshot, error) {
	var notification struct {
		RateLimits *appServerRateLimitSnapshot `json:"rateLimits"`
	}
	if err := json.Unmarshal(params, &notification); err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to parse Codex rate limits notification payload: %v", err)
	}
	limits := notification.RateLimits
	if limits == nil {
		return UsageSnapshot{}, errors.New("Failed to parse Codex rate limits notification payload: missing field `rateLimits`")
	}
	session, weekly := splitSessionWeekly(mapAppServerWindow(limits.Primary), mapAppServerWindow(limits.Secondary))
	snap := UsageSnapshot{
		PlanType:             limits.PlanType,
		Session:              session,
		Weekly:               weekly,
		RateLimitReachedType: limits.RateLimitReachedType,
		ModelLimits:          []AdditionalUsageLimit{},
		FetchedAt:            fetchedAt,
	}
	if limits.Credits != nil {
		snap.CreditsRemaining = limits.Credits.Balance.v
	}
	return snap, nil
}

// UpdateUsageFromAppServerRateLimits stores a rate-limits notification from
// the Codex app-server in the usage cache and emits codex-cli:usage-updated.
func UpdateUsageFromAppServerRateLimits(rt *core.Runtime, params json.RawMessage) (UsageSnapshot, error) {
	snap, err := usageSnapshotFromAppServerRateLimits(params, core.NowSecs())
	if err != nil {
		return UsageSnapshot{}, err
	}
	saveCachedUsage(snap, snap.FetchedAt)
	_ = rt.Emit("codex-cli:usage-updated", snap)
	return snap, nil
}

// usageCachePath is <cache dir>/jean/usage-cache/codex.json, shared with the
// Rust app (dirs::cache_dir, else ~/.cache).
func usageCachePath() (string, bool) {
	base, err := os.UserCacheDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "jean", "usage-cache", "codex.json"), true
}

type usageCacheEntry struct {
	CachedAt uint64        `json:"cachedAt"`
	Snapshot UsageSnapshot `json:"snapshot"`
}

func loadCachedUsage(now uint64) (UsageSnapshot, bool) {
	path, ok := usageCachePath()
	if !ok {
		return UsageSnapshot{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return UsageSnapshot{}, false
	}
	var entry usageCacheEntry
	if json.Unmarshal(data, &entry) != nil {
		return UsageSnapshot{}, false
	}
	age := uint64(0)
	if now > entry.CachedAt {
		age = now - entry.CachedAt
	}
	if age > usageCacheTTLSecs {
		return UsageSnapshot{}, false
	}
	if entry.Snapshot.ModelLimits == nil {
		entry.Snapshot.ModelLimits = []AdditionalUsageLimit{}
	}
	return entry.Snapshot, true
}

func saveCachedUsage(snap UsageSnapshot, now uint64) {
	path, ok := usageCachePath()
	if !ok {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	data, err := json.MarshalIndent(usageCacheEntry{CachedAt: now, Snapshot: snap}, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

func fetchUsage(ctx context.Context, accessToken string, accountID *string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Codex usage: %v", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	if accountID != nil {
		req.Header.Set("ChatGPT-Account-Id", *accountID)
	}
	resp, err := usageClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Codex usage: %v", err)
	}
	return resp, nil
}

// GetUsage returns the Codex plan usage (get_codex_usage). A snapshot younger
// than five minutes comes from the cache; otherwise it calls wham/usage and
// refreshes the access token once on 401.
func GetUsage(ctx context.Context, rt *core.Runtime) (UsageSnapshot, error) {
	now := core.NowSecs()
	if cached, ok := loadCachedUsage(now); ok {
		return cached, nil
	}

	binary, err := resolveBinary(rt)
	if err != nil {
		return UsageSnapshot{}, err
	}
	source, a, err := loadAuthForBinary(binary)
	if err != nil {
		return UsageSnapshot{}, err
	}
	if a.Tokens == nil || a.Tokens.AccessToken == nil {
		if a.OpenAIAPIKey != nil {
			return UsageSnapshot{}, errors.New("Usage is unavailable for API key authentication.")
		}
		return UsageSnapshot{}, errors.New("Codex access token missing. Run `codex` to authenticate.")
	}

	resp, err := fetchUsage(ctx, *a.Tokens.AccessToken, a.Tokens.AccountID)
	if err != nil {
		return UsageSnapshot{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		refreshed, err := refreshAccessToken(ctx, source, &a)
		if err != nil {
			resp.Body.Close()
			return UsageSnapshot{}, err
		}
		if refreshed != nil {
			resp.Body.Close()
			if resp, err = fetchUsage(ctx, *refreshed.AccessToken, a.Tokens.AccountID); err != nil {
				return UsageSnapshot{}, err
			}
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return UsageSnapshot{}, errors.New("Codex token expired. Run `codex` to log in again.")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return UsageSnapshot{}, fmt.Errorf("Codex usage request failed (HTTP %s).", statusText(resp.StatusCode))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to read Codex usage response body: %v", err)
	}
	snap, err := usageSnapshotFromResponse(resp.Header, string(body), now)
	if err != nil {
		return UsageSnapshot{}, err
	}
	saveCachedUsage(snap, now)
	return snap, nil
}

// statusText formats a status like reqwest's StatusCode Display.
func statusText(code int) string {
	reason := http.StatusText(code)
	if reason == "" {
		reason = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, reason)
}
