package preferences

import "strings"

// ResolveHTTPBindHost is Rust's resolve_http_server_bind_host: an explicit
// bind host wins, else the legacy localhost-only flag.
func ResolveHTTPBindHost(p AppPreferences) string {
	if p.HTTPServerBindHost != nil {
		if h := strings.TrimSpace(*p.HTTPServerBindHost); h != "" {
			return h
		}
	}
	if p.HTTPServerLocalhostOnly {
		return "127.0.0.1"
	}
	return "0.0.0.0"
}
