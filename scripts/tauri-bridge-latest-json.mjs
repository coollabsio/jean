#!/usr/bin/env node
// Writes the latest.json that Jean 1.0 (Tauri) apps read, so they update
// to the Go app. The release workflow (tauri-bridge job) chooses which file
// each Tauri platform key gets. See docs/developer/auto-updates.md
// ("Jean 1.0 (Tauri) bridge").
//
// Usage:
//   node scripts/tauri-bridge-latest-json.mjs <version> <notes-file> \
//     <keys> <url> <signature-file> [<keys> <url> <signature-file> ...]
//
// <keys> is a comma-separated list of Tauri platform keys, such as
// darwin-aarch64,darwin-x86_64.

import { readFileSync } from 'node:fs'

const [version, notesFile, ...rest] = process.argv.slice(2)
if (!version || !notesFile || rest.length === 0 || rest.length % 3 !== 0) {
  console.error(
    'Usage: tauri-bridge-latest-json.mjs <version> <notes-file> <keys> <url> <signature-file> [...]'
  )
  process.exit(1)
}

const platforms = {}
for (let i = 0; i < rest.length; i += 3) {
  const [keys, url, sigFile] = rest.slice(i, i + 3)
  const entry = { signature: readFileSync(sigFile, 'utf8').trim(), url }
  for (const key of keys.split(',')) platforms[key] = entry
}

const manifest = {
  version,
  notes: readFileSync(notesFile, 'utf8'),
  pub_date: new Date().toISOString(),
  platforms,
}
process.stdout.write(JSON.stringify(manifest, null, 2) + '\n')
