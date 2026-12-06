package codex

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

var (
	oauthRefreshURL = "https://auth.openai.com/oauth/token"
	usageURL        = "https://chatgpt.com/backend-api/wham/usage"
)

const (
	oauthClientID = "app_EMoamEEZ73f0CkXaXp7hrann"
	userAgent     = "Jean-App/1.0"
	keychainName  = "Codex Auth"
)

// usageClient mirrors build_usage_client (15 s timeout).
var usageClient = &http.Client{Timeout: 15 * time.Second}

// authTokens is the "tokens" object of Codex's auth.json. Rust drops unknown
// keys here and writes absent ones as null; so does this type.
type authTokens struct {
	AccessToken  *string `json:"access_token"`
	RefreshToken *string `json:"refresh_token"`
	IDToken      *string `json:"id_token"`
	AccountID    *string `json:"account_id"`
}

// authFile is Codex's auth.json. Extra keeps every other top-level key, like
// serde's #[serde(flatten)], so a rewrite does not lose Codex's own fields.
type authFile struct {
	Tokens       *authTokens
	LastRefresh  *string
	OpenAIAPIKey *string
	Extra        map[string]json.RawMessage
}

func (a *authFile) UnmarshalJSON(data []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	if obj == nil {
		return errors.New("invalid type: null, expected struct CodexAuthFile")
	}
	*a = authFile{}
	for key, value := range obj {
		var err error
		switch key {
		case "tokens":
			err = json.Unmarshal(value, &a.Tokens)
		case "last_refresh":
			err = json.Unmarshal(value, &a.LastRefresh)
		case "OPENAI_API_KEY":
			err = json.Unmarshal(value, &a.OpenAIAPIKey)
		default:
			if a.Extra == nil {
				a.Extra = map[string]json.RawMessage{}
			}
			a.Extra[key] = value
		}
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// MarshalJSON writes the known keys first, in Rust's field order, then the
// extra keys sorted.
func (a authFile) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	write := func(key string, value any) error {
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		v, err := json.Marshal(value)
		if err != nil {
			return err
		}
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
		return nil
	}
	if err := write("tokens", a.Tokens); err != nil {
		return nil, err
	}
	if err := write("last_refresh", a.LastRefresh); err != nil {
		return nil, err
	}
	if err := write("OPENAI_API_KEY", a.OpenAIAPIKey); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(a.Extra))
	for k := range a.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := write(k, a.Extra[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// authSource is where the auth payload came from: a file, or the macOS keychain.
type authSource struct {
	path     string
	keychain bool
}

func pushCodexHomeAuthPath(paths []string, codexHome string, inWSL bool, distro string) []string {
	trimmed := strings.TrimSpace(codexHome)
	if trimmed == "" {
		return paths
	}
	if inWSL {
		if strings.HasPrefix(trimmed, "/") {
			paths = append(paths, platform.WSLToWinPath(path.Join(trimmed, "auth.json"), distro))
		}
		return paths
	}
	return append(paths, filepath.Join(trimmed, "auth.json"))
}

func pushHostAuthPaths(paths []string, hostHome, codexHome string) []string {
	paths = pushCodexHomeAuthPath(paths, codexHome, false, "")
	if hostHome != "" {
		paths = append(paths,
			filepath.Join(hostHome, ".config", "codex", "auth.json"),
			filepath.Join(hostHome, ".codex", "auth.json"))
	}
	return paths
}

func pushWSLAuthPaths(paths []string, wslHome, codexHome, distro string) []string {
	paths = pushCodexHomeAuthPath(paths, codexHome, true, distro)
	home := strings.TrimSpace(wslHome)
	if home == "" {
		return paths
	}
	for _, unixPath := range []string{home + "/.config/codex/auth.json", home + "/.codex/auth.json"} {
		paths = append(paths, platform.WSLToWinPath(unixPath, distro))
	}
	return paths
}

// buildAuthPaths lists auth.json candidates in lookup order. WSL paths come
// first when the Codex binary lives inside WSL (a Unix path, or unknown).
// Empty strings mean "not set".
func buildAuthPaths(codexHome, hostHome, wslHome string, wslEnabled bool, distro, binaryPath string) []string {
	var paths []string
	if wslEnabled && (binaryPath == "" || strings.HasPrefix(binaryPath, "/")) {
		paths = pushWSLAuthPaths(paths, wslHome, codexHome, distro)
	}
	paths = pushHostAuthPaths(paths, hostHome, codexHome)
	// Vec::dedup: drop consecutive duplicates only.
	out := paths[:0]
	for i, p := range paths {
		if i == 0 || p != paths[i-1] {
			out = append(out, p)
		}
	}
	return out
}

func authPaths(binaryPath string) []string {
	home, _ := os.UserHomeDir()
	wsl := platform.GetWSLConfig()
	wslHome := ""
	if wsl.Enabled {
		wslHome, _ = platform.GetWSLHomeDir(wsl.Distro)
	}
	return buildAuthPaths(os.Getenv("CODEX_HOME"), home, wslHome, wsl.Enabled, wsl.Distro, binaryPath)
}

// codexAuthTimestamp formats t like chrono's to_rfc3339_opts(AutoSi, true),
// which is how Codex writes AuthDotJson.last_refresh. Codex rejects the whole
// auth file when this field does not parse.
func codexAuthTimestamp(t time.Time) string {
	t = t.UTC()
	layout := "2006-01-02T15:04:05"
	switch ns := t.Nanosecond(); {
	case ns == 0:
	case ns%1_000_000 == 0:
		layout += ".000"
	case ns%1_000 == 0:
		layout += ".000000"
	default:
		layout += ".000000000"
	}
	return t.Format(layout) + "Z"
}

// chronoMaxTimestamp is the last second chrono's DateTime<Utc> can hold.
const chronoMaxTimestamp = 8_210_298_412_799

// normalizeLastRefresh rewrites an epoch-seconds last_refresh (written by
// older Jean versions, issue #880) as RFC 3339. It reports a change.
func normalizeLastRefresh(a *authFile) bool {
	if a.LastRefresh == nil {
		return false
	}
	s := *a.LastRefresh
	for _, b := range []byte(s) {
		if b < '0' || b > '9' {
			return false
		}
	}
	secs, err := strconv.ParseInt(s, 10, 64)
	if err != nil || secs > chronoMaxTimestamp {
		return false
	}
	a.LastRefresh = core.Ptr(codexAuthTimestamp(time.Unix(secs, 0)))
	return true
}

// repairAuth fixes an auth payload Jean corrupted before, so Codex reads it again.
func repairAuth(source authSource, a *authFile) {
	if normalizeLastRefresh(a) {
		if err := persistAuth(source, a); err != nil {
			log.Printf("Could not repair Codex auth last_refresh: %v", err)
		}
	}
}

func readAuthFile(path string) (authSource, authFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return authSource{}, authFile{}, fmt.Errorf("Failed to read Codex auth file %s: %v", path, err)
	}
	var a authFile
	if err := json.Unmarshal(data, &a); err != nil {
		return authSource{}, authFile{}, fmt.Errorf("Failed to parse Codex auth file JSON (%s): %v", path, err)
	}
	source := authSource{path: path}
	repairAuth(source, &a)
	return source, a, nil
}

func loadAuthForBinary(binaryPath string) (authSource, authFile, error) {
	for _, p := range authPaths(binaryPath) {
		if platform.Exists(p) {
			return readAuthFile(p)
		}
	}
	if runtime.GOOS == "darwin" {
		if a, ok := loadAuthFromKeychain(); ok {
			source := authSource{keychain: true}
			repairAuth(source, &a)
			return source, a, nil
		}
	}
	return authSource{}, authFile{}, errors.New("Codex auth not found. Run `codex` to authenticate.")
}

func persistAuth(source authSource, a *authFile) error {
	if source.keychain {
		payload, err := json.Marshal(a)
		if err != nil {
			return fmt.Errorf("Failed to serialize Codex keychain payload: %v", err)
		}
		_, stderr, ok, err := runCommand(platform.SilentCommand("security",
			"add-generic-password", "-U", "-s", keychainName, "-a", "codex", "-w", string(payload)))
		if err != nil {
			return fmt.Errorf("Failed to update Codex keychain entry: %v", err)
		}
		if ok {
			return nil
		}
		if msg := strings.TrimSpace(stderr); msg != "" {
			return fmt.Errorf("Failed to update Codex keychain entry: %s", msg)
		}
		return errors.New("Failed to update Codex keychain entry.")
	}

	if err := os.MkdirAll(filepath.Dir(source.path), 0o755); err != nil {
		return fmt.Errorf("Failed to create Codex auth directory %s: %v", filepath.Dir(source.path), err)
	}
	compact, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("Failed to serialize Codex auth JSON: %v", err)
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, compact, "", "  ")
	// Existing files keep their mode; a new auth file holds tokens, so 0600.
	if err := os.WriteFile(source.path, pretty.Bytes(), 0o600); err != nil {
		return fmt.Errorf("Failed to write Codex auth file %s: %v", source.path, err)
	}
	return nil
}

// parseAuthPayload reads a keychain payload: JSON, or hex-encoded JSON.
func parseAuthPayload(raw string) (authFile, bool) {
	var a authFile
	if json.Unmarshal([]byte(raw), &a) == nil {
		return a, true
	}
	trimmed := strings.TrimSpace(raw)
	for strings.HasPrefix(trimmed, "0x") || strings.HasPrefix(trimmed, "0X") {
		trimmed = trimmed[2:]
	}
	if trimmed == "" {
		return authFile{}, false
	}
	decoded, err := hex.DecodeString(trimmed)
	if err != nil {
		return authFile{}, false
	}
	if json.Unmarshal(decoded, &a) != nil {
		return authFile{}, false
	}
	return a, true
}

func loadAuthFromKeychain() (authFile, bool) {
	stdout, _, ok, err := runCommand(platform.SilentCommand("security", "find-generic-password", "-s", keychainName, "-w"))
	if err != nil || !ok {
		return authFile{}, false
	}
	return parseAuthPayload(strings.TrimSpace(stdout))
}

// refreshResponse is the OAuth token refresh answer.
type refreshResponse struct {
	AccessToken      *string `json:"access_token"`
	RefreshToken     *string `json:"refresh_token"`
	IDToken          *string `json:"id_token"`
	AccountID        *string `json:"account_id"`
	ChatgptAccountID *string `json:"chatgpt_account_id"`
	ChatgptPlanType  *string `json:"chatgpt_plan_type"`
}

// refreshAccessToken exchanges the refresh token for a new access token and
// persists it. It returns nil without error when the server answers with a
// status other than 2xx, 400, or 401.
func refreshAccessToken(ctx context.Context, source authSource, a *authFile) (*refreshResponse, error) {
	if a.Tokens == nil || a.Tokens.RefreshToken == nil {
		return nil, errors.New("Codex refresh token missing. Run `codex` to authenticate again.")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {oauthClientID},
		"refresh_token": {*a.Tokens.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthRefreshURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("Failed to refresh Codex token: %v", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := usageClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to refresh Codex token: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest {
		var body map[string]json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&body)
		switch refreshErrorCode(body) {
		case "refresh_token_expired":
			return nil, errors.New("Codex session expired. Run `codex` to log in again.")
		case "refresh_token_reused":
			return nil, errors.New("Codex token conflict. Run `codex` to log in again.")
		case "refresh_token_invalidated":
			return nil, errors.New("Codex token revoked. Run `codex` to log in again.")
		default:
			return nil, errors.New("Codex token expired. Run `codex` to log in again.")
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil
	}

	var refreshed refreshResponse
	if err := json.NewDecoder(resp.Body).Decode(&refreshed); err != nil {
		return nil, fmt.Errorf("Failed to parse Codex token refresh response: %v", err)
	}
	if refreshed.AccessToken == nil {
		return nil, errors.New("Failed to parse Codex token refresh response: missing field `access_token`")
	}

	tokens := authTokens{}
	if a.Tokens != nil {
		tokens = *a.Tokens
	}
	tokens.AccessToken = refreshed.AccessToken
	if refreshed.ChatgptAccountID != nil {
		tokens.AccountID = refreshed.ChatgptAccountID
	} else if refreshed.AccountID != nil {
		tokens.AccountID = refreshed.AccountID
	}
	if refreshed.RefreshToken != nil {
		tokens.RefreshToken = refreshed.RefreshToken
	}
	if refreshed.IDToken != nil {
		tokens.IDToken = refreshed.IDToken
	}
	a.Tokens = &tokens
	a.LastRefresh = core.Ptr(codexAuthTimestamp(time.Now()))

	if err := persistAuth(source, a); err != nil {
		log.Printf("Codex token refresh succeeded but could not persist auth: %v", err)
	}
	return &refreshed, nil
}

// refreshErrorCode reads error.code, a string error, or code from an OAuth
// error body; "token_expired" when none is a string.
func refreshErrorCode(body map[string]json.RawMessage) string {
	if raw, ok := body["error"]; ok {
		var nested map[string]json.RawMessage
		if json.Unmarshal(raw, &nested) == nil && nested != nil {
			raw = nested["code"]
		}
		if code, ok := jsonString(raw); ok {
			return code
		}
	}
	if code, ok := jsonString(body["code"]); ok {
		return code
	}
	return "token_expired"
}

// jsonString is serde_json's Value::as_str: the value when raw is a JSON string.
func jsonString(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// RefreshAppServerAuthTokens answers the Codex app-server's
// chatgptAuthTokens/refresh request (Rust refresh_codex_app_server_auth_tokens).
// previousAccountID ("" for none) is used when the refresh carries no account id.
func RefreshAppServerAuthTokens(ctx context.Context, rt *core.Runtime, previousAccountID string) (AppServerAuthTokens, error) {
	binary, err := resolveBinary(rt)
	if err != nil {
		return AppServerAuthTokens{}, err
	}
	source, a, err := loadAuthForBinary(binary)
	if err != nil {
		return AppServerAuthTokens{}, err
	}
	refreshed, err := refreshAccessToken(ctx, source, &a)
	if err != nil {
		return AppServerAuthTokens{}, err
	}
	if refreshed == nil {
		return AppServerAuthTokens{}, errors.New("Codex token refresh failed.")
	}
	if a.Tokens == nil || a.Tokens.AccessToken == nil {
		return AppServerAuthTokens{}, errors.New("Codex access token missing. Run `codex` to authenticate.")
	}
	accountID := previousAccountID
	if a.Tokens.AccountID != nil {
		accountID = *a.Tokens.AccountID
	} else if previousAccountID == "" {
		return AppServerAuthTokens{}, errors.New("Codex account id missing. Run `codex` to authenticate again.")
	}
	return AppServerAuthTokens{
		AccessToken:      *a.Tokens.AccessToken,
		ChatgptAccountID: accountID,
		ChatgptPlanType:  refreshed.ChatgptPlanType,
	}, nil
}
