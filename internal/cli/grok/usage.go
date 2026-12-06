package grok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Grok subscription usage (get_grok_usage) from the official consumer OAuth
// endpoints the Grok CLI uses. API-key auth has no subscription quota.

// Endpoints are vars so tests can point them at a local server.
var (
	billingURL   = "https://cli-chat-proxy.grok.com/v1/billing?format=credits"
	cliUserURL   = "https://cli-chat-proxy.grok.com/v1/user?include=subscription"
	taskUsageURL = "https://grok.com/rest/tasks/usage"
)

const (
	defaultTokenEndpoint      = "https://auth.x.ai/oauth2/token"
	defaultOIDCClientID       = "b1a00492-073a-47ea-816f-4c329264a828"
	usageCacheTTLSecs         = 5 * 60
	fallbackGrokClientVersion = "0.2.103"
)

// UsageWindowSnapshot mirrors GrokUsageWindowSnapshot.
type UsageWindowSnapshot struct {
	UsedPercent        float64 `json:"usedPercent"`
	ResetsAt           *uint64 `json:"resetsAt"`
	LimitWindowSeconds *uint64 `json:"limitWindowSeconds"`
}

// ProductUsageSnapshot mirrors GrokProductUsageSnapshot.
type ProductUsageSnapshot struct {
	Product     string  `json:"product"`
	UsedPercent float64 `json:"usedPercent"`
}

// UsageSnapshot mirrors GrokUsageSnapshot. Weekly is the overall credit
// usage; Session is the Grok Build product usage.
type UsageSnapshot struct {
	PlanType          *string                `json:"planType"`
	Weekly            *UsageWindowSnapshot   `json:"weekly"`
	Session           *UsageWindowSnapshot   `json:"session"`
	Products          []ProductUsageSnapshot `json:"products"`
	FrequentUsed      *float64               `json:"frequentUsed"`
	FrequentLimit     *float64               `json:"frequentLimit"`
	OccasionalUsed    *float64               `json:"occasionalUsed"`
	OccasionalLimit   *float64               `json:"occasionalLimit"`
	HasGrokCodeAccess *bool                  `json:"hasGrokCodeAccess"`
	PeriodStart       *string                `json:"periodStart"`
	PeriodEnd         *string                `json:"periodEnd"`
	FetchedAt         uint64                 `json:"fetchedAt"`
}

type usageCacheEntry struct {
	CachedAt uint64        `json:"cached_at"`
	Snapshot UsageSnapshot `json:"snapshot"`
}

type authCredentials struct {
	accessToken     string
	refreshToken    string
	expiresAtSecs   *int64
	clientID        string
	tokenEndpoint   string
	authRegistryKey string
	authPath        string
}

func currentUnixSecs() uint64 { return uint64(max(time.Now().Unix(), 0)) }

// usageCachePath is ~/.cache/jean/usage-cache/grok.json (Rust dirs::cache_dir).
func usageCachePath() (string, bool) {
	base, err := os.UserCacheDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "jean", "usage-cache", "grok.json"), true
}

func loadCachedUsage(nowSecs uint64) (UsageSnapshot, bool) {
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
	if nowSecs-min(nowSecs, entry.CachedAt) <= usageCacheTTLSecs {
		return entry.Snapshot, true
	}
	return UsageSnapshot{}, false
}

func saveCachedUsage(snapshot UsageSnapshot, nowSecs uint64) {
	path, ok := usageCachePath()
	if !ok {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if data, err := prettyJSON(usageCacheEntry{CachedAt: nowSecs, Snapshot: snapshot}); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

// prettyJSON serializes like serde_json::to_string_pretty.
func prettyJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// parseRFC3339Secs is the lenient RFC3339 parser from the Rust port:
// YYYY-MM-DDTHH:MM:SS[.frac][Z|±HH:MM] to unix seconds.
func parseRFC3339Secs(value string) (int64, bool) {
	date, rest, ok := strings.Cut(strings.TrimSpace(value), "T")
	if !ok {
		return 0, false
	}
	dateParts := strings.Split(date, "-")
	if len(dateParts) < 3 {
		return 0, false
	}
	year, err1 := strconv.ParseInt(dateParts[0], 10, 32)
	month, err2 := strconv.ParseUint(dateParts[1], 10, 32)
	day, err3 := strconv.ParseUint(dateParts[2], 10, 32)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, false
	}

	rest = strings.TrimRight(rest, "Z")
	timePart, offsetPart := rest, ""
	if idx := strings.LastIndexAny(rest, "+-"); idx > 0 {
		timePart, offsetPart = rest[:idx], rest[idx:]
	}
	timePart, _, _ = strings.Cut(timePart, ".")
	timeParts := strings.Split(timePart, ":")
	if len(timeParts) < 3 {
		return 0, false
	}
	var hms [3]int64
	for i := range hms {
		n, err := strconv.ParseUint(timeParts[i], 10, 32)
		if err != nil {
			return 0, false
		}
		hms[i] = int64(n)
	}

	days, ok := daysFromCivil(int64(year), int64(month), int64(day))
	if !ok {
		return 0, false
	}
	secs := days*86_400 + hms[0]*3600 + hms[1]*60 + hms[2]
	if offsetPart != "" {
		sign := int64(1)
		if strings.HasPrefix(offsetPart, "-") {
			sign = -1
		}
		parts := append(strings.Split(strings.TrimLeft(offsetPart, "+-"), ":"), "0")
		oh, err1 := strconv.ParseInt(parts[0], 10, 64)
		om, err2 := strconv.ParseInt(parts[1], 10, 64)
		if err1 != nil || err2 != nil {
			return 0, false
		}
		secs -= sign * (oh*3600 + om*60)
	}
	return secs, true
}

// daysFromCivil converts a proleptic Gregorian date to days since 1970-01-01
// (Howard Hinnant's algorithm).
func daysFromCivil(year, month, day int64) (int64, bool) {
	if month < 1 || month > 12 || day == 0 || day > 31 {
		return 0, false
	}
	y := year
	if month <= 2 {
		y--
	}
	era := y
	if y < 0 {
		era = y - 399
	}
	era /= 400
	yoe := y - era*400
	mp := month + 9
	if month > 2 {
		mp = month - 3
	}
	doy := (153*mp+2)/5 + day - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146_097 + doe - 719_468, true
}

func formatUnixRFC3339(secs uint64) string {
	return time.Unix(int64(secs), 0).UTC().Format("2006-01-02T15:04:05Z")
}

// trimmedString reads a string, trims it, and drops it when empty.
func trimmedString(v any, ok bool) (string, bool) {
	s, ok := asString(v, ok)
	s = strings.TrimSpace(s)
	return s, ok && s != ""
}

// accessTokenOf mirrors `entry.get("key").or_else(|| entry.get("access_token"))`.
func accessTokenOf(entry any) (string, bool) {
	return asString(firstPresent(entry, "key", "access_token"))
}

func loadAuthCredentials() (authCredentials, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return authCredentials{}, errors.New("Could not resolve home directory for Grok auth")
	}
	authPath := filepath.Join(home, ".grok", "auth.json")
	if !platform.Exists(authPath) {
		return authCredentials{}, errors.New("Grok is not authenticated. Run `grok login` or open Settings → Grok.")
	}
	data, err := os.ReadFile(authPath)
	if err != nil {
		return authCredentials{}, fmt.Errorf("Failed to read Grok auth.json: %w", err)
	}
	registry, err := decodeJSON(data)
	if err != nil {
		return authCredentials{}, fmt.Errorf("Failed to parse Grok auth.json: %w", err)
	}
	object, ok := registry.(map[string]any)
	if !ok {
		return authCredentials{}, errors.New("Grok auth.json is not an object")
	}
	keys := sortedKeys(object)

	var best struct {
		found   bool
		expires int64
		access  string
		entry   any
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, "https://auth.x.ai") {
			continue
		}
		entry := object[key]
		access, ok := trimmedString(firstPresent(entry, "key", "access_token"))
		if !ok {
			continue
		}
		var expires int64
		if at, ok := asString(lookup(entry, "expires_at")); ok {
			expires, _ = parseRFC3339Secs(at)
		}
		if !best.found || best.expires < expires {
			best.found, best.expires, best.access, best.entry = true, expires, access, entry
		}
	}
	if !best.found {
		return authCredentials{}, errors.New("Grok OAuth credentials not found. Run `grok login` (API keys have no subscription usage).")
	}

	creds := authCredentials{
		accessToken:   best.access,
		clientID:      defaultOIDCClientID,
		tokenEndpoint: defaultTokenEndpoint,
		authPath:      authPath,
	}
	creds.refreshToken, _ = trimmedString(lookup(best.entry, "refresh_token"))
	if id, ok := trimmedString(lookup(best.entry, "oidc_client_id")); ok {
		creds.clientID = id
	}
	if endpoint, ok := trimmedString(lookup(best.entry, "token_endpoint")); ok {
		creds.tokenEndpoint = endpoint
	}
	for _, key := range keys {
		if token, ok := accessTokenOf(object[key]); ok && token == best.access {
			creds.authRegistryKey = key
			break
		}
	}
	if best.expires > 0 {
		creds.expiresAtSecs = &best.expires
	}
	return creds, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// persistRefreshedToken writes a refreshed token back into ~/.grok/auth.json
// (best effort), so the Grok CLI sees it too.
func persistRefreshedToken(creds authCredentials, accessToken, refreshToken string, expiresIn *int64) {
	if creds.authRegistryKey == "" {
		return
	}
	data, err := os.ReadFile(creds.authPath)
	if err != nil {
		return
	}
	registry, err := decodeJSON(data)
	if err != nil {
		return
	}
	entry, ok := lookup(registry, creds.authRegistryKey)
	if !ok {
		return
	}
	fields, ok := entry.(map[string]any)
	if !ok {
		return
	}
	fields["key"] = accessToken
	if refreshToken != "" {
		fields["refresh_token"] = refreshToken
	}
	if expiresIn != nil && *expiresIn > 0 {
		expiresAt := int64(currentUnixSecs()) + *expiresIn
		fields["expires_at"] = formatUnixRFC3339(uint64(max(expiresAt, 0)))
	}
	if out, err := prettyJSON(registry); err == nil {
		_ = os.WriteFile(creds.authPath, out, 0o600)
	}
}

// statusText formats a status code like reqwest's StatusCode Display.
func statusText(code int) string {
	reason := http.StatusText(code)
	if reason == "" {
		reason = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, reason)
}

func isSuccess(code int) bool { return code >= 200 && code < 300 }

func refreshAccessToken(ctx context.Context, client *http.Client, creds *authCredentials) error {
	refresh := strings.TrimSpace(creds.refreshToken)
	if refresh == "" {
		return errors.New("Grok access token expired and no refresh token is available. Run `grok login`.")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {creds.clientID},
		"refresh_token": {refresh},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, creds.tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("Failed to refresh Grok token: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Failed to refresh Grok token: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("Failed to read Grok token refresh response: %w", err)
	}
	if !isSuccess(resp.StatusCode) {
		return fmt.Errorf("Grok token refresh failed (HTTP %s). Run `grok login` again.", statusText(resp.StatusCode))
	}
	value, err := decodeJSON(body)
	if err != nil {
		return fmt.Errorf("Failed to parse Grok token refresh: %w", err)
	}
	access, ok := trimmedString(lookup(value, "access_token"))
	if !ok {
		return errors.New("Grok token refresh did not return access_token")
	}
	newRefresh, hasNewRefresh := trimmedString(lookup(value, "refresh_token"))
	var expiresIn *int64
	if n, ok := intField(value, "expires_in"); ok {
		expiresIn = &n
	}

	persisted := refresh
	if hasNewRefresh {
		persisted = newRefresh
	}
	persistRefreshedToken(*creds, access, persisted, expiresIn)
	creds.accessToken = access
	if hasNewRefresh {
		creds.refreshToken = newRefresh
	}
	if expiresIn != nil && *expiresIn > 0 {
		expiresAt := int64(currentUnixSecs()) + *expiresIn
		creds.expiresAtSecs = &expiresAt
	}
	return nil
}

func grokClientVersion(rt *core.Runtime) string {
	binary := ResolveBinary(rt)
	if BinaryExists(binary) {
		if out, err := runOutput(platform.CLICommand(binary, "", "--version")); err == nil {
			if version, ok := parseVersion(out.Stdout); ok {
				return version
			}
		}
	}
	return fallbackGrokClientVersion
}

func usageRequest(ctx context.Context, target, accessToken, clientVersion string) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json,text/plain,*/*")
	req.Header.Set("x-xai-token-auth", "xai-grok-cli")
	req.Header.Set("x-grok-client-version", clientVersion)
	req.Header.Set("User-Agent", "grok-cli/"+clientVersion)
	return req
}

// optionalJSON returns the decoded body of a successful response, or nil.
func optionalJSON(client *http.Client, req *http.Request) any {
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if !isSuccess(resp.StatusCode) {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	value, err := decodeJSON(body)
	if err != nil {
		return nil
	}
	return value
}

// GetUsage mirrors get_grok_usage: Grok Build subscription usage for the
// account in ~/.grok/auth.json, cached for five minutes.
func GetUsage(ctx context.Context, rt *core.Runtime) (UsageSnapshot, error) {
	nowSecs := currentUnixSecs()
	if cached, ok := loadCachedUsage(nowSecs); ok {
		return cached, nil
	}

	creds, err := loadAuthCredentials()
	if err != nil {
		return UsageSnapshot{}, err
	}
	clientVersion := grokClientVersion(rt)
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Refresh when expired or within 60s of expiry.
	if creds.expiresAtSecs != nil && *creds.expiresAtSecs <= int64(nowSecs)+60 {
		_ = refreshAccessToken(ctx, client, &creds)
	}

	fetchBilling := func() (*http.Response, error) {
		resp, err := client.Do(usageRequest(ctx, billingURL, creds.accessToken, clientVersion))
		if err != nil {
			return nil, fmt.Errorf("Failed to fetch Grok billing usage: %w", err)
		}
		return resp, nil
	}
	resp, err := fetchBilling()
	if err != nil {
		return UsageSnapshot{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		if err := refreshAccessToken(ctx, client, &creds); err != nil {
			return UsageSnapshot{}, err
		}
		if resp, err = fetchBilling(); err != nil {
			return UsageSnapshot{}, err
		}
	}
	defer resp.Body.Close()
	if !isSuccess(resp.StatusCode) {
		return UsageSnapshot{}, fmt.Errorf("Grok billing usage request failed (HTTP %s).", statusText(resp.StatusCode))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to parse Grok billing usage: %w", err)
	}
	billing, err := decodeJSON(body)
	if err != nil {
		return UsageSnapshot{}, fmt.Errorf("Failed to parse Grok billing usage: %w", err)
	}

	user := optionalJSON(client, usageRequest(ctx, cliUserURL, creds.accessToken, clientVersion))

	taskReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, taskUsageURL, nil)
	taskReq.Header.Set("Authorization", "Bearer "+creds.accessToken)
	taskReq.Header.Set("Accept", "application/json")
	taskReq.Header.Set("x-xai-token-auth", "xai-grok-cli")
	taskReq.Header.Set("User-Agent", "Grok Build")
	taskUsage := optionalJSON(client, taskReq)

	snapshot := snapshotFromPayloads(billing, user, taskUsage, nowSecs)
	saveCachedUsage(snapshot, nowSecs)
	return snapshot, nil
}

// f64Field reads the first key holding a number, a numeric string, or an
// object with a numeric "val".
func f64Field(value any, keys ...string) *float64 {
	for _, key := range keys {
		v, ok := lookup(value, key)
		if !ok {
			continue
		}
		if n, ok := number(v); ok {
			return &n
		}
		if s, ok := v.(string); ok {
			if n, err := strconv.ParseFloat(s, 64); err == nil {
				return &n
			}
		}
		if inner, ok := lookup(v, "val"); ok {
			if n, ok := number(inner); ok {
				return &n
			}
		}
	}
	return nil
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	}
	return 0, false
}

// stringField reads the first key holding a non-blank string, trimmed.
func stringField(value any, keys ...string) *string {
	for _, key := range keys {
		if s, ok := trimmedString(lookup(value, key)); ok {
			return &s
		}
	}
	return nil
}

func clampPercent(v float64) float64 { return math.Min(math.Max(v, 0), 100) }

func usageWindow(usedPercent *float64, periodEnd *string) *UsageWindowSnapshot {
	if usedPercent == nil {
		return nil
	}
	window := &UsageWindowSnapshot{UsedPercent: clampPercent(*usedPercent)}
	if periodEnd != nil {
		if secs, ok := parseRFC3339Secs(*periodEnd); ok {
			resets := uint64(max(secs, 0))
			window.ResetsAt = &resets
		}
	}
	return window
}

func normalizePlanType(tier string) string {
	switch tier {
	case "XPremiumPlus", "SUBSCRIPTION_TIER_X_PREMIUM_PLUS":
		return "X Premium+"
	case "XPremium", "SUBSCRIPTION_TIER_X_PREMIUM":
		return "X Premium"
	case "SuperGrok", "SUBSCRIPTION_TIER_SUPER_GROK":
		return "SuperGrok"
	}
	return tier
}

// snapshotFromPayloads maps the billing, user, and task-usage responses. user
// and taskUsage are nil when their request failed.
func snapshotFromPayloads(billing, user, taskUsage any, fetchedAt uint64) UsageSnapshot {
	config := billing
	if c, ok := lookup(billing, "config"); ok {
		config = c
	}
	period, _ := lookup(config, "currentPeriod")
	periodStart := stringField(period, "start")
	if periodStart == nil {
		periodStart = stringField(config, "billingPeriodStart", "periodStart")
	}
	periodEnd := stringField(period, "end")
	if periodEnd == nil {
		periodEnd = stringField(config, "billingPeriodEnd", "periodEnd")
	}

	weeklyPercent := f64Field(config, "creditUsagePercent", "weeklyLimitPercent")
	if weeklyPercent == nil {
		weeklyPercent = f64Field(billing, "creditUsagePercent")
	}

	products := []ProductUsageSnapshot{}
	productUsage, ok := lookup(config, "productUsage")
	if !ok {
		productUsage, _ = lookup(billing, "productUsage")
	}
	items, _ := productUsage.([]any)
	for _, item := range items {
		name := "unknown"
		if s := stringField(item, "product", "name"); s != nil {
			name = *s
		}
		if pct := f64Field(item, "usagePercent", "usedPercent", "usage"); pct != nil {
			products = append(products, ProductUsageSnapshot{Product: name, UsedPercent: clampPercent(*pct)})
		}
	}

	var buildPercent *float64
	for _, p := range products {
		name := strings.ToLower(p.Product)
		if strings.Contains(name, "build") || strings.Contains(name, "code") {
			buildPercent = &p.UsedPercent
			break
		}
	}
	if buildPercent == nil && len(products) > 0 {
		buildPercent = &products[0].UsedPercent
	}

	var planType *string
	if user != nil {
		planType = stringField(user, "subscriptionTier", "subscription_tier", "tier")
	}
	if planType == nil {
		planType = stringField(config, "subscriptionTier", "planType", "plan")
	}
	if planType != nil {
		normalized := normalizePlanType(*planType)
		planType = &normalized
	}

	var hasCodeAccess *bool
	if access, ok := firstPresent(user, "hasGrokCodeAccess", "has_grok_code_access"); ok {
		if b, isBool := access.(bool); isBool {
			hasCodeAccess = &b
		}
	}

	snapshot := UsageSnapshot{
		PlanType:          planType,
		Weekly:            usageWindow(weeklyPercent, periodEnd),
		Session:           usageWindow(buildPercent, periodEnd),
		Products:          products,
		HasGrokCodeAccess: hasCodeAccess,
		PeriodStart:       periodStart,
		PeriodEnd:         periodEnd,
		FetchedAt:         fetchedAt,
	}
	if taskUsage != nil {
		snapshot.FrequentUsed = f64Field(taskUsage, "frequentUsage", "frequent_usage")
		snapshot.FrequentLimit = f64Field(taskUsage, "frequentLimit", "frequent_limit")
		snapshot.OccasionalUsed = f64Field(taskUsage, "occasionalUsage", "occasional_usage")
		snapshot.OccasionalLimit = f64Field(taskUsage, "occasionalLimit", "occasional_limit")
	}
	return snapshot
}
