#!/usr/bin/env node

// Builds the Go desktop app with MyGo and installs it as "Jean Go.app" next
// to the Rust /Applications/Jean.app. The bundle gets its own identifier and
// name, read at run time from Info.plist (NSBundle), so the two apps keep
// apart their single-instance lock, WebKit storage and data dir.

import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  goInstallLdflags,
  GO_INSTALL_DATA_DIR_NAME,
  packageVersion,
  parseArgs,
  root,
  runMain,
  runSteps,
  startBackground,
} from './go-install.mjs'

const logPath = resolve(root, 'tmp/install-local-go-macos.log')
const PLIST_BUDDY = '/usr/libexec/PlistBuddy'

export function macosArch(nodeArch) {
  if (nodeArch === 'arm64') return 'arm64'
  if (nodeArch === 'x64') return 'amd64'
  throw new Error(`Unsupported macOS architecture: ${nodeArch}`)
}

export function buildInstallPlan({ version, universal = false, arch }) {
  const goarch = universal ? 'universal' : arch
  const appName = 'Jean Go'
  return {
    version,
    platform: `darwin/${goarch}`,
    // mygo build writes <out>/<goos>-<goarch>/<name>.app (mygo.json: out
    // "build", name "Jean").
    builtAppPath: resolve(root, `build/darwin-${goarch}/Jean.app`),
    stagedAppPath: resolve(root, `tmp/go-install/${appName}.app`),
    installAppPath: `/Applications/${appName}.app`,
    appName,
    bundleId: GO_INSTALL_DATA_DIR_NAME,
  }
}

export function installSteps(plan) {
  const plist = `${plan.stagedAppPath}/Contents/Info.plist`
  const setPlist = (key, value) => ({
    kind: 'run',
    command: PLIST_BUDDY,
    args: ['-c', `Set :${key} ${value}`, plist],
  })
  const swap = `${plan.installAppPath}.new-${process.pid}`
  return [
    {
      kind: 'run',
      command: 'go',
      args: [
        'tool',
        'mygo',
        'build',
        '-platform',
        plan.platform,
        '-skip-dmg',
        '-skip-notarize',
        '-sign',
        '-',
      ],
      env: { MYGO_LDFLAGS: goInstallLdflags(plan.version) },
    },
    { kind: 'run', command: 'rm', args: ['-rf', plan.stagedAppPath] },
    {
      kind: 'run',
      command: 'ditto',
      args: [plan.builtAppPath, plan.stagedAppPath],
    },
    setPlist('CFBundleIdentifier', plan.bundleId),
    setPlist('CFBundleName', plan.appName),
    setPlist('CFBundleDisplayName', plan.appName),
    // Editing Info.plist breaks the signature mygo made; sign ad hoc again.
    {
      kind: 'run',
      command: 'codesign',
      args: ['--force', '--deep', '-s', '-', plan.stagedAppPath],
    },
    { kind: 'quit-app', appPath: plan.installAppPath },
    { kind: 'run', command: 'rm', args: ['-rf', swap] },
    { kind: 'run', command: 'ditto', args: [plan.stagedAppPath, swap] },
    { kind: 'run', command: 'rm', args: ['-rf', plan.installAppPath] },
    { kind: 'run', command: 'mv', args: [swap, plan.installAppPath] },
    { kind: 'run', command: 'open', args: [plan.installAppPath] },
  ]
}

function usage() {
  console.log(`Usage: bun run install:local:go [-- --foreground] [-- --universal] [-- --dry-run]

Builds the Go desktop app with mygo, installs it as /Applications/Jean Go.app
(bundle id ${GO_INSTALL_DATA_DIR_NAME}, data in ~/Library/Application Support/${GO_INSTALL_DATA_DIR_NAME})
next to the Rust Jean.app, quitting and reopening a running Jean Go.

Options:
  --foreground  Run in this terminal instead of detaching
  --universal   Build a universal Apple Silicon + Intel app
  --dry-run     Print the steps without building or installing
`)
}

async function main(args) {
  const options = parseArgs(args)
  if (options.help) {
    usage()
    return
  }
  if (process.platform !== 'darwin' && !options.dryRun) {
    throw new Error('This installer only works on macOS.')
  }
  if (options.background) {
    startBackground(fileURLToPath(import.meta.url), args, logPath, 'Jean Go')
    return
  }

  const plan = buildInstallPlan({
    version: packageVersion(),
    universal: args.includes('--universal'),
    arch: process.platform === 'darwin' ? macosArch(process.arch) : 'arm64',
  })
  runSteps(installSteps(plan), options)
  if (!options.dryRun) console.log('Jean Go has been installed and reopened.')
}

if (import.meta.url === `file://${process.argv[1]}`) {
  runMain(main)
}
