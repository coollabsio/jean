// Shared by the local installers (install-local-macos.mjs,
// install-local-server.mjs). Each installer turns its options into a list of
// steps; runSteps runs them, or prints them with --dry-run.

import { spawn, spawnSync } from 'node:child_process'
import {
  chmodSync,
  copyFileSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  rmSync,
} from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

export const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')

const GO_MODULE = 'github.com/coollabsio/jean'
const CHILD_FLAG = '--install-child'

// installLdflags sets the version. A release install also gets the prod
// BuildMode: the MCP server name "jean", as release builds. A dev install
// keeps "jean-dev" and never updates itself.
export function installLdflags(version, { dev = false } = {}) {
  const flags = [`-X ${GO_MODULE}/internal/app.Version=${version}`]
  if (!dev) flags.push(`-X ${GO_MODULE}/internal/jeanmcp.BuildMode=prod`)
  return flags.join(' ')
}

export function packageVersion() {
  return JSON.parse(readFileSync(resolve(root, 'package.json'), 'utf8')).version
}

export function parseArgs(args) {
  return {
    help: args.includes('--help') || args.includes('-h'),
    dryRun: args.includes('--dry-run'),
    background:
      !args.includes('--foreground') &&
      !args.includes('--dry-run') &&
      !args.includes(CHILD_FLAG),
  }
}

// Step kinds:
//   { kind: 'run', command, args, env? }
//   { kind: 'install-file', from, to }  atomic rename over `to`, mode 755
//   { kind: 'quit-app', appPath }       macOS: quit the app if it runs
export function describeStep(step) {
  switch (step.kind) {
    case 'run': {
      const env = Object.entries(step.env ?? {}).map(
        ([key, value]) => `${key}=${shellQuote(value)}`
      )
      return `$ ${[...env, step.command, ...step.args.map(shellQuote)].join(' ')}`
    }
    case 'install-file':
      return `install ${step.from} -> ${step.to} (atomic, 0755)`
    case 'quit-app':
      return `quit ${step.appPath} if running`
  }
  throw new Error(`Unknown install step: ${step.kind}`)
}

function shellQuote(value) {
  return /^[\w@%+=:,./-]+$/.test(value)
    ? value
    : `'${value.replace(/'/g, `'\\''`)}'`
}

export function run(command, args, { env, capture } = {}) {
  const result = spawnSync(command, args, {
    cwd: root,
    encoding: 'utf8',
    env: { ...process.env, ...env },
    stdio: capture ? 'pipe' : 'inherit',
  })
  if (result.status !== 0) {
    const details = result.stderr || result.stdout || result.error || ''
    throw new Error(`Command failed: ${command} ${args.join(' ')}\n${details}`)
  }
  return result.stdout ?? ''
}

function runStep(step) {
  console.log(describeStep(step))
  switch (step.kind) {
    case 'run':
      run(step.command, step.args, { env: step.env })
      return
    case 'install-file': {
      const temporary = `${step.to}.new-${process.pid}`
      mkdirSync(dirname(step.to), { recursive: true })
      try {
        copyFileSync(step.from, temporary)
        chmodSync(temporary, 0o755)
        renameSync(temporary, step.to)
      } finally {
        rmSync(temporary, { force: true })
      }
      return
    }
    case 'quit-app':
      quitApp(step.appPath)
      return
  }
}

// appProcessPattern matches, for pgrep -f, the main process of the app
// bundle at appPath: its executable without arguments. Detached chat hosts
// and the MCP stdio server run the same executable with arguments, and must
// survive the install. By path, not by name: other Jean builds also run an
// executable named "Jean". pgrep needs no Automation permission, which
// System Events needs.
export function appProcessPattern(appPath) {
  return `^${appPath.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}/Contents/MacOS/[^/ ]+$`
}

function appPids(appPath) {
  const result = spawnSync('pgrep', ['-f', appProcessPattern(appPath)], {
    encoding: 'utf8',
  })
  if (result.status === 1) return [] // no process matched
  if (result.status !== 0) {
    throw new Error(`pgrep failed: ${result.stderr || result.error || ''}`)
  }
  return result.stdout.split('\n').filter(Boolean).map(Number)
}

// quitApp sends SIGTERM, which MyGo apps handle like Quit, and waits.
function quitApp(appPath) {
  const pids = appPids(appPath)
  if (pids.length === 0) return
  for (const pid of pids) {
    try {
      process.kill(pid, 'SIGTERM')
    } catch {
      // already exited
    }
  }
  for (let attempt = 0; attempt < 20; attempt += 1) {
    if (appPids(appPath).length === 0) return
    Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1000)
  }
  throw new Error(
    `${appPath} did not quit within 20 seconds. Jean does not quit while a session runs that would stop with it (for example an OpenCode 1.x turn). Let the session finish or cancel it, then run the install again.`
  )
}

export function runSteps(steps, { dryRun }) {
  if (dryRun) {
    console.log('Dry run: nothing is built or installed.\n')
    for (const step of steps) console.log(describeStep(step))
    return
  }
  for (const step of steps) runStep(step)
}

// Re-runs the installer detached, writing to logPath, so a terminal or
// session that the install restarts does not kill it.
export function startBackground(script, args, logPath, label) {
  mkdirSync(dirname(logPath), { recursive: true })
  const logFd = openSync(logPath, 'a')
  const child = spawn(process.execPath, [script, CHILD_FLAG, ...args], {
    cwd: root,
    detached: true,
    stdio: ['ignore', logFd, logFd],
    env: process.env,
  })
  child.unref()
  console.log(`Installing ${label} in the background. Log: ${logPath}`)
}

export function runMain(main) {
  main(process.argv.slice(2)).catch(error => {
    console.error(error.message)
    process.exit(1)
  })
}
