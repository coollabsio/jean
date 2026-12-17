package jeanmcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// A run token lets the Jean MCP helper of one chat run call Jean as that
// run's session. Jean puts it in the run's own MCP entry (env
// JEAN_MCP_RUN_TOKEN), never in a CLI config file, and the run record keeps
// only the hash of its secret. The socket accepts it only while the run is
// running, so the token stops working when the run ends, also after a Jean
// restart (issue #1028).
//
// Format: jr1.<session id>.<run id>.<secret>.

// JEAN_MCP_RUN_TOKEN_ENV carries a run token to the stdio helper.
const JEAN_MCP_RUN_TOKEN_ENV = "JEAN_MCP_RUN_TOKEN"

const runTokenPrefix = "jr1."

// NewRunSecret returns a random secret for a run token and the hash to keep
// on the run record.
func NewRunSecret() (secret, hash string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	secret = base64.RawURLEncoding.EncodeToString(b)
	return secret, RunSecretHash(secret)
}

// RunSecretHash is the hex SHA-256 of secret.
func RunSecretHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// RunToken is the token of run runID of session sessionID.
func RunToken(sessionID, runID, secret string) string {
	return runTokenPrefix + sessionID + "." + runID + "." + secret
}

// ParseRunToken splits a run token. ok is false for any other string,
// including the socket's own token.
func ParseRunToken(token string) (sessionID, runID, secret string, ok bool) {
	rest, found := strings.CutPrefix(token, runTokenPrefix)
	if !found {
		return "", "", "", false
	}
	// The secret and the run id hold no dot; the session id is the rest.
	i := strings.LastIndexByte(rest, '.')
	if i < 0 {
		return "", "", "", false
	}
	rest, secret = rest[:i], rest[i+1:]
	i = strings.LastIndexByte(rest, '.')
	if i < 0 {
		return "", "", "", false
	}
	sessionID, runID = rest[:i], rest[i+1:]
	if sessionID == "" || runID == "" || secret == "" {
		return "", "", "", false
	}
	return sessionID, runID, secret, true
}
