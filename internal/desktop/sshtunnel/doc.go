// Package sshtunnel runs Jean-managed SSH local forwards to a loopback-only
// remote jean-server (Rust: src-tauri/src/ssh_tunnel/).
//
// Desktop profiles choose a direct Web Access URL or this tunnel. The tunnel
// is `ssh -N -L 127.0.0.1:<local>:127.0.0.1:<jean-port>`. Password auth is out
// of scope. Host keys are pinned in a Jean-owned known_hosts file after the
// user confirms the fingerprint. Tokens stay in the OS credential store, with
// a user-only app-data file as the fallback.
//
// The embedded browser runs on the desktop. While a profile tunnel is ready,
// preview forwards open additional `ssh -N -L` sessions to the remote host's
// loopback so `localhost` ports from jean.json reach that host.
//
// All commands are desktop-only (core.CommandLocal).
package sshtunnel
