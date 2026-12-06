package claude

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

const (
	credentialsFile   = ".claude/.credentials.json"
	keychainService   = "Claude Code-credentials"
	errNoCredentials  = "Claude credentials not found. Run `claude` to authenticate."
	errWSLCredentials = "Claude credentials not found inside WSL distro %s. Run `claude` inside WSL to authenticate."
)

// oauthCredentials is the claudeAiOauth object. Extra keeps every field Jean
// does not know, so rotating a token never strips Claude CLI data (a partial
// object can log the user out).
type oauthCredentials struct {
	AccessToken      *string
	RefreshToken     *string
	ExpiresAt        *uint64
	SubscriptionType *string
	RateLimitTier    *string
	Scopes           *[]string
	Extra            map[string]json.RawMessage
}

// credentialsFileData is ~/.claude/.credentials.json.
type credentialsFileData struct {
	ClaudeAiOauth *oauthCredentials
	Extra         map[string]json.RawMessage
}

func (o *oauthCredentials) UnmarshalJSON(data []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*o = oauthCredentials{Extra: map[string]json.RawMessage{}}
	for key, value := range obj {
		var err error
		switch key {
		case "accessToken":
			err = json.Unmarshal(value, &o.AccessToken)
		case "refreshToken":
			err = json.Unmarshal(value, &o.RefreshToken)
		case "expiresAt":
			o.ExpiresAt = optU64(value)
		case "subscriptionType":
			err = json.Unmarshal(value, &o.SubscriptionType)
		case "rateLimitTier":
			err = json.Unmarshal(value, &o.RateLimitTier)
		case "scopes":
			err = json.Unmarshal(value, &o.Scopes)
		default:
			o.Extra[key] = value
		}
		if err != nil {
			return fmt.Errorf("%s: %v", key, err)
		}
	}
	return nil
}

// MarshalJSON writes the known fields first (null when absent, as serde
// does), then the unknown ones.
func (o oauthCredentials) MarshalJSON() ([]byte, error) {
	return marshalWithExtra([]field{
		{"accessToken", o.AccessToken},
		{"refreshToken", o.RefreshToken},
		{"expiresAt", o.ExpiresAt},
		{"subscriptionType", o.SubscriptionType},
		{"rateLimitTier", o.RateLimitTier},
		{"scopes", o.Scopes},
	}, o.Extra)
}

func (c *credentialsFileData) UnmarshalJSON(data []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*c = credentialsFileData{Extra: map[string]json.RawMessage{}}
	for key, value := range obj {
		if key != "claudeAiOauth" {
			c.Extra[key] = value
			continue
		}
		if err := json.Unmarshal(value, &c.ClaudeAiOauth); err != nil {
			return fmt.Errorf("claudeAiOauth: %v", err)
		}
	}
	return nil
}

func (c credentialsFileData) MarshalJSON() ([]byte, error) {
	return marshalWithExtra([]field{{"claudeAiOauth", c.ClaudeAiOauth}}, c.Extra)
}

type field struct {
	key   string
	value any
}

func marshalWithExtra(known []field, extra map[string]json.RawMessage) ([]byte, error) {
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
	for _, f := range known {
		if err := write(f.key, f.value); err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := write(k, extra[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// optU64 mirrors de_opt_u64: a non-negative integer or a numeric string.
func optU64(raw json.RawMessage) *uint64 {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return nil
	}
	var s string
	switch t := v.(type) {
	case json.Number:
		s = t.String()
	case string:
		s = t
	default:
		return nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// optF64 mirrors de_opt_f64: a number or a numeric string.
func optF64(raw json.RawMessage) *float64 {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return nil
	}
	var s string
	switch t := v.(type) {
	case json.Number:
		s = t.String()
	case string:
		s = t
	default:
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

// credentialSource is where credentials were loaded from, so a rotated
// token is written back to the same place.
type credentialSource struct {
	kind   sourceKind
	path   string // file or WSL path
	distro string // WSL only
}

type sourceKind int

const (
	sourceFile sourceKind = iota
	sourceWSLFile
	sourceKeychain
)

func parseCredentials(raw []byte) (credentialsFileData, error) {
	var c credentialsFileData
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("Failed to parse Claude credentials JSON: %v", err)
	}
	return c, nil
}

// parseCredentialsJSON accepts plain JSON or the hex-encoded JSON some
// keychain entries hold.
func parseCredentialsJSON(raw string) (credentialsFileData, bool) {
	if c, err := parseCredentials([]byte(raw)); err == nil {
		return c, true
	}
	trimmed := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "0x"), "0X")
	if trimmed == "" {
		return credentialsFileData{}, false
	}
	decoded, err := hex.DecodeString(trimmed)
	if err != nil {
		return credentialsFileData{}, false
	}
	c, err := parseCredentials(decoded)
	return c, err == nil
}

func credentialsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("No home directory found")
	}
	return filepath.Join(home, filepath.FromSlash(credentialsFile)), nil
}

func wslCredentialsPath(home string) string {
	return strings.TrimRight(home, "/") + "/" + credentialsFile
}

func (c credentialsFileData) hasAccessToken() bool {
	return c.ClaudeAiOauth != nil && c.ClaudeAiOauth.AccessToken != nil
}

func readWSLCredentials(distro, path string) (credentialsFileData, error) {
	out, err := platform.WSLAwareCommand("cat", "", path).Output()
	if err != nil {
		if isExitError(err) {
			return credentialsFileData{}, fmt.Errorf(errWSLCredentials, distro)
		}
		return credentialsFileData{}, fmt.Errorf("Failed to read Claude credentials inside WSL: %v", err)
	}
	return parseCredentials(out)
}

func loadKeychainCredentials() (credentialsFileData, bool) {
	if runtime.GOOS != "darwin" {
		return credentialsFileData{}, false
	}
	out, err := platform.SilentCommand("security", "find-generic-password", "-s", keychainService, "-w").Output()
	if err != nil {
		return credentialsFileData{}, false
	}
	return parseCredentialsJSON(strings.TrimSpace(string(out)))
}

// loadCredentials finds the Claude OAuth credentials: inside the distro in
// WSL mode, else the macOS keychain (Claude Code's source of truth), else
// ~/.claude/.credentials.json.
func loadCredentials() (credentialSource, credentialsFileData, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		home, err := platform.GetWSLHomeDir(wsl.Distro)
		if err != nil {
			return credentialSource{}, credentialsFileData{}, err
		}
		path := wslCredentialsPath(home)
		creds, err := readWSLCredentials(wsl.Distro, path)
		if err != nil {
			return credentialSource{}, credentialsFileData{}, err
		}
		if creds.hasAccessToken() {
			return credentialSource{kind: sourceWSLFile, path: path, distro: wsl.Distro}, creds, nil
		}
		return credentialSource{}, credentialsFileData{}, fmt.Errorf(errWSLCredentials, wsl.Distro)
	}

	if creds, ok := loadKeychainCredentials(); ok && creds.hasAccessToken() {
		return credentialSource{kind: sourceKeychain}, creds, nil
	}

	path, err := credentialsPath()
	if err != nil {
		return credentialSource{}, credentialsFileData{}, err
	}
	if platform.Exists(path) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return credentialSource{}, credentialsFileData{}, fmt.Errorf("Failed to read Claude credentials file: %v", err)
		}
		creds, err := parseCredentials(raw)
		if err != nil {
			return credentialSource{}, credentialsFileData{}, err
		}
		if creds.hasAccessToken() {
			return credentialSource{kind: sourceFile, path: path}, creds, nil
		}
	}
	return credentialSource{}, credentialsFileData{}, fmt.Errorf(errNoCredentials)
}

func reloadCredentials(source credentialSource) (credentialsFileData, error) {
	switch source.kind {
	case sourceWSLFile:
		return readWSLCredentials(source.distro, source.path)
	case sourceKeychain:
		creds, ok := loadKeychainCredentials()
		if !ok {
			return creds, fmt.Errorf("Claude keychain credentials unavailable on re-read")
		}
		return creds, nil
	default:
		raw, err := os.ReadFile(source.path)
		if err != nil {
			return credentialsFileData{}, fmt.Errorf("Failed to re-read Claude credentials file: %v", err)
		}
		return parseCredentials(raw)
	}
}

func persistCredentials(source credentialSource, data credentialsFileData) error {
	// Minified: Claude can break on keychain values with embedded newlines.
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("Failed to serialize Claude credentials: %v", err)
	}
	switch source.kind {
	case sourceWSLFile:
		if err := platform.WSLWriteBytes(source.distro, source.path, payload); err != nil {
			return fmt.Errorf("Failed to write Claude credentials inside WSL: %v", err)
		}
		return nil
	case sourceKeychain:
		cmd := platform.SilentCommand("security", "add-generic-password", "-U", "-s", keychainService, "-a", "claude", "-w", string(payload))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if !isExitError(err) {
				return fmt.Errorf("Failed to update Claude credentials keychain: %v", err)
			}
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return fmt.Errorf("Failed to update Claude credentials keychain: %s", msg)
			}
			return fmt.Errorf("Failed to update Claude credentials keychain.")
		}
		return nil
	default:
		dir := filepath.Dir(source.path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("Failed to create Claude credentials directory %s: %v", dir, err)
		}
		if err := os.WriteFile(source.path, payload, 0o644); err != nil {
			return fmt.Errorf("Failed to write Claude credentials file: %v", err)
		}
		return nil
	}
}

func trimmedToken(token *string) string {
	if token == nil {
		return ""
	}
	return strings.TrimSpace(*token)
}

func (c credentialsFileData) accessToken() string {
	if c.ClaudeAiOauth == nil {
		return ""
	}
	return trimmedToken(c.ClaudeAiOauth.AccessToken)
}

func (c credentialsFileData) refreshToken() string {
	if c.ClaudeAiOauth == nil {
		return ""
	}
	return trimmedToken(c.ClaudeAiOauth.RefreshToken)
}

// persistIfUnchanged writes data only when the stored access/refresh pair is
// still the one the refresh started from, so a concurrent `claude` login is
// never clobbered. It reports whether it wrote.
func persistIfUnchanged(source credentialSource, expectedAccess, expectedRefresh *string, data credentialsFileData) (bool, error) {
	current, err := reloadCredentials(source)
	if err != nil {
		log.Printf("Claude credential re-read before persist failed: %v", err)
		// Write anyway: losing a rotated refresh token is worse.
		return true, persistCredentials(source, data)
	}
	if current.accessToken() != trimmedToken(expectedAccess) || current.refreshToken() != trimmedToken(expectedRefresh) {
		log.Printf("Claude credentials changed during refresh; skipping write to avoid clobbering login")
		return false, nil
	}
	return true, persistCredentials(source, data)
}

// tokenNeedsRefresh: refresh 5 minutes before expiry. A missing expiresAt
// never forces a refresh (the token may still work). expiresAt is epoch
// milliseconds; small values are read as seconds.
func tokenNeedsRefresh(o *oauthCredentials, nowMs uint64) bool {
	if o.ExpiresAt == nil {
		return false
	}
	expiresMs := *o.ExpiresAt
	if expiresMs <= 1_000_000_000_000 {
		expiresMs = satMul(expiresMs, 1000)
	}
	return satAdd(nowMs, 5*60*1000) >= expiresMs
}

// oauthHasUsageScope: the usage endpoint needs user:profile. Credentials
// without a scopes list predate it and are allowed.
func oauthHasUsageScope(o *oauthCredentials) bool {
	if o.Scopes == nil || len(*o.Scopes) == 0 {
		return true
	}
	for _, s := range *o.Scopes {
		if s == "user:profile" {
			return true
		}
	}
	return false
}

func isExitError(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr)
}

func satAdd(a, b uint64) uint64 {
	if a+b < a {
		return ^uint64(0)
	}
	return a + b
}

func satMul(a, b uint64) uint64 {
	if a != 0 && (a*b)/a != b {
		return ^uint64(0)
	}
	return a * b
}

func satSub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}
