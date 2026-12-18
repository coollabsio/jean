package jeanmcp

import (
	"log"
	"os"
	"path/filepath"
	"regexp"

	"github.com/coollabsio/jean/internal/platform"
)

// Jean before issue #1028 wrote the Jean MCP token (then the HTTP server
// token) as JEAN_MCP_TOKEN into CLI configs, and every rewrite copied it
// into a backup. The proxy no longer reads it, so installs blank it in the
// backups. The live config is not changed: the entry Jean writes holds no
// token, and another entry (the other mode, or an older Jean) may still
// need its own.

// legacyTokenPattern matches a JEAN_MCP_TOKEN string value in JSON
// ("JEAN_MCP_TOKEN": "...") and TOML (JEAN_MCP_TOKEN = "...").
var legacyTokenPattern = regexp.MustCompile(`("?JEAN_MCP_TOKEN"?\s*[:=]\s*)"(?:[^"\\\r\n]|\\.)*"`)

// redactLegacyTokens blanks every JEAN_MCP_TOKEN value in content.
func redactLegacyTokens(content string) string {
	return legacyTokenPattern.ReplaceAllString(content, `$1""`)
}

// redactLegacyTokenBackups blanks JEAN_MCP_TOKEN values in the backups of
// the config at path. Failures are logged: the install itself succeeded.
func redactLegacyTokenBackups(path string) {
	backups, err := filepath.Glob(platform.BackupGlob(path))
	if err != nil {
		return
	}
	for _, backup := range backups {
		data, err := os.ReadFile(backup)
		if err != nil {
			continue
		}
		redacted := redactLegacyTokens(string(data))
		if redacted == string(data) {
			continue
		}
		if err := platform.WriteFileAtomically(backup, []byte(redacted)); err != nil {
			log.Printf("Jean MCP: failed to redact the old token in %s: %v", backup, err)
		}
	}
}
