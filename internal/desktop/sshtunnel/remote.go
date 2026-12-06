package sshtunnel

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// Validation and readiness checks shared with remote install (Rust
// src-tauri/src/remote_install.rs). Remote install imports them from here.

// ValidateSSHUser accepts letters, digits, ., _, - and $, up to 64 bytes.
func ValidateSSHUser(user string) error {
	user = strings.TrimSpace(user)
	if user == "" {
		return errors.New("SSH user is required.")
	}
	if len(user) > 64 {
		return errors.New("SSH user is too long.")
	}
	for _, c := range user {
		if !isASCIIAlnum(c) && !strings.ContainsRune("_-.$", c) {
			return errors.New("SSH user may only contain letters, numbers, ., _, -, or $.")
		}
	}
	return nil
}

// ValidateHost accepts a hostname or IP address, not a URL.
func ValidateHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("Host or IP address is required.")
	}
	if len(host) > 253 {
		return errors.New("Host is too long.")
	}
	if strings.ContainsFunc(host, unicode.IsSpace) || strings.ContainsAny(host, "/?") ||
		strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return errors.New("Enter a hostname or IP address (not a URL).")
	}
	return nil
}

func ValidatePort(port uint16, label string) error {
	if port == 0 {
		return fmt.Errorf("%s must be between 1 and 65535.", label)
	}
	return nil
}

const httpTimeout = 5 * time.Second

// healthClient never follows redirects or uses a proxy, like Rust's raw
// HTTP/1.1 GET.
var healthClient = &http.Client{
	Timeout: httpTimeout,
	Transport: &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// CheckRemoteReady probes /healthz, /readyz and, with a token, /api/auth on
// a jean-server base URL.
func CheckRemoteReady(url, token string) error {
	base := strings.TrimRight(url, "/")
	status, _, err := httpGetStatus(base + "/healthz")
	if err != nil {
		return fmt.Errorf("healthz: %v", err)
	}
	if status != 200 {
		return fmt.Errorf("healthz returned HTTP %d", status)
	}
	status, body, err := httpGetStatus(base + "/readyz")
	if err != nil {
		return fmt.Errorf("readyz: %v", err)
	}
	if status != 200 {
		return fmt.Errorf("readyz returned HTTP %d: %s", status, strings.TrimSpace(body))
	}
	if token == "" {
		return nil
	}
	status, body, err = httpGetStatus(base + "/api/auth?token=" + encodeQueryValue(token))
	if err != nil {
		return fmt.Errorf("api/auth: %v", err)
	}
	if status != 200 {
		return fmt.Errorf("api/auth returned HTTP %d: %s", status, strings.TrimSpace(body))
	}
	if !strings.Contains(body, `"ok":true`) && !strings.Contains(body, `"ok": true`) {
		return fmt.Errorf("api/auth rejected token: %s", strings.TrimSpace(body))
	}
	return nil
}

func httpGetStatus(url string) (int, string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, "", fmt.Errorf("Invalid URL: %s", url)
	}
	req.Header.Set("User-Agent", "jean-remote-install")
	resp, err := healthClient.Do(req)
	if err != nil {
		// The *url.Error text repeats the URL, which can hold the token.
		var cause error = err
		if unwrapped := errors.Unwrap(err); unwrapped != nil {
			cause = unwrapped
		}
		return 0, "", fmt.Errorf("Could not connect to %s: %v", req.URL.Host, cause)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, "", fmt.Errorf("HTTP read failed: %v", err)
	}
	return resp.StatusCode, string(body), nil
}

// encodeQueryValue percent-encodes everything but unreserved characters.
func encodeQueryValue(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x80 && (isASCIIAlnum(rune(b)) || strings.IndexByte("-_.~", b) >= 0) {
			out.WriteByte(b)
		} else {
			fmt.Fprintf(&out, "%%%02X", b)
		}
	}
	return out.String()
}
