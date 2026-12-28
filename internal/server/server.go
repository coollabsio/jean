// Package server is Jean's HTTP and WebSocket server for web access and
// remote clients. It keeps the routes, auth rules, and wire format of earlier
// Jean versions, so older desktop apps still connect.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean"
	"github.com/coollabsio/jean/internal/core"
)

// Config selects where the server listens and how clients sign in.
type Config struct {
	Host          string // bind address: an IP literal or "localhost"
	Port          int
	Token         string
	TokenRequired bool
	Frontend      fs.FS // built frontend; nil serves JEAN_DIST_DIR, else the embedded one
	AppVersion    string
}

// Server is a running HTTP server.
type Server struct {
	cfg        Config
	tokenMu    sync.RWMutex
	token      string // cfg.Token until rotateToken replaces it
	rt         *core.Runtime
	http       *http.Server
	listener   net.Listener
	bindIP     net.IP
	url        string
	sessions   *webSessions
	cookieName string
	hub        *hub
	unsub      func()
}

// URL is the address clients open.
func (s *Server) URL() string { return s.url }

// Port is the bound port (useful when Config.Port was 0).
func (s *Server) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

// Start binds the listener and serves in the background. The started server
// becomes the process's web access server that get_http_server_status reports.
func Start(rt *core.Runtime, cfg Config) (*Server, error) {
	bindIP, err := parseBindIP(cfg.Host)
	if err != nil {
		return nil, err
	}
	if cfg.Frontend == nil {
		cfg.Frontend = resolveFrontend()
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(bindIP.String(), fmt.Sprint(cfg.Port)))
	if err != nil {
		return nil, fmt.Errorf("Failed to bind to %s:%d: %w", cfg.Host, cfg.Port, err)
	}
	s := &Server{
		cfg:      cfg,
		token:    cfg.Token,
		rt:       rt,
		listener: ln,
		bindIP:   bindIP,
		sessions: loadWebSessions(webSessionsPath(rt)),
		hub:      newHub(),
	}
	s.url = formatHTTPURL(displayHostForBindIP(bindIP), s.Port())
	s.cookieName = cookieName(s.Port())
	s.unsub = rt.Subscribe(s.hub.broadcast)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		// The event hub exists for the server's whole life.
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "http": true, "websocket_broadcaster": true})
	})
	mux.HandleFunc("GET /api/auth", s.handleAuth)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.Handle("GET /ws", s.requireAuth(s.handleWS))
	mux.Handle("POST /api/commit-jobs", s.requireAuth(s.handleStartCommitJob))
	mux.Handle("POST /api/pasted-files", s.requireAuth(s.handleSavePastedFile))
	mux.Handle("GET /api/init", s.requireAuth(s.handleInit))
	mux.Handle("GET /api/version", s.requireAuth(s.handleVersion))
	mux.HandleFunc("GET /", s.handleStatic)

	s.http = &http.Server{Handler: withCORS(s.route(mux)), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP server error: %v", err)
		}
	}()
	log.Printf("HTTP server listening on %s (bind_host: %s, localhost_only: %t)", ln.Addr(), cfg.Host, bindIP.IsLoopback())
	publish(s)
	return s, nil
}

// route serves the wildcard file routes on the raw request path, before
// ServeMux cleans it, because the handlers do their own path checks. Other
// paths with a ".." segment are refused.
func (s *Server) route(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.URL.EscapedPath()
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			for _, route := range []struct {
				prefix string
				handle func(http.ResponseWriter, *http.Request, string)
			}{
				{"/api/files/", s.handleAppDataFile},
				{"/api/project-files/", s.handleProjectFile},
			} {
				prefix, handle := route.prefix, route.handle
				if rest, ok := strings.CutPrefix(raw, prefix); ok && rest != "" {
					filePath, err := url.PathUnescape(rest)
					if err != nil {
						writeText(w, http.StatusBadRequest, "Invalid URL: "+err.Error())
						return
					}
					s.requireAuth(func(w http.ResponseWriter, r *http.Request) { handle(w, r, filePath) }).ServeHTTP(w, r)
					return
				}
			}
		}
		if hasDotDotSegment(raw) || hasDotDotSegment(r.URL.Path) {
			writeText(w, http.StatusForbidden, "Access denied")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func hasDotDotSegment(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// Shutdown stops accepting connections and closes open ones.
func (s *Server) Shutdown(ctx context.Context) error {
	unpublish(s)
	s.unsub()
	s.hub.closeAll()
	log.Print("HTTP server shutting down")
	return s.http.Shutdown(ctx)
}

// resolveFrontend returns the frontend embedded in the binary. JEAN_DIST_DIR
// overrides it with a built dist directory on disk, for frontend development.
func resolveFrontend() fs.FS {
	dir := os.Getenv("JEAN_DIST_DIR")
	if dir == "" {
		return jean.Frontend()
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		if _, err = root.Stat("index.html"); err == nil {
			log.Printf("Serving the web frontend from JEAN_DIST_DIR=%s, not the embedded one", dir)
			return root.FS()
		}
		root.Close()
	}
	log.Printf("JEAN_DIST_DIR=%s has no index.html (%v); serving the embedded frontend", dir, err)
	return jean.Frontend()
}

// --- auth -------------------------------------------------------------------

type authMethod int

const (
	authToken authMethod = iota + 1
	authCookie
)

type httpError struct {
	status int
	msg    string
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// requestToken reads the token from the query or the bearer header. The query
// token wins, for
// browsers that cannot set headers on WebSocket and image requests.
func requestToken(r *http.Request) string {
	if t := r.URL.Query().Get("token"); t != "" {
		return t
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	for _, prefix := range []string{"Bearer ", "bearer "} {
		if rest, ok := strings.CutPrefix(h, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// firstHeaderValue is the first comma-separated value, trimmed and lowercased.
func firstHeaderValue(v string) string {
	first, _, _ := strings.Cut(v, ",")
	return strings.ToLower(strings.TrimSpace(first))
}

// originAllowsCookieAuth blocks cross-site use of the session cookie.
func originAllowsCookieAuth(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	allowed := os.Getenv("JEAN_ALLOWED_ORIGINS")
	if strings.TrimSpace(allowed) == "*" {
		return true
	}
	for _, a := range strings.Split(allowed, ",") {
		if strings.TrimRight(strings.TrimSpace(a), "/") == origin {
			return true
		}
	}
	_, rest, ok := strings.Cut(origin, "://")
	host := strings.ToLower(strings.TrimRight(rest, "/"))
	if !ok || host == "" {
		return false
	}
	return firstHeaderValue(r.Host) == host || firstHeaderValue(r.Header.Get("X-Forwarded-Host")) == host
}

// authMethodKey holds the authMethod of a request that requireAuth let in.
type authMethodKey struct{}

// currentToken is the access token the server accepts now.
func (s *Server) currentToken() string {
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	return s.token
}

// rotateToken makes newToken the access token at once, if the server still
// uses oldToken (a --token server never takes the saved token). Browser
// sessions move to the new token; WebSocket clients that signed in with the
// old token are closed and must sign in again.
func (s *Server) rotateToken(oldToken, newToken string) bool {
	s.tokenMu.Lock()
	if s.token != oldToken {
		s.tokenMu.Unlock()
		return false
	}
	s.token = newToken
	s.tokenMu.Unlock()
	s.sessions.retarget(oldToken, newToken)
	s.hub.closeTokenClients()
	return true
}

func (s *Server) authorize(r *http.Request) (authMethod, *httpError) {
	ip := clientIP(r)
	if token := requestToken(r); token != "" {
		now := time.Now()
		if s.sessions.isRateLimited(ip, now) {
			return 0, &httpError{http.StatusTooManyRequests, "Too many failed attempts"}
		}
		if validateToken(token, s.currentToken()) {
			return authToken, nil
		}
		s.sessions.recordFailure(ip, now)
		return 0, &httpError{http.StatusUnauthorized, "Invalid token"}
	}
	id := cookieValue(r, s.cookieName)
	if id == "" || !s.sessions.validate(id, s.currentToken(), core.NowSecs()) {
		return 0, &httpError{http.StatusUnauthorized, "Invalid token"}
	}
	if !originAllowsCookieAuth(r) {
		return 0, &httpError{http.StatusForbidden, "Origin not allowed"}
	}
	return authCookie, nil
}

func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.TokenRequired {
			method, herr := s.authorize(r)
			if herr != nil {
				writeText(w, herr.status, herr.msg)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), authMethodKey{}, method))
		} else if !originAllowsCookieAuth(r) {
			// Without a token, still refuse cross-site pages (WebSocket hijacking).
			writeText(w, http.StatusForbidden, "Origin not allowed")
			return
		}
		next(w, r)
	})
}

// writeJSON writes v as JSON with no HTML escaping and no trailing newline.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		writeText(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// writeText writes msg as a plain text response.
func writeText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg)
}

func setCookie(w http.ResponseWriter, cookie string) {
	w.Header().Add("Set-Cookie", cookie)
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	build := s.readBuildInfo()
	ok := map[string]any{
		"ok":             true,
		"token_required": s.cfg.TokenRequired,
		"webBuildId":     build.WebBuildID,
		"appVersion":     build.AppVersion,
	}
	if !s.cfg.TokenRequired {
		writeJSON(w, http.StatusOK, ok)
		return
	}
	method, herr := s.authorize(r)
	switch {
	case herr != nil:
		msg := "Invalid token"
		switch herr.status {
		case http.StatusTooManyRequests:
			msg = "Too many failed attempts. Wait a minute and try again."
		case http.StatusForbidden:
			msg = "Origin not allowed"
		}
		writeJSON(w, herr.status, map[string]any{"ok": false, "error": msg})
		return
	case method == authToken && originAllowsCookieAuth(r):
		setCookie(w, sessionCookie(s.cookieName, s.sessions.create(s.currentToken(), core.NowSecs())))
	case method == authCookie:
		setCookie(w, sessionCookie(s.cookieName, cookieValue(r, s.cookieName)))
	}
	writeJSON(w, http.StatusOK, ok)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !originAllowsCookieAuth(r) {
		writeText(w, http.StatusForbidden, "Origin not allowed")
		return
	}
	if id := cookieValue(r, s.cookieName); id != "" {
		s.sessions.revoke(id)
	}
	setCookie(w, expiredCookie(s.cookieName))
	w.WriteHeader(http.StatusNoContent)
}

type buildInfo struct {
	WebBuildID string `json:"webBuildId"`
	AppVersion string `json:"appVersion"`
	GitSHA     string `json:"gitSha,omitempty"`
	BuiltAt    string `json:"builtAt,omitempty"`
}

// readBuildInfo reads jean-build.json, written by the frontend build.
// Without it, both ids default to the app version.
func (s *Server) readBuildInfo() buildInfo {
	b := buildInfo{WebBuildID: s.cfg.AppVersion, AppVersion: s.cfg.AppVersion}
	if data, err := fs.ReadFile(s.cfg.Frontend, "jean-build.json"); err == nil {
		var fromFile buildInfo
		if json.Unmarshal(data, &fromFile) == nil {
			b = fromFile
		}
	}
	return b
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.readBuildInfo())
}

// --- static files ------------------------------------------------------------

// handleStatic serves the frontend files, and the app
// shell for unknown paths (SPA routes).
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	} else if info, err := fs.Stat(s.cfg.Frontend, name); err == nil && info.IsDir() {
		name = path.Join(name, "index.html")
	}
	if s.serveFrontendFile(w, name) || s.serveFrontendFile(w, "index.html") {
		return
	}
	writeText(w, http.StatusNotFound, "Frontend assets not found. Run `bun run build` before building jean-server.")
}

// serveFrontendFile serves the frontend file name. It reports false when
// there is no such file, so the caller can fall back.
func (s *Server) serveFrontendFile(w http.ResponseWriter, name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	data, err := fs.ReadFile(s.cfg.Frontend, name)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", staticMime(name))
	w.Header().Set("Cache-Control", staticCacheControl(name))
	_, _ = w.Write(data)
	return true
}

func staticMime(name string) string {
	switch filepath.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	}
	return "application/octet-stream"
}

// staticCacheControl: only Vite's content-hashed files under assets/ are
// safe to cache forever; unhashed public files keep their URL across releases.
func staticCacheControl(relative string) string {
	switch {
	case relative == "index.html" || relative == "jean-build.json":
		return "no-store"
	case strings.HasPrefix(relative, "assets/"):
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

// nativeClientOrigins are always allowed by CORS: the desktop window, which
// keeps the Tauri origin of Jean 1.0 (internal/desktop/window/origin.go);
// the MyGo origins of earlier Go builds (WebView2 serves them as
// http://mygo.localhost); the Android phone app (its web view serves the
// app at https://mygo.localhost); and the Vite dev server.
var nativeClientOrigins = []string{
	"mygo://localhost",
	"http://mygo.localhost",
	"https://mygo.localhost",
	"tauri://localhost",
	"http://tauri.localhost",
	"https://tauri.localhost",
	"http://localhost:1420",
}

// withCORS allows any method and header, with origins from
// JEAN_ALLOWED_ORIGINS ("*" for all) plus the native client origins.
func withCORS(next http.Handler) http.Handler {
	raw := os.Getenv("JEAN_ALLOWED_ORIGINS")
	anyOrigin := strings.TrimSpace(raw) == "*"
	allowed := map[string]bool{}
	for _, o := range append(strings.Split(raw, ","), nativeClientOrigins...) {
		if o = strings.TrimSpace(o); o != "" {
			allowed[o] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Add("Vary", "origin, access-control-request-method, access-control-request-headers")
		origin := r.Header.Get("Origin")
		if origin != "" && (anyOrigin || allowed[origin]) {
			if anyOrigin {
				h.Set("Access-Control-Allow-Origin", "*")
			} else {
				h.Set("Access-Control-Allow-Origin", origin)
			}
		}
		// tower-http answers every OPTIONS request as a preflight.
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "*")
			h.Set("Access-Control-Allow-Headers", "*")
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- event hub ---------------------------------------------------------------

const clientEventBuffer = 4096

// hub fans events out to every WebSocket client. A client whose buffer is
// full gets a ws:resync event instead of the events it missed.
type hub struct {
	mu      sync.Mutex
	clients map[*wsClient]struct{}
	replay  *replayBuffers
}

func newHub() *hub { return &hub{clients: map[*wsClient]struct{}{}, replay: newReplayBuffers()} }

func (h *hub) add(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *hub) remove(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		c.cancel()
	}
}

// closeTokenClients closes the clients that signed in with the token, not a
// session cookie.
func (h *hub) closeTokenClients() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.byToken {
			c.cancel()
		}
	}
}

type eventEnvelope struct {
	Type    string          `json:"type"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
	Seq     uint64          `json:"seq"`
}

func (h *hub) broadcast(event string, payload json.RawMessage) {
	seq := nextSeq()
	msg, err := json.Marshal(eventEnvelope{Type: "event", Event: event, Payload: payload, Seq: seq})
	if err != nil {
		log.Printf("Failed to serialize WS event '%s': %v", event, err)
		return
	}
	h.replay.record(event, payload, bufferedEvent{seq: seq, json: msg})
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.events <- msg:
		default:
			c.lagged.Store(true)
		}
	}
}
