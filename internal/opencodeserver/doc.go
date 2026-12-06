// Package opencodeserver ports jean-core/src/opencode_server/: the shared
// `opencode serve` process that every OpenCode chat, naming and one-shot call
// talks to.
//
// Callers take a reference with Acquire and give it back with Release. The
// server stops after an idle grace period once nothing holds it (at once when
// keep_ai_servers_warm is off). Server.API tells a 1.x server from a 2.x one;
// the 2.x API needs HTTP Basic auth (Server.Authorize).
//
// A 2.x server with unfinished turns survives Jean's exit on Unix. The next
// Jean adopts it from opencode-server.pid in the app data directory.
package opencodeserver
