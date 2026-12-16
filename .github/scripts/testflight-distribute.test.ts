import { expect, test } from 'bun:test'
import { spawnSync } from 'node:child_process'
import { generateKeyPairSync } from 'node:crypto'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const ROOT = join(import.meta.dir, '../..')
const HARNESS = join(import.meta.dir, 'testflight-distribute.harness.ts')
const SCRIPT = join(import.meta.dir, 'testflight-distribute.ts')
const WORKFLOW = join(ROOT, '.github/workflows/testflight.yml')

const INTERNAL_GROUP = '90309f2b-bf6f-47b1-b1f9-0f1a547e3daf'
const PUBLIC_GROUP = '1ebb3275-c466-4620-b5c9-e660ca7a896f'

const pem = generateKeyPairSync('ec', {
  namedCurve: 'prime256v1',
}).privateKey.export({
  type: 'pkcs8',
  format: 'pem',
}) as string
const privateKeyMaterial = pem.replace(/-----[^-]+-----|\s/g, '')

type Recorded = {
  method: string
  pathname: string
  search: Record<string, string>
  body: unknown
  processingState?: string
}

function run(extra: Record<string, string | undefined>) {
  const dir = mkdtempSync(join(tmpdir(), 'jean-tf-'))
  const keyPath = join(dir, 'AuthKey_TESTKEY01.p8')
  const callsPath = join(dir, 'calls.json')
  writeFileSync(keyPath, pem)
  const env: Record<string, string> = {
    PATH: process.env.PATH ?? '',
    HOME: process.env.HOME ?? '',
    TMPDIR: process.env.TMPDIR ?? tmpdir(),
    ASC_APP_ID: '6845399488',
    ASC_KEY_ID: 'TESTKEY01',
    ASC_ISSUER_ID: '00000000-0000-0000-0000-000000000000',
    ASC_KEY_PATH: keyPath,
    BUILD_NUMBER: '79.1',
    APP_VERSION: '1.1.3',
    TESTFLIGHT_INTERNAL_GROUP: 'coolLabs Team',
    TESTFLIGHT_EXTERNAL_GROUP: 'Public',
    WHAT_TO_TEST: 'Ship the public beta',
    MOCK_CALLS_PATH: callsPath,
    MOCK_REVIEW_STATUS: '201',
  }
  for (const [key, value] of Object.entries(extra)) {
    if (value === undefined) delete env[key]
    else env[key] = value
  }
  const result = spawnSync(process.execPath, [HARNESS], {
    cwd: ROOT,
    encoding: 'utf8',
    env,
  })
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`
  let calls: Recorded[] = []
  try {
    calls = JSON.parse(readFileSync(callsPath, 'utf8')) as Recorded[]
  } catch {
    calls = []
  }
  rmSync(dir, { recursive: true, force: true })
  if (output.includes(privateKeyMaterial)) {
    throw new Error('distribution output included the ASC private key')
  }
  return { status: result.status, output, calls }
}

function assertExited(status: number | null, output: string) {
  if (status !== 0) throw new Error(`exit ${status}\n${output}`)
}

/**
 * Truth table of
 * `(github.event_name == 'release' && github.event.action == 'published') || (github.event_name == 'workflow_dispatch' && inputs.external)`.
 * GitHub's `&&` / `||` return the last evaluated operand. A boolean result becomes "true" or "false" in an env var, and the script accepts only "true".
 */
function workflowDistributesExternally(event: {
  name: string
  action?: string
  external?: boolean
}): boolean {
  const releasePublished =
    event.name === 'release' && event.action === 'published'
  const manualExternal =
    event.name === 'workflow_dispatch' && event.external === true
  return releasePublished || manualExternal
}

test('only a published release or a manual opt-in distributes externally', () => {
  const workflow = readFileSync(WORKFLOW, 'utf8')
  expect(workflow).toContain('default: false')
  expect(workflow).not.toContain('default: true')
  expect(workflow).toContain('release:')
  expect(workflow).toContain('types: [published]')
  expect(workflow).toContain(
    "DISTRIBUTE_EXTERNAL: ${{ (github.event_name == 'release' && github.event.action == 'published') || (github.event_name == 'workflow_dispatch' && inputs.external) }}"
  )
  expect(workflow).not.toContain(
    "DISTRIBUTE_EXTERNAL: ${{ github.event_name != 'workflow_dispatch' || inputs.external }}"
  )

  expect(workflowDistributesExternally({ name: 'push' })).toBe(false)
  expect(
    workflowDistributesExternally({ name: 'release', action: 'published' })
  ).toBe(true)
  expect(
    workflowDistributesExternally({ name: 'release', action: 'created' })
  ).toBe(false)
  expect(
    workflowDistributesExternally({
      name: 'workflow_dispatch',
      external: true,
    })
  ).toBe(true)
  expect(
    workflowDistributesExternally({
      name: 'workflow_dispatch',
      external: false,
    })
  ).toBe(false)
  expect(workflowDistributesExternally({ name: 'workflow_dispatch' })).toBe(
    false
  )
})

test('the script looks groups up by name', () => {
  const source = readFileSync(SCRIPT, 'utf8')
  expect(source).not.toContain(INTERNAL_GROUP)
  expect(source).not.toContain(PUBLIC_GROUP)
  expect(source).toContain('filter[name]')
})

test('DISTRIBUTE_EXTERNAL=true waits, adds both groups, and submits for review', () => {
  const { status, output, calls } = run({ DISTRIBUTE_EXTERNAL: 'true' })
  assertExited(status, output)

  const processing = calls.findIndex(
    call => call.processingState === 'PROCESSING'
  )
  const valid = calls.findIndex(call => call.processingState === 'VALID')
  const internal = calls.findIndex(
    call =>
      call.method === 'POST' &&
      call.pathname === `/v1/betaGroups/${INTERNAL_GROUP}/relationships/builds`
  )
  const externalLookup = calls.findIndex(
    call =>
      call.pathname === '/v1/betaGroups' &&
      call.search['filter[name]'] === 'Public'
  )
  const external = calls.findIndex(
    call =>
      call.method === 'POST' &&
      call.pathname === `/v1/betaGroups/${PUBLIC_GROUP}/relationships/builds`
  )
  const review = calls.findIndex(
    call =>
      call.method === 'POST' && call.pathname === '/v1/betaAppReviewSubmissions'
  )

  expect(processing).toBeGreaterThanOrEqual(0)
  expect(calls[processing + 1]?.method).toBe('SLEEP')
  expect(valid).toBeGreaterThan(processing)
  expect(internal).toBeGreaterThan(valid)
  expect(externalLookup).toBeGreaterThan(valid)
  expect(calls[externalLookup]?.search['filter[isInternalGroup]']).toBe('false')
  expect(calls[externalLookup]?.search['filter[app]']).toBe('6845399488')
  expect(external).toBeGreaterThan(externalLookup)
  expect(review).toBeGreaterThan(external)

  expect(calls[internal]?.body).toEqual({
    data: [{ type: 'builds', id: 'build-1' }],
  })
  expect(calls[external]?.body).toEqual({
    data: [{ type: 'builds', id: 'build-1' }],
  })
  expect(calls[review]?.body).toEqual({
    data: {
      type: 'betaAppReviewSubmissions',
      relationships: { build: { data: { type: 'builds', id: 'build-1' } } },
    },
  })

  expect(output).toContain('Added the build to "coolLabs Team"')
  expect(output).toContain('Added the build to "Public"')
  expect(output).toContain('Submitted the build for Beta App Review')
}, 20_000)

test('DISTRIBUTE_EXTERNAL=false keeps the build internal', () => {
  const { status, output, calls } = run({ DISTRIBUTE_EXTERNAL: 'false' })
  assertExited(status, output)
  expect(output).toContain('Added the build to "coolLabs Team"')
  expect(output).toContain(
    'Skipped the external group and Beta App Review (DISTRIBUTE_EXTERNAL is not true)'
  )
  expect(calls.some(call => call.search['filter[name]'] === 'Public')).toBe(
    false
  )
  expect(calls.some(call => call.pathname.includes(PUBLIC_GROUP))).toBe(false)
  expect(
    calls.some(call => call.pathname === '/v1/betaAppReviewSubmissions')
  ).toBe(false)
}, 20_000)

test('an unset DISTRIBUTE_EXTERNAL skips the external group', () => {
  const { status, output, calls } = run({ DISTRIBUTE_EXTERNAL: undefined })
  assertExited(status, output)
  expect(output).toContain(
    'Skipped the external group and Beta App Review (DISTRIBUTE_EXTERNAL is not true)'
  )
  expect(
    calls.some(call => call.pathname === '/v1/betaAppReviewSubmissions')
  ).toBe(false)
}, 20_000)

const reviewConflicts = [
  {
    name: 'already approved',
    status: '409',
    detail: 'This build is already approved for external testing.',
  },
  {
    name: 'another build of this version is in review',
    status: '409',
    detail: 'Another build of this version is already in beta review.',
  },
  {
    name: 'Test Information is incomplete',
    status: '422',
    detail:
      'Beta App Review Information is incomplete. Fill in Test Information.',
  },
]

for (const conflict of reviewConflicts) {
  test(`review ${conflict.status} (${conflict.name}) warns and still distributes`, () => {
    const { status, output, calls } = run({
      DISTRIBUTE_EXTERNAL: 'true',
      MOCK_REVIEW_STATUS: conflict.status,
      MOCK_REVIEW_DETAIL: conflict.detail,
    })
    assertExited(status, output)
    expect(output).toContain('Added the build to "coolLabs Team"')
    expect(output).toContain('Added the build to "Public"')
    expect(output).toContain(
      `::warning::Beta App Review submission failed (${conflict.status}): ${conflict.detail}`
    )
    expect(output).not.toContain('Submitted the build for Beta App Review')
    expect(
      calls.some(
        call =>
          call.method === 'POST' &&
          call.pathname ===
            `/v1/betaGroups/${PUBLIC_GROUP}/relationships/builds`
      )
    ).toBe(true)
  }, 20_000)
}
