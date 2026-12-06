// Shared by the local Go installers (install-local-go-server.mjs,
// install-local-go-macos.mjs). Each installer turns its options into a list
// of steps; runSteps runs them, or prints them with --dry-run.
//
// Go installs run next to the Rust installs on the same machine: they keep
// the dev BuildMode (MCP server name "jean-dev", never the Rust "jean") and
// their own data dir.

import { spawn, spawnSync } from 'node:child_process'
import {
  chmodSync,
  copyFileSync,
  cpSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

export const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')

const GO_MODULE = 'github.com/coollabsio/jean'
export const GO_INSTALL_DATA_DIR_NAME = 'com.jean.desktop.go'
const CHILD_FLAG = '--install-child'

export function goInstallLdflags(version) {
  return [
    `-X ${GO_MODULE}/internal/app.Version=${version}`,
    `-X ${GO_MODULE}/internal/core.DataDirName=${GO_INSTALL_DATA_DIR_NAME}`,
  ].join(' ')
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
//   { kind: 'install-dir', from, to }   copy beside `to`, then swap it in
//   { kind: 'write-file', path, content }
//   { kind: 'quit-app', bundleId }      macOS: quit the app if it runs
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
    case 'install-dir':
      return `install dir ${step.from} -> ${step.to} (swap)`
    case 'write-file':
      return `write ${step.path}:\n${step.content.replace(/^/gm, '    ')}`
    case 'quit-app':
      return `quit app id ${step.bundleId} if running`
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
    case 'install-dir': {
      const temporary = `${step.to}.new-${process.pid}`
      const previous = `${step.to}.old-${process.pid}`
      mkdirSync(dirname(step.to), { recursive: true })
      rmSync(temporary, { recursive: true, force: true })
      cpSync(step.from, temporary, { recursive: true })
      if (existsSync(step.to)) renameSync(step.to, previous)
      renameSync(temporary, step.to)
      rmSync(previous, { recursive: true, force: true })
      return
    }
    case 'write-file':
      mkdirSync(dirname(step.path), { recursive: true })
      writeFileSync(step.path, step.content)
      return
    case 'quit-app':
      quitApp(step.bundleId)
      return
  }
}

export function isAppRunningOutput(output) {
  return output.trim() === 'true'
}

// By bundle identifier, not by name: "Jean Go" runs the executable "Jean",
// and AppleScript compares process names without case, so a name would
// also match the Rust Jean.
function appIsRunning(bundleId) {
  return isAppRunningOutput(
    run(
      'osascript',
      [
        '-e',
        `tell application "System Events" to (count of (processes whose bundle identifier is "${bundleId}")) > 0`,
      ],
      { capture: true }
    )
  )
}

function quitApp(bundleId) {
  if (!appIsRunning(bundleId)) return
  run('osascript', ['-e', `quit app id "${bundleId}"`], { capture: true })
  for (let attempt = 0; attempt < 20; attempt += 1) {
    if (!appIsRunning(bundleId)) return
    Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1000)
  }
  throw new Error(`${bundleId} did not quit within 20 seconds.`)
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
