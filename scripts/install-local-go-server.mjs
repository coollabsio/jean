#!/usr/bin/env node

// Builds the Go jean-server from this checkout and installs it next to the
// Rust jean-server: its own binary (frontend embedded), data dir, port and
// systemd unit.

import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  goInstallLdflags,
  packageVersion,
  parseArgs,
  root,
  runMain,
  runSteps,
  startBackground,
} from './go-install.mjs'

const logPath = resolve(root, 'tmp/install-local-go-server.log')

export function buildInstallPlan({ env = process.env, version }) {
  const service = env.JEAN_SERVER_SERVICE ?? 'jean-go.service'
  return {
    version,
    builtBinary: resolve(root, 'tmp/go-install/jean-server-go'),
    installPath:
      env.JEAN_SERVER_INSTALL_PATH ?? '/usr/local/bin/jean-server-go',
    service,
    unitPath: `/etc/systemd/system/${service}`,
    envFile: '/etc/jean-go.env',
    port: '3457',
  }
}

// Modeled on the Rust jean-server.service. EnvironmentFile values override
// the Environment defaults. JEAN_SERVER_SERVICE names this unit, which the
// server restarts after a self-update (its default is jean-server.service,
// the Rust unit).
export function renderSystemdUnit(plan) {
  return `[Unit]
Description=Jean headless server (Go)
Documentation=https://github.com/coollabsio/jean
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
Environment=JEAN_PORT=${plan.port}
Environment=JEAN_SERVER_SERVICE=${plan.service}
EnvironmentFile=-${plan.envFile}
ExecStart=${plan.installPath}
Restart=on-failure
RestartSec=5
TimeoutStopSec=20

[Install]
WantedBy=multi-user.target
`
}

// currentUnit is the installed unit file, or null. The installer owns the
// unit: it rewrites one that differs (overrides go in the env file), and
// enables only a unit it creates.
export function installSteps(plan, { currentUnit }) {
  const steps = [
    { kind: 'run', command: 'bun', args: ['run', 'build'] },
    {
      kind: 'run',
      command: 'go',
      args: [
        'build',
        '-trimpath',
        '-ldflags',
        goInstallLdflags(plan.version),
        '-o',
        plan.builtBinary,
        './cmd/jean-server',
      ],
      env: { CGO_ENABLED: '0' },
    },
    { kind: 'install-file', from: plan.builtBinary, to: plan.installPath },
  ]
  const unit = renderSystemdUnit(plan)
  if (currentUnit !== unit) {
    steps.push(
      { kind: 'write-file', path: plan.unitPath, content: unit },
      { kind: 'run', command: 'systemctl', args: ['daemon-reload'] }
    )
  }
  if (currentUnit === null) {
    steps.push({
      kind: 'run',
      command: 'systemctl',
      args: ['enable', plan.service],
    })
  }
  steps.push({
    kind: 'run',
    command: 'systemctl',
    args: ['restart', '--no-block', plan.service],
  })
  return steps
}

function readUnit(path) {
  return existsSync(path) ? readFileSync(path, 'utf8') : null
}

function usage() {
  console.log(`Usage: bun run install:local:server:go [-- --foreground] [-- --dry-run]

Builds the frontend and the Go jean-server, which embeds it, installs the
binary next to the Rust jean-server, and restarts jean-go.service. The first
run creates and enables the unit (port 3457, data in
~/.local/share/com.jean.desktop.go); later runs rewrite the unit when it
differs. Port, host and token overrides go in /etc/jean-go.env.

Options:
  --foreground  Run in this terminal instead of detaching
  --dry-run     Print the steps without building or installing

Environment:
  JEAN_SERVER_INSTALL_PATH  Binary to replace (default: /usr/local/bin/jean-server-go)
  JEAN_SERVER_SERVICE       systemd unit (default: jean-go.service)
`)
}

async function main(args) {
  const options = parseArgs(args)
  if (options.help) {
    usage()
    return
  }
  if (process.platform !== 'linux') {
    throw new Error('This installer only works on Linux.')
  }
  if (options.background) {
    startBackground(
      fileURLToPath(import.meta.url),
      args,
      logPath,
      'jean-server-go'
    )
    return
  }

  const plan = buildInstallPlan({ version: packageVersion() })
  const steps = installSteps(plan, { currentUnit: readUnit(plan.unitPath) })
  runSteps(steps, options)
  if (!options.dryRun) {
    console.log(
      `Installed ${plan.installPath} and queued restart of ${plan.service}.`
    )
  }
}

if (import.meta.url === `file://${process.argv[1]}`) {
  runMain(main)
}
