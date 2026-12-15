package pushrelay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxRequestBytes = 8 << 10
	maxTitleRunes   = 200
	maxBodyRunes    = 1000
	maxIDBytes      = 128
)

// Sender sends one notification to one device. *APNsClient implements it.
type Sender interface {
	Send(ctx context.Context, d Device, n Notification) error
}

// Server is the relay HTTP API.
type Server struct {
	sealer        *Sealer
	sender        Sender
	trustProxy    bool
	ipHeader      string       // header with the client IP, or ""
	pushLimit     *rateLimiter // per device
	registerLimit *rateLimiter // per client IP
}

// NewServer returns the relay API for sealer and sender. The client IP for registration
// limits is the IP in ipHeader when it holds one (CF-Connecting-IP behind Cloudflare), else
// the last X-Forwarded-For entry when trustProxy is set (the one the proxy added), else
// RemoteAddr.
func NewServer(sealer *Sealer, sender Sender, trustProxy bool, ipHeader string) *Server {
	return &Server{
		sealer:        sealer,
		sender:        sender,
		trustProxy:    trustProxy,
		ipHeader:      ipHeader,
		pushLimit:     newRateLimiter(120, time.Hour),
		registerLimit: newRateLimiter(30, time.Minute),
	}
}

// Handler returns the routes of the relay HTTP API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	// The relay shares api.jean.build with other services, so its routes are under /push.
	mux.HandleFunc("POST /push/v1/devices", s.registerDevice)
	mux.HandleFunc("POST /push/v1/push", s.push)
	return mux
}

func (s *Server) registerDevice(w http.ResponseWriter, r *http.Request) {
	if !s.registerLimit.allow(s.clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var req struct {
		Token       string      `json:"token"`
		Environment Environment `json:"environment"`
	}
	if !decode(w, r, &req) {
		return
	}
	token := strings.ToLower(strings.TrimSpace(req.Token))
	if !validToken(token) || !req.Environment.valid() {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	blob, err := s.sealer.Seal(Device{Token: token, Environment: req.Environment})
	if err != nil {
		log.Printf("pushrelay: seal device: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"device": blob})
}

func (s *Server) push(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device     string `json:"device"`
		Title      string `json:"title"`
		Body       string `json:"body"`
		SessionID  string `json:"session_id"`
		WorktreeID string `json:"worktree_id"`
		ServerRef  string `json:"server_ref"`
	}
	if !decode(w, r, &req) {
		return
	}
	device, err := s.sealer.Open(req.Device)
	if err != nil || strings.TrimSpace(req.Title) == "" || len(req.SessionID) > maxIDBytes || len(req.WorktreeID) > maxIDBytes || len(req.ServerRef) > maxIDBytes {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	key := sha256.Sum256([]byte(device.Token))
	if !s.pushLimit.allow(string(key[:])) {
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	err = s.sender.Send(r.Context(), device, Notification{
		Title:      truncateRunes(req.Title, maxTitleRunes),
		Body:       truncateRunes(req.Body, maxBodyRunes),
		SessionID:  req.SessionID,
		WorktreeID: req.WorktreeID,
		ServerRef:  req.ServerRef,
		// One notification per session: a newer push replaces the older one.
		CollapseID: req.SessionID,
	})
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var apnsErr *APNsError
	if errors.As(err, &apnsErr) && apnsErr.Gone() {
		writeError(w, http.StatusGone, "device_gone")
		return
	}
	// Status and reason only: never the token, title or body.
	if apnsErr != nil {
		log.Printf("pushrelay: apns status=%d reason=%q", apnsErr.Status, apnsErr.Reason)
	} else {
		log.Printf("pushrelay: send failed")
	}
	writeError(w, http.StatusBadGateway, "apns_error")
}

func (s *Server) clientIP(r *http.Request) string {
	if s.ipHeader != "" {
		// A client that bypasses the proxy can set this header. It then only
		// picks its own limit key, as a new source IP would.
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(s.ipHeader))); ip != nil {
			return ip.String()
		}
	}
	if s.trustProxy {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// decode reads a JSON body of at most maxRequestBytes into v, answering 400 on failure.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// truncateBytes returns the longest prefix of s of at most n bytes that ends on a rune boundary.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
