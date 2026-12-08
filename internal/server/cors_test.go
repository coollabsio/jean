package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The MyGo desktop window calls remote servers from its own origin.
func TestCORSAllowsTheDesktopWindowOrigins(t *testing.T) {
	t.Setenv("JEAN_ALLOWED_ORIGINS", "")
	h := withCORS(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for origin, want := range map[string]bool{
		"mygo://localhost":      true,
		"http://mygo.localhost": true,
		"http://localhost:1420": true,
		"https://evil.example":  false,
	} {
		req := httptest.NewRequest("GET", "/api/init", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin") == origin; got != want {
			t.Errorf("%s: allowed=%v, want %v", origin, got, want)
		}
	}
}
