import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import test from 'node:test'

import {
  describeStep,
  goInstallLdflags,
  appProcessPattern,
  parseArgs,
} from './go-install.mjs'
import * as macos from './install-local-go-macos.mjs'
import * as server from './install-local-go-server.mjs'

const LDFLAGS =
  '-X github.com/coollabsio/jean/internal/app.Version=1.2.3 -X github.com/coollabsio/jean/internal/core.DataDirName=com.jean.desktop.go'

const commands = steps =>
  steps
    .filter(step => step.kind === 'run')
    .map(step => [step.command, ...step.args])

test('Go installs set the version and their own data dir, and keep the dev MCP name', () => {
  assert.equal(goInstallLdflags('1.2.3'), LDFLAGS)
  assert.doesNotMatch(goInstallLdflags('1.2.3'), /BuildMode/)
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

test('server plan installs next to the Rust jean-server by default', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })

  assert.equal(plan.installPath, '/usr/local/bin/jean-server-go')
  assert.equal(plan.service, 'jean-go.service')
  assert.equal(plan.unitPath, '/etc/systemd/system/jean-go.service')
  assert.equal(plan.port, '3457')
})

test('server plan honors install path and service overrides', () => {
  const plan = server.buildInstallPlan({
    env: {
      JEAN_SERVER_INSTALL_PATH: '/opt/jean/jean-server-go',
      JEAN_SERVER_SERVICE: 'jean-go-dev.service',
    },
    version: '1.2.3',
  })

  assert.equal(plan.installPath, '/opt/jean/jean-server-go')
  assert.equal(plan.unitPath, '/etc/systemd/system/jean-go-dev.service')
})

test('server steps build without cgo, install atomically and restart the Go unit', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })
  const steps = server.installSteps(plan, {
    currentUnit: server.renderSystemdUnit(plan),
  })

  // The binary embeds the frontend: build it first, install no dist/.
  assert.deepEqual(commands(steps)[0], ['bun', 'run', 'build'])
  const build = steps.find(step => step.command === 'go')
  assert.deepEqual(build.env, { CGO_ENABLED: '0' })
  assert.deepEqual(build.args.slice(-3), [
    '-o',
    plan.builtBinary,
    './cmd/jean-server',
  ])
  assert.ok(build.args.includes(LDFLAGS))
  assert.deepEqual(
    steps.filter(step => step.kind.startsWith('install-')).map(step => step.to),
    ['/usr/local/bin/jean-server-go']
  )
  assert.deepEqual(commands(steps).at(-1), [
    'systemctl',
    'restart',
    '--no-block',
    'jean-go.service',
  ])
  assert.equal(
    steps.some(step => step.kind === 'write-file'),
    false
  )
})

test('server steps create and enable the unit only when it is missing', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })
  const steps = server.installSteps(plan, { currentUnit: null })

  const unit = steps.find(step => step.kind === 'write-file')
  assert.equal(unit.path, '/etc/systemd/system/jean-go.service')
  assert.deepEqual(commands(steps).slice(-3), [
    ['systemctl', 'daemon-reload'],
    ['systemctl', 'enable', 'jean-go.service'],
    ['systemctl', 'restart', '--no-block', 'jean-go.service'],
  ])
})

test('server steps rewrite a stale unit without re-enabling it', () => {
  const plan = server.buildInstallPlan({ env: {}, version: '1.2.3' })
  // Earlier installs served the frontend from a dist dir on disk.
  const stale = server
    .renderSystemdUnit(plan)
    .replace(
      'Environment=JEAN_SERVER_SERVICE',
      'Environment=JEAN_DIST_DIR=/usr/local/share/jean-go/dist\nEnvironment=JEAN_SERVER_SERVICE'
    )
  const steps = server.installSteps(plan, { currentUnit: stale })

  const unit = steps.find(step => step.kind === 'write-file')
  assert.equal(unit.content, server.renderSystemdUnit(plan))
  assert.deepEqual(commands(steps).slice(-2), [
    ['systemctl', 'daemon-reload'],
    ['systemctl', 'restart', '--no-block', 'jean-go.service'],
  ])
})

test('the Go unit never points at the Rust server, its env file or its unit', () => {
  const unit = server.renderSystemdUnit(
    server.buildInstallPlan({ env: {}, version: '1.2.3' })
  )

  assert.match(unit, /^ExecStart=\/usr\/local\/bin\/jean-server-go$/m)
  assert.match(unit, /^EnvironmentFile=-\/etc\/jean-go\.env$/m)
  assert.match(unit, /^Environment=JEAN_PORT=3457$/m)
  // The binary serves its embedded frontend; a dist dir would go stale.
  assert.doesNotMatch(unit, /JEAN_DIST_DIR/)
  // The server restarts JEAN_SERVER_SERVICE after a self-update.
  assert.match(unit, /^Environment=JEAN_SERVER_SERVICE=jean-go\.service$/m)
  assert.match(unit, /^Type=simple$/m)
  assert.match(unit, /^User=root$/m)
  assert.match(unit, /^Restart=on-failure$/m)
  assert.doesNotMatch(unit, /jean-server\.env|jean-server\.service|3456/)
})

test('macOS plan installs Jean Go.app with its own bundle id', () => {
  const plan = macos.buildInstallPlan({ version: '1.2.3', arch: 'arm64' })

  assert.equal(plan.platform, 'darwin/arm64')
  assert.match(plan.builtAppPath, /\/build\/darwin-arm64\/Jean\.app$/)
  assert.equal(plan.installAppPath, '/Applications/Jean Go.app')
  assert.equal(plan.bundleId, 'com.jean.desktop.go')
})

test('macOS plan builds universal on request and maps Node arch names', () => {
  const plan = macos.buildInstallPlan({
    version: '1.2.3',
    universal: true,
    arch: 'arm64',
  })

  assert.equal(plan.platform, 'darwin/universal')
  assert.match(plan.builtAppPath, /\/build\/darwin-universal\/Jean\.app$/)
  assert.equal(macos.macosArch('x64'), 'amd64')
  assert.equal(macos.macosArch('arm64'), 'arm64')
  assert.throws(() => macos.macosArch('ia32'))
})

test('macOS steps rename the bundle, re-sign it, then replace only Jean Go', () => {
  const plan = macos.buildInstallPlan({ version: '1.2.3', arch: 'arm64' })
  const steps = macos.installSteps(plan)
  const run = commands(steps)

  const build = steps[0]
  assert.deepEqual(build.args.slice(0, 5), [
    'tool',
    'mygo',
    'build',
    '-platform',
    'darwin/arm64',
  ])
  assert.ok(build.args.includes('-skip-dmg'))
  assert.equal(build.env.MYGO_LDFLAGS, LDFLAGS)
  assert.deepEqual(build.env, { MYGO_LDFLAGS: LDFLAGS })

  const plist = `${plan.stagedAppPath}/Contents/Info.plist`
  for (const edit of [
    'Set :CFBundleIdentifier com.jean.desktop.go',
    'Set :CFBundleName Jean Go',
    'Set :CFBundleDisplayName Jean Go',
  ]) {
    assert.ok(
      run.some(
        command =>
          command[0] === '/usr/libexec/PlistBuddy' &&
          command[2] === edit &&
          command[3] === plist
      ),
      edit
    )
  }

  const index = predicate => steps.findIndex(predicate)
  const lastPlistEdit = steps.findLastIndex(
    step => step.command === '/usr/libexec/PlistBuddy'
  )
  const sign = index(step => step.command === 'codesign')
  const quit = index(step => step.kind === 'quit-app')
  assert.ok(lastPlistEdit < sign && sign < quit)
  assert.deepEqual(steps[sign].args, [
    '--force',
    '--deep',
    '-s',
    '-',
    plan.stagedAppPath,
  ])
  assert.equal(steps[quit].appPath, '/Applications/Jean Go.app')

  // Nothing touches the Rust app.
  assert.equal(
    run.some(command => command.includes('/Applications/Jean.app')),
    false
  )
  assert.deepEqual(run.at(-1), ['open', '/Applications/Jean Go.app'])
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

test('appProcessPattern matches only the app bundle executable', () => {
  const pattern = new RegExp(appProcessPattern('/Applications/Jean Go.app'))
  assert.ok(pattern.test('/Applications/Jean Go.app/Contents/MacOS/Jean'))
  assert.ok(!pattern.test('/Applications/Jean.app/Contents/MacOS/Jean'))
  assert.ok(!pattern.test('/Applications/Jean Gooapp/Contents/MacOS/Jean'))
  assert.ok(
    !pattern.test("ditto /tmp/x '/Applications/Jean Go.app/Contents/MacOS/'")
  )
})

test('both installers dry-run without building or installing', () => {
  for (const script of [
    'install-local-go-server.mjs',
    'install-local-go-macos.mjs',
  ]) {
    if (script.includes('server') && process.platform !== 'linux') continue
    const result = spawnSync('node', [`scripts/${script}`, '--dry-run'], {
      encoding: 'utf8',
    })
    assert.equal(result.status, 0, result.stderr)
    assert.match(result.stdout, /Dry run: nothing is built or installed/)
  }
})
