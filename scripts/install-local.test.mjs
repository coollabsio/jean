import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import test from 'node:test'

import {
  appProcessPattern,
  describeStep,
  installLdflags,
  parseArgs,
} from './install-local-lib.mjs'
import * as macos from './install-local-macos.mjs'
import * as server from './install-local-server.mjs'

const VERSION = '-X github.com/coollabsio/jean/internal/app.Version=1.2.3'
const RELEASE = `${VERSION} -X github.com/coollabsio/jean/internal/jeanmcp.BuildMode=prod`

const commands = steps =>
  steps
    .filter(step => step.kind === 'run')
    .map(step => [step.command, ...step.args])

test('installs use the release MCP name and data dir; dev installs keep jean-dev', () => {
  assert.equal(installLdflags('1.2.3'), RELEASE)
  assert.equal(installLdflags('1.2.3', { dev: true }), VERSION)
  assert.doesNotMatch(installLdflags('1.2.3'), /DataDirName/)
})

test('parseArgs runs in the background unless foreground, dry run or the child', () => {
  assert.equal(parseArgs([]).background, true)
  assert.equal(parseArgs(['--foreground']).background, false)
  assert.equal(parseArgs(['--install-child']).background, false)
  assert.deepEqual(parseArgs(['--dry-run']), {
    help: false,
    dryRun: true,
    background: false,
  })
})

test('server plan replaces the installed jean-server by default', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })

  assert.equal(plan.installPath, '/usr/local/bin/jean-server')
  assert.equal(plan.service, 'jean-server.service')
  assert.equal(plan.dev, false)
})

test('server plan honors install path and service overrides', () => {
  const plan = server.buildInstallPlan({
    env: {
      JEAN_SERVER_INSTALL_PATH: '/usr/local/bin/jean-server-dev',
      JEAN_SERVER_SERVICE: 'jean-dev.service',
    },
    version: '1.2.3',
    dev: true,
  })

  assert.equal(plan.installPath, '/usr/local/bin/jean-server-dev')
  assert.equal(plan.service, 'jean-dev.service')
  const build = server.installSteps(plan).find(step => step.command === 'go')
  assert.ok(build.args.includes(VERSION))
})

test('server steps build without cgo, install atomically and restart the unit', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })
  const steps = server.installSteps(plan)

  // The binary embeds the frontend: build it first, install no dist/.
  assert.deepEqual(commands(steps)[0], ['bun', 'run', 'build'])
  const build = steps.find(step => step.command === 'go')
  assert.deepEqual(build.env, { CGO_ENABLED: '0' })
  assert.deepEqual(build.args.slice(-3), [
    '-o',
    plan.builtBinary,
    './cmd/jean-server',
  ])
  assert.ok(build.args.includes(RELEASE))
  assert.deepEqual(
    steps.filter(step => step.kind === 'install-file').map(step => step.to),
    ['/usr/local/bin/jean-server']
  )
  // The unit and its env file are the user's: never rewritten.
  assert.deepEqual(
    commands(steps).filter(command => command[0] === 'systemctl'),
    [['systemctl', 'restart', '--no-block', 'jean-server.service']]
  )
})

test('macOS plan builds universal by default and replaces /Applications/Jean.app', () => {
  // Releases publish only update-darwin-universal.json: an arch build
  // by default could never update itself.
  const plan = macos.buildInstallPlan({ version: '1.2.3' })

  assert.equal(plan.platform, 'darwin/universal')
  assert.match(plan.builtAppPath, /\/build\/darwin-universal\/Jean\.app$/)
  assert.equal(plan.installAppPath, '/Applications/Jean.app')
})

test('macOS plan builds one arch on request and maps Node arch names', () => {
  const plan = macos.buildInstallPlan({ version: '1.2.3', arch: 'arm64' })

  assert.equal(plan.platform, 'darwin/arm64')
  assert.match(plan.builtAppPath, /\/build\/darwin-arm64\/Jean\.app$/)
  assert.equal(macos.macosArch('x64'), 'amd64')
  assert.equal(macos.macosArch('arm64'), 'arm64')
  assert.throws(() => macos.macosArch('ia32'))
})

test('macOS steps build a release app, quit Jean, then swap the bundle', () => {
  const plan = macos.buildInstallPlan({ version: '1.2.3', arch: 'arm64' })
  const steps = macos.installSteps(plan)

  const build = steps[0]
  assert.deepEqual(build.args.slice(0, 5), [
    'tool',
    'mygo',
    'build',
    '-platform',
    'darwin/arm64',
  ])
  assert.ok(build.args.includes('-skip-dmg'))
  assert.deepEqual(build.env, { MYGO_LDFLAGS: RELEASE })
  // The bundle keeps mygo.json's identifier: no Info.plist edits.
  assert.equal(
    steps.some(step => step.command === '/usr/libexec/PlistBuddy'),
    false
  )

  const quit = steps.findIndex(step => step.kind === 'quit-app')
  const remove = steps.findIndex(
    step => step.command === 'rm' && step.args[1] === '/Applications/Jean.app'
  )
  assert.ok(0 < quit && quit < remove)
  assert.equal(steps[quit].appPath, '/Applications/Jean.app')
  assert.deepEqual(commands(steps).at(-1), ['open', '/Applications/Jean.app'])
})

test('describeStep prints runnable shell commands', () => {
  assert.equal(
    describeStep({
      kind: 'run',
      command: 'go',
      args: ['build', '-ldflags', '-X a=b -X c=d'],
      env: { CGO_ENABLED: '0' },
    }),
    "$ CGO_ENABLED=0 go build -ldflags '-X a=b -X c=d'"
  )
})

test('appProcessPattern matches only the main process of the app bundle', () => {
  const pattern = new RegExp(appProcessPattern('/Applications/Jean.app'))
  // The Go app's and the Rust app's executables.
  assert.ok(pattern.test('/Applications/Jean.app/Contents/MacOS/Jean'))
  assert.ok(pattern.test('/Applications/Jean.app/Contents/MacOS/jean'))
  // Detached chat hosts and the MCP stdio server must keep running.
  assert.ok(
    !pattern.test(
      '/Applications/Jean.app/Contents/MacOS/Jean --jean-claude-host /tmp/x'
    )
  )
  assert.ok(!pattern.test('/Applications/Jean Go.app/Contents/MacOS/Jean'))
  assert.ok(!pattern.test('/Applications/Jeanxapp/Contents/MacOS/Jean'))
  assert.ok(
    !pattern.test('ditto /tmp/x /Applications/Jean.app/Contents/MacOS/Jean')
  )
})

test('both installers dry-run without building or installing', () => {
  for (const script of [
    'install-local-server.mjs',
    'install-local-macos.mjs',
  ]) {
    const result = spawnSync('node', [`scripts/${script}`, '--dry-run'], {
      encoding: 'utf8',
    })
    assert.equal(result.status, 0, result.stderr)
    assert.match(result.stdout, /Dry run: nothing is built or installed/)
  }
})
