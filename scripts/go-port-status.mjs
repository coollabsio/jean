#!/usr/bin/env node
// Go rewrite tracker: compares the commands the Rust core dispatches with the
// commands the Go registry has. Rust stays the reference until parity.
//
//   node scripts/go-port-status.mjs            summary per group + totals
//   node scripts/go-port-status.mjs --missing  list every missing command
//   node scripts/go-port-status.mjs --check    exit 1 when Go has a command Rust lacks
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'

const dispatch = readFileSync('jean-core/src/http_server/dispatch.rs', 'utf8')
const tauri = readFileSync('src-tauri/src/lib.rs', 'utf8')

// Group commands by the "// === Title ===" banner they sit under.
const rust = new Map() // name -> group
let group = 'Other'
const lines = dispatch.split('\n')
for (let i = 0; i < lines.length; i++) {
  const banner = lines[i].match(/^\s*\/\/ ={5,}/) && lines[i + 1]?.match(/^\s*\/\/ ([A-Z][^=]+?)\s*$/)
  if (banner) group = banner[1].trim()
  const arm = lines[i].match(/^\s+("[a-z0-9_]+"(?:\s*\|\s*"[a-z0-9_]+")*)\s*=>/)
  if (arm) for (const m of arm[1].matchAll(/"([a-z0-9_]+)"/g)) if (!rust.has(m[1])) rust.set(m[1], group)
}
const muse = dispatch.match(/const MUSE_CLI_COMMANDS: &\[&str\] = &\[([\s\S]*?)\];/)
for (const m of muse?.[1].matchAll(/"([a-z0-9_]+)"/g) ?? []) rust.set(m[1], 'Muse CLI')
// Desktop-shell commands registered directly with Tauri (not via dispatch).
const handler = tauri.match(/generate_handler!\[([\s\S]*?)\]/)
for (const m of handler?.[1].matchAll(/(?:\w+::)*(\w+)\s*,?/g) ?? []) {
  if (m[1] !== 'dispatch_core_command' && !rust.has(m[1])) rust.set(m[1], 'Desktop shell')
}

// cmd/jean links everything jean-server does plus the desktop-only commands.
const go = new Set(
  execFileSync('go', ['run', './cmd/jean', '--list-commands'], {
    encoding: 'utf8',
    env: { ...process.env, CGO_ENABLED: '0' },
  })
    .split('\n')
    .filter(Boolean)
)

const groups = new Map()
for (const [name, g] of rust) {
  const entry = groups.get(g) ?? { done: 0, missing: [] }
  if (go.has(name)) entry.done++
  else entry.missing.push(name)
  groups.set(g, entry)
}
const extra = [...go].filter(n => !rust.has(n))

const args = process.argv.slice(2)
const total = rust.size
const done = total - [...groups.values()].reduce((n, g) => n + g.missing.length, 0)
for (const [g, e] of [...groups].sort()) {
  const all = e.done + e.missing.length
  console.log(`${String(e.done).padStart(4)}/${String(all).padEnd(4)} ${g}`)
  if (args.includes('--missing')) for (const n of e.missing) console.log(`            - ${n}`)
}
console.log(`\nPorted ${done}/${total} commands (${((100 * done) / total).toFixed(1)}%)`)
if (extra.length) console.log(`Go-only commands (not in Rust): ${extra.join(', ')}`)
if (args.includes('--check') && extra.length) process.exit(1)
