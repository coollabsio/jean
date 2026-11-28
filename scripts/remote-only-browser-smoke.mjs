#!/usr/bin/env node
// Headless check that the remote-only UI connects to one jean-server and then
// switches to a second one. Run from the repo root after `bun install`.
import { spawn } from 'node:child_process'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { chromium } from '@playwright/test'

const root = new URL('..', import.meta.url).pathname
const bin =
  process.env.JEAN_SERVER_BIN ??
  join(root, 'src-server/target/debug/jean-server')
const port = 1425
const work = mkdtempSync(join(tmpdir(), 'jean-remote-only-'))

function start(command, args, env, logPath) {
  const child = spawn(command, args, {
    cwd: root,
    env: { ...process.env, ...env },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  let log = ''
  const onData = chunk => {
    log += chunk.toString()
  }
  child.stdout.on('data', onData)
  child.stderr.on('data', onData)
  child.on('error', error => {
    log += `\nspawn error: ${error.message}\n`
  })
  child.logPath = logPath
  child.readLog = () => log
  return child
}

function waitFor(child, pattern, seconds) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      reject(new Error(`timed out waiting for ${pattern}\n${child.readLog()}`))
    }, seconds * 1000)
    const tick = setInterval(() => {
      if (child.readLog().includes(pattern)) {
        clearTimeout(timer)
        clearInterval(tick)
        resolve()
      }
    }, 200)
  })
}

const one = start(
  bin,
  ['--host', '127.0.0.1', '--port', '18761', '--token', 'ios-token-one'],
  {
    HOME: join(work, 'one'),
    XDG_DATA_HOME: join(work, 'one', 'data'),
    XDG_CONFIG_HOME: join(work, 'one', 'config'),
    XDG_CACHE_HOME: join(work, 'one', 'cache'),
    RUST_LOG: 'info',
    JEAN_ALLOWED_ORIGINS: '*',
  }
)
const two = start(
  bin,
  ['--host', '127.0.0.1', '--port', '18762', '--token', 'ios-token-two'],
  {
    HOME: join(work, 'two'),
    XDG_DATA_HOME: join(work, 'two', 'data'),
    XDG_CONFIG_HOME: join(work, 'two', 'config'),
    XDG_CACHE_HOME: join(work, 'two', 'cache'),
    RUST_LOG: 'info',
    JEAN_ALLOWED_ORIGINS: '*',
  }
)
const vite = start(
  'bun',
  [
    'run',
    'dev',
    '--',
    '--host',
    '127.0.0.1',
    '--port',
    String(port),
    '--strictPort',
  ],
  { VITE_JEAN_MOBILE_REMOTE_ONLY: 'true' }
)

const children = [one, two, vite]
function stop() {
  for (const child of children) child.kill('SIGTERM')
}
process.on('exit', stop)

try {
  await Promise.all([
    waitFor(one, 'HTTP server listening', 60),
    waitFor(two, 'HTTP server listening', 60),
    waitFor(vite, 'Local:', 60),
  ])

  const browser = await chromium.launch({ headless: true })
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
  page.on('pageerror', error => console.error('pageerror', error.message))
  page.on('console', message => {
    if (message.type() === 'error') console.error('console', message.text())
  })
  await page.goto(`http://127.0.0.1:${port}`, { waitUntil: 'domcontentloaded' })
  try {
    await page
      .getByRole('button', { name: 'Add remote' })
      .waitFor({ timeout: 20000 })
  } catch (error) {
    await page.screenshot({
      path: '/tmp/remote-only-smoke.png',
      fullPage: true,
    })
    console.error('page text:', await page.locator('body').innerText())
    throw error
  }
  await page.getByRole('button', { name: 'Add remote' }).click()
  await page.getByLabel('Name').fill('One')
  await page.getByLabel('Web Access URL').fill('http://127.0.0.1:18761')
  await page.getByLabel('Access token').fill('ios-token-one')
  await page.getByRole('button', { name: 'Save & Connect' }).click()

  await waitFor(one, 'authenticated /ws connection', 40)
  if (two.readLog().includes('authenticated /ws connection')) {
    throw new Error('server two connected before the switch')
  }
  if (
    !one.readLog().includes('authenticated /api/init') &&
    !one.readLog().includes('authenticated invoke get_server_capabilities')
  ) {
    throw new Error(`server one connected without an invoke\n${one.readLog()}`)
  }

  await page.getByRole('button', { name: 'Show Left Sidebar' }).click()
  await page.getByRole('button', { name: 'Sidebar options' }).click()
  await page.getByRole('menuitem', { name: 'Servers' }).click()
  await page.getByRole('button', { name: 'Add remote' }).click()
  await page.getByLabel('Name').fill('Two')
  await page.getByLabel('Web Access URL').fill('http://127.0.0.1:18762')
  await page.getByLabel('Access token').fill('ios-token-two')
  await page.getByRole('button', { name: 'Save & Connect' }).click()

  await waitFor(two, 'authenticated /ws connection', 40)
  const invokeDeadline = Date.now() + 20_000
  while (Date.now() < invokeDeadline) {
    const log = two.readLog()
    if (
      log.includes('authenticated /api/init') ||
      log.includes('authenticated invoke get_server_capabilities')
    ) {
      break
    }
    await new Promise(resolve => setTimeout(resolve, 200))
  }
  if (
    !two.readLog().includes('authenticated /api/init') &&
    !two.readLog().includes('authenticated invoke get_server_capabilities')
  ) {
    throw new Error(`server two connected without an invoke\n${two.readLog()}`)
  }
  if (!one.readLog().includes('WebSocket client disconnected')) {
    throw new Error(`server one did not disconnect\n${one.readLog()}`)
  }

  await browser.close()
  console.log('remote-only browser smoke passed')
  console.log(
    one
      .readLog()
      .split('\n')
      .filter(
        line =>
          line.includes('authenticated') || line.includes('WebSocket client')
      )
      .join('\n')
  )
  console.log(
    two
      .readLog()
      .split('\n')
      .filter(
        line =>
          line.includes('authenticated') || line.includes('WebSocket client')
      )
      .join('\n')
  )
} catch (error) {
  console.error(error)
  console.error('--- server one ---')
  console.error(one.readLog())
  console.error('--- server two ---')
  console.error(two.readLog())
  console.error('--- vite ---')
  console.error(vite.readLog())
  process.exitCode = 1
} finally {
  stop()
}
