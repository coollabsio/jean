package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/platform"
)

// web-sessions.json keeps the format earlier Jean versions wrote, so existing
// web sessions stay valid.
const (
	sessionTTLSecs   = 30 * 24 * 60 * 60
	touchPersistSecs = 60 * 60
	maxSessions      = 100
	maxFailures      = 10
	failureWindow    = time.Minute
)

type sessionRecord struct {
	TokenFingerprint string `json:"token_fingerprint"`
	CreatedAt        uint64 `json:"created_at"`
	LastUsedAt       uint64 `json:"last_used_at"`
}

type sessionFile struct {
	Sessions map[string]sessionRecord `json:"sessions"`
}

// webSessions stores browser sign-ins. Only SHA-256 hashes of session ids
// and of the access token are kept, in memory and on disk.
type webSessions struct {
	path string // "" keeps sessions in memory only

	mu       sync.Mutex
	sessions map[string]sessionRecord

	failMu   sync.Mutex
	failures map[string][]time.Time
}

func loadWebSessions(path string) *webSessions {
	s := &webSessions{path: path, sessions: map[string]sessionRecord{}, failures: map[string][]time.Time{}}
	if data, err := os.ReadFile(path); err == nil {
		var f sessionFile
		if json.Unmarshal(data, &f) == nil && f.Sessions != nil {
			s.sessions = f.Sessions
		}
	}
	return s
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func isLive(r sessionRecord, fingerprint string, now uint64) bool {
	return r.TokenFingerprint == fingerprint && now-min(now, r.LastUsedAt) < sessionTTLSecs
}

// persist runs with s.mu held.
func (s *webSessions) persist() {
	if s.path == "" {
		return
	}
	data, err := json.Marshal(sessionFile{Sessions: s.sessions})
	if err == nil {
		err = platform.WriteFileAtomically(s.path, data)
	}
	if err != nil {
		log.Printf("Failed to save web sessions: %v", err)
	}
}

func (s *webSessions) create(token string, now uint64) string {
	id := generateToken()
	fp := sha256Hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.sessions {
		if !isLive(r, fp, now) {
			delete(s.sessions, k)
		}
	}
	if len(s.sessions) >= maxSessions {
		oldest, oldestAt := "", uint64(0)
		for k, r := range s.sessions {
			if oldest == "" || r.LastUsedAt < oldestAt {
				oldest, oldestAt = k, r.LastUsedAt
			}
		}
		delete(s.sessions, oldest)
	}
	s.sessions[sha256Hex(id)] = sessionRecord{TokenFingerprint: fp, CreatedAt: now, LastUsedAt: now}
	s.persist()
	return id
}

func (s *webSessions) validate(id, token string, now uint64) bool {
	fp := sha256Hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sha256Hex(id)
	r, ok := s.sessions[key]
	if !ok || !isLive(r, fp, now) {
		return false
	}
	if now-min(now, r.LastUsedAt) >= touchPersistSecs {
		r.LastUsedAt = now
		s.sessions[key] = r
		s.persist()
	}
	return true
}

func (s *webSessions) revoke(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[sha256Hex(id)]; ok {
		delete(s.sessions, sha256Hex(id))
		s.persist()
	}
}

func (s *webSessions) isRateLimited(ip string, now time.Time) bool {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	recent := pruneAttempts(s.failures[ip], now)
	if len(recent) == 0 {
		delete(s.failures, ip)
		return false
	}
	s.failures[ip] = recent
	return len(recent) >= maxFailures
}

func (s *webSessions) recordFailure(ip string, now time.Time) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	for k, v := range s.failures {
		if p := pruneAttempts(v, now); len(p) == 0 {
			delete(s.failures, k)
		} else {
			s.failures[k] = p
		}
	}
	s.failures[ip] = append(s.failures[ip], now)
}

func pruneAttempts(attempts []time.Time, now time.Time) []time.Time {
	out := attempts[:0]
	for _, at := range attempts {
		if now.Sub(at) < failureWindow {
			out = append(out, at)
		}
	}
	return out
}

func cookieName(port int) string { return fmt.Sprintf("jean_session_%d", port) }

func sessionCookie(name, id string) string {
	return fmt.Sprintf("%s=%s; Path=/; Max-Age=%d; HttpOnly; SameSite=Lax", name, id, sessionTTLSecs)
}

func expiredCookie(name string) string {
	return name + "=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax"
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// generateToken returns 32 random bytes, base64url without padding.
func generateToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func validateToken(provided, expected string) bool {
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

// GenerateToken returns a new random access token.
func GenerateToken() string { return generateToken() }

// hasLive reports whether a session of token is still live.
func (s *webSessions) hasLive(token string, now uint64) bool {
	fp := sha256Hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.sessions {
		if isLive(r, fp, now) {
			return true
		}
	}
	return false
}

// retarget moves the sessions of oldToken to newToken: a token rotation
// keeps signed-in browsers signed in.
func (s *webSessions) retarget(oldToken, newToken string) {
	oldFP, newFP := sha256Hex(oldToken), sha256Hex(newToken)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k, r := range s.sessions {
		if r.TokenFingerprint == oldFP {
			r.TokenFingerprint = newFP
			s.sessions[k] = r
			changed = true
		}
	}
	if changed {
		s.persist()
	}
}
