// Package mcpauth makes the tokens of the Jean MCP socket. Every token comes
// from one random key in Jean's data dir, which no CLI ever receives:
//
//   - The client token is in the CLI configs. It identifies only a client that
//     the user runs outside Jean.
//   - A session token is given only to the processes of that session, and it is
//     the proof that a caller is the session it names.
//
// The key is separate from the web access token: an agent that reads a CLI
// config must not get access to the whole server.
package mcpauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

const (
	// SessionIDEnv names the session on all processes that Jean starts for it.
	SessionIDEnv = "JEAN_SESSION_ID"
	// SessionProofEnv holds the token of that session. The name has no TOKEN
	// or KEY in it, because some CLIs drop such variables from the environment
	// of their MCP servers.
	SessionProofEnv = "JEAN_SESSION_PROOF"

	// OpenCodeServer is the session id of the OpenCode server that Jean starts:
	// it runs many sessions, so each MCP call names its own.
	OpenCodeServer = "opencode-server"

	keyFile = "jean-mcp.key"
	keySize = 32
)

var key atomic.Pointer[[]byte]

// LoadKey reads the key in dataDir, or creates it on the first start.
func LoadKey(dataDir string) error {
	path := filepath.Join(dataDir, keyFile)
	k, err := os.ReadFile(path)
	if err == nil && len(k) == keySize {
		key.Store(&k)
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("Failed to read the Jean MCP key: %w", err)
	}
	k = make([]byte, keySize)
	if _, err := rand.Read(k); err != nil {
		return err
	}
	// Remove a damaged file first, so that the new one gets the right mode.
	_ = os.Remove(path)
	if err := os.WriteFile(path, k, 0o600); err != nil {
		return fmt.Errorf("Failed to write the Jean MCP key: %w", err)
	}
	key.Store(&k)
	return nil
}

// ClientToken is the token for CLI configs; "" before LoadKey.
func ClientToken() string { return derive("client") }

// SessionToken proves that a caller is sessionID; "" before LoadKey.
func SessionToken(sessionID string) string { return derive("session:" + sessionID) }

func derive(label string) string {
	k := key.Load()
	if k == nil {
		return ""
	}
	mac := hmac.New(sha256.New, *k)
	mac.Write([]byte(label))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Valid compares in constant time. An empty expected token never matches.
func Valid(provided, expected string) bool {
	return expected != "" && hmac.Equal([]byte(provided), []byte(expected))
}

// SessionEnv is the environment that identifies sessionID to Jean MCP. Always
// set both variables: Jean itself can run in a session of another Jean and
// inherit that session's pair.
func SessionEnv(sessionID string) []string {
	return []string{SessionIDEnv + "=" + sessionID, SessionProofEnv + "=" + SessionToken(sessionID)}
}
