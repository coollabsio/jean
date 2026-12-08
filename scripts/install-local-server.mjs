#!/usr/bin/env node

// Builds jean-server from this checkout (frontend embedded), replaces the
// installed binary and restarts its systemd unit. The unit and its env file
// stay as they are: create them first with scripts/install-jean-server.sh
// (see docs/headless-server.md).

import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  installLdflags,
  packageVersion,
  parseArgs,
  root,
  run,
  runMain,
  runSteps,
  startBackground,
} from './install-local-lib.mjs'

const logPath = resolve(root, 'tmp/install-local-server.log')

// dev: a second server next to the release one (install:local:dev). It keeps
// the dev MCP server name "jean-dev", so the two do not overwrite each
// other's entry in the CLI configs.
export function buildInstallPlan({ env = process.env, version, dev = false }) {
  return {
    version,
    dev,
    builtBinary: resolve(root, 'tmp/install-local/jean-server'),
    installPath: env.JEAN_SERVER_INSTALL_PATH ?? '/usr/local/bin/jean-server',
    service: env.JEAN_SERVER_SERVICE ?? 'jean-server.service',
  }
}

export function installSteps(plan) {
  return [
    // The binary embeds the frontend: build it first.
    { kind: 'run', command: 'bun', args: ['run', 'build'] },
    {
      kind: 'run',
      command: 'go',
      args: [
        'build',
        '-trimpath',
        '-ldflags',
        installLdflags(plan.version, { dev: plan.dev }),
        '-o',
        plan.builtBinary,
        './cmd/jean-server',
      ],
      env: { CGO_ENABLED: '0' },
    },
    { kind: 'install-file', from: plan.builtBinary, to: plan.installPath },
    {
      kind: 'run',
      command: 'systemctl',
      args: ['restart', '--no-block', plan.service],
    },
  ]
}

function usage() {
  console.log(`Usage: bun run install:local:server [-- --foreground] [-- --dry-run]
       bun run install:local:dev [-- --foreground] [-- --dry-run]

Builds the frontend and jean-server, which embeds it, replaces the installed
binary and restarts its systemd unit. install:local:dev installs the dev
server (jean-server-dev, jean-dev.service).

Options:
  --foreground  Run in this terminal instead of detaching
  --dry-run     Print the steps without building or installing
  --dev         Keep the dev MCP server name "jean-dev"

Environment:
  JEAN_SERVER_INSTALL_PATH  Binary to replace (default: /usr/local/bin/jean-server)
  JEAN_SERVER_SERVICE       systemd unit to restart (default: jean-server.service)
`)
}

async function main(args) {
  const options = parseArgs(args)
  if (options.help) {
    usage()
    return
  }
  if (process.platform !== 'linux' && !options.dryRun) {
    throw new Error('This installer only works on Linux.')
  }
  if (options.background) {
    startBackground(
      fileURLToPath(import.meta.url),
      args,
      logPath,
      'jean-server'
    )
    return
  }

  const plan = buildInstallPlan({
    version: packageVersion(),
    dev: args.includes('--dev'),
  })
  if (!options.dryRun) {
    const loadState = run(
      'systemctl',
      ['show', '--property=LoadState', '--value', plan.service],
      { capture: true }
    ).trim()
    if (loadState !== 'loaded') {
      throw new Error(
        `systemd unit ${plan.service} is not installed. Create it first with scripts/install-jean-server.sh (see docs/headless-server.md).`
      )
    }
  }
  runSteps(installSteps(plan), options)
  if (!options.dryRun) {
    console.log(
      `Installed ${plan.installPath} and queued restart of ${plan.service}.`
    )
  }
}

if (import.meta.url === `file://${process.argv[1]}`) {
  runMain(main)
}
