#!/usr/bin/env node
// Go rewrite parity harness: runs the same read-only commands against the Rust
// server (reference) and the Go server, each on its own copy of a Jean data
// directory, and diffs the JSON results.
//
//   node scripts/go-parity.mjs [--data DIR] [--dirs sessions,diff-viewed] [--only cmd,cmd] [--keep]
//
// Cases live in scripts/go-parity-cases.json: [{ "command", "args"?, "note"? }].
// Args may use $projectId, $worktreeId, $worktreePath, $clientId: the harness
// fills them from the Rust server's list_projects / list_worktrees results.
// Exit code 1 when any case differs.
import { spawn, execFileSync } from 'node:child_process'
import { cpSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join } from 'node:path'

const argv = process.argv.slice(2)
const opt = (name, fallback) => {
  const i = argv.indexOf(`--${name}`)
  return i >= 0 ? argv[i + 1] : fallback
}
const dataDir = opt('data', join(homedir(), '.local/share/com.jean.desktop'))
const extraDirs = (opt('dirs', '') || '').split(',').filter(Boolean)
const only = new Set((opt('only', '') || '').split(',').filter(Boolean))
const keep = argv.includes('--keep')
const rustBin = opt('rust', 'src-server/target/release/jean-server')
const TOKEN = 'parity-token'

function copyData(label) {
  const dir = mkdtempSync(join(tmpdir(), `jean-parity-${label}-`))
  for (const name of readdirSync(dataDir)) {
    const src = join(dataDir, name)
    const st = statSync(src, { throwIfNoEntry: false })
    if (!st) continue
    if (st.isFile() || (st.isDirectory() && extraDirs.includes(name))) {
      cpSync(src, join(dir, name), { recursive: true })
    }
  }
  return dir
}

async function waitHealthy(port, proc, name) {
  for (let i = 0; i < 300; i++) {
    if (proc.exitCode !== null) throw new Error(`${name} exited with ${proc.exitCode}`)
    try {
      if ((await fetch(`http://127.0.0.1:${port}/healthz`)).ok) return
    } catch {}
    await new Promise(r => setTimeout(r, 100))
  }
  throw new Error(`${name} did not become healthy on port ${port}`)
}

// Each server gets its own empty home. Both servers install Jean MCP entries
// and agent-browser into the CLI configs under $HOME at startup; with the real
// home they would rewrite the user's ~/.claude.json, ~/.codex/config.toml, ...
const homes = []
function startServer(name, bin, args, data, port) {
  const home = mkdtempSync(join(tmpdir(), `jean-parity-home-${name}-`))
  homes.push(home)
  const env = { ...process.env, JEAN_DATA_DIR: data, JEAN_HEADLESS: '1', HOME: home, USERPROFILE: home }
  for (const k of ['XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_CACHE_HOME', 'CODEX_HOME', 'CLAUDE_CONFIG_DIR']) delete env[k]
  const proc = spawn(bin, [...args, '--port', String(port), '--token', TOKEN], {
    env,
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  let stderr = ''
  proc.stderr.on('data', d => (stderr += d))
  proc.on('exit', code => code && !proc.killed && console.error(`${name} stderr:\n${stderr.slice(-2000)}`))
  return proc
}

function client(port) {
  const ws = new WebSocket(`ws://127.0.0.1:${port}/ws?token=${TOKEN}`)
  const pending = new Map()
  let seq = 0
  ws.onmessage = e => {
    const m = JSON.parse(e.data)
    const p = pending.get(m.id)
    if (!p || (m.type !== 'response' && m.type !== 'error')) return
    pending.delete(m.id)
    p(m.type === 'error' ? { error: m.error } : { data: m.data ?? null })
  }
  const opened = new Promise((res, rej) => {
    ws.onopen = res
    ws.onerror = rej
  })
  return {
    opened,
    invoke: (command, args) =>
      new Promise(resolve => {
        const id = `p${++seq}`
        pending.set(id, resolve)
        ws.send(JSON.stringify({ type: 'invoke', id, command, args: args ?? {} }))
        setTimeout(() => pending.delete(id) && resolve({ error: 'TIMEOUT (30s)' }), 30000)
      }),
    close: () => ws.close(),
  }
}

// Sort object keys and replace each side's temp data dir with <DATA>.
function normalize(value, data) {
  if (Array.isArray(value)) return value.map(v => normalize(v, data))
  if (value && typeof value === 'object') {
    return Object.fromEntries(
      Object.keys(value)
        .sort()
        .map(k => [k, normalize(value[k], data)])
    )
  }
  return typeof value === 'string' ? value.split(data).join('<DATA>') : value
}

function firstDiff(a, b, path = '$') {
  if (JSON.stringify(a) === JSON.stringify(b)) return null
  if (a && b && typeof a === 'object' && typeof b === 'object' && Array.isArray(a) === Array.isArray(b)) {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)])
    for (const k of keys) {
      const d = firstDiff(a[k], b[k], `${path}.${k}`)
      if (d) return d
    }
  }
  const show = v => (v === undefined ? '<missing>' : JSON.stringify(v)?.slice(0, 200))
  return `${path}: rust=${show(a)} go=${show(b)}`
}

function fill(args, vars) {
  return JSON.parse(
    JSON.stringify(args ?? {}).replace(/"\$(\w+)"/g, (_, k) => JSON.stringify(vars[k] ?? null))
  )
}

const goBin = join(mkdtempSync(join(tmpdir(), 'jean-parity-bin-')), 'jean-server')
// Release mode, to compare with the Rust release binary (see jeanmcp.BuildMode).
const PROD = '-X github.com/coollabsio/jean/internal/jeanmcp.BuildMode=prod'
execFileSync('go', ['build', '-ldflags', PROD, '-o', goBin, './cmd/jean-server'], { stdio: 'inherit' })

const rustData = copyData('rust')
const goData = copyData('go')
const rust = startServer('rust', rustBin, ['--headless', '--host', '127.0.0.1'], rustData, 38711)
const go = startServer('go', goBin, ['--host', '127.0.0.1'], goData, 38712)
let failed = 0
try {
  await Promise.all([waitHealthy(38711, rust, 'rust'), waitHealthy(38712, go, 'go')])
  const r = client(38711)
  const g = client(38712)
  await Promise.all([r.opened, g.opened])

  const projects = (await r.invoke('list_projects')).data ?? []
  const project = projects.find(p => !p.is_folder) ?? {}
  const worktrees = project.id ? ((await r.invoke('list_worktrees', { projectId: project.id })).data ?? []) : []
  const worktree = worktrees.find(w => w.session_type !== 'base') ?? worktrees[0] ?? {}
  const vars = {
    projectId: project.id,
    projectPath: project.path,
    worktreeId: worktree.id,
    worktreePath: worktree.path,
    clientId: readFileSync(join(dataDir, 'native-client-id'), 'utf8').trim(),
  }

  const cases = JSON.parse(readFileSync('scripts/go-parity-cases.json', 'utf8')).filter(
    c => !only.size || only.has(c.command)
  )
  for (const c of cases) {
    const args = fill(c.args, vars)
    const [ra, ga] = await Promise.all([r.invoke(c.command, args), g.invoke(c.command, args)])
    const diff = firstDiff(normalize(ra, rustData), normalize(ga, goData))
    const label = `${c.command} ${JSON.stringify(args)}`.slice(0, 110)
    if (diff) {
      failed++
      console.log(`DIFF  ${label}\n      ${diff}`)
    } else {
      // ERR marks a match where both sides failed: still parity, but not coverage.
      const kind = 'error' in ra ? `ERR   ${String(ra.error).slice(0, 60)}` : 'DATA'
      console.log(`PASS  ${kind.padEnd(5)} ${label}`)
    }
  }
  r.close()
  g.close()
  console.log(`\n${cases.length - failed}/${cases.length} cases match (vars: project ${vars.projectId}, worktree ${vars.worktreeId})`)
} finally {
  rust.kill()
  go.kill()
  if (!keep) {
    // Servers may still be writing for a moment after kill: retry the removal.
    for (const dir of [rustData, goData, ...homes]) {
      rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 })
    }
  } else console.log(`kept data: ${rustData} ${goData}`)
}
process.exit(failed ? 1 : 0)
