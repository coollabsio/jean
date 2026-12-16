#!/usr/bin/env node

// Builds the desktop app with MyGo and installs it as /Applications/Jean.app
// (bundle id com.jean.desktop, the release app's data dir), replacing the
// installed Jean.

import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  installLdflags,
  packageVersion,
  parseArgs,
  root,
  runMain,
  runSteps,
  startBackground,
} from './install-local-lib.mjs'

const logPath = resolve(root, 'tmp/install-local-macos.log')

export function macosArch(nodeArch) {
  if (nodeArch === 'arm64') return 'arm64'
  if (nodeArch === 'x64') return 'amd64'
  throw new Error(`Unsupported macOS architecture: ${nodeArch}`)
}

// Universal by default, as releases: the build looks for updates in
// update-darwin-<goarch>.json, and releases publish only the universal one.
export function buildInstallPlan({ version, arch: goarch = 'universal' }) {
  return {
    version,
    platform: `darwin/${goarch}`,
    // mygo build writes <out>/<goos>-<goarch>/<name>.app (mygo.json: out
    // "build", name "Jean").
    builtAppPath: resolve(root, `build/darwin-${goarch}/Jean.app`),
    installAppPath: '/Applications/Jean.app',
  }
}

export function installSteps(plan) {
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
      env: { MYGO_LDFLAGS: installLdflags(plan.version) },
    },
    { kind: 'quit-app', appPath: plan.installAppPath },
    { kind: 'run', command: 'rm', args: ['-rf', swap] },
    { kind: 'run', command: 'ditto', args: [plan.builtAppPath, swap] },
    { kind: 'run', command: 'rm', args: ['-rf', plan.installAppPath] },
    { kind: 'run', command: 'mv', args: [swap, plan.installAppPath] },
    { kind: 'run', command: 'open', args: [plan.installAppPath] },
  ]
}

function usage() {
  console.log(`Usage: bun run install:local [-- --foreground] [-- --arch] [-- --dry-run]

Builds the desktop app with mygo and installs it as /Applications/Jean.app
(data in ~/Library/Application Support/com.jean.desktop), quitting and
reopening a running Jean. Running chats keep running.

Options:
  --foreground  Run in this terminal instead of detaching
  --arch        Build only for this Mac's CPU (faster). That app cannot
                update itself: releases publish only the universal app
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
    startBackground(fileURLToPath(import.meta.url), args, logPath, 'Jean')
    return
  }

  const plan = buildInstallPlan({
    version: packageVersion(),
    arch: args.includes('--arch')
      ? process.platform === 'darwin'
        ? macosArch(process.arch)
        : 'arm64'
      : 'universal',
  })
  runSteps(installSteps(plan), options)
  if (!options.dryRun) console.log('Jean has been installed and reopened.')
}

if (import.meta.url === `file://${process.argv[1]}`) {
  runMain(main)
}
