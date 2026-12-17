const API = 'https://api.appstoreconnect.apple.com/v1'

function env(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set`)
  return value
}

const appId = env('ASC_APP_ID')
const buildNumber = env('BUILD_NUMBER')

type Distribution = {
  internalGroup: string
  externalGroup: string | null
}

const distribution: Distribution = {
  internalGroup: env('TESTFLIGHT_INTERNAL_GROUP'),
  externalGroup:
    process.env.DISTRIBUTE_EXTERNAL === 'true'
      ? env('TESTFLIGHT_EXTERNAL_GROUP')
      : null,
}
const pem = await Bun.file(env('ASC_KEY_PATH')).text()
const key = await crypto.subtle.importKey(
  'pkcs8',
  Buffer.from(pem.replace(/-----[^-]+-----|\s/g, ''), 'base64'),
  { name: 'ECDSA', namedCurve: 'P-256' },
  false,
  ['sign']
)

const b64url = (data: string | ArrayBuffer) =>
  Buffer.from(
    typeof data === 'string'
      ? new TextEncoder().encode(data)
      : new Uint8Array(data)
  ).toString('base64url')

// A new token for each request: processing can take longer than the 20 minutes that a token can live.
async function token(): Promise<string> {
  const now = Math.floor(Date.now() / 1000)
  const header = b64url(
    JSON.stringify({ alg: 'ES256', kid: env('ASC_KEY_ID'), typ: 'JWT' })
  )
  const payload = b64url(
    JSON.stringify({
      iss: env('ASC_ISSUER_ID'),
      iat: now,
      exp: now + 600,
      aud: 'appstoreconnect-v1',
    })
  )
  const signature = await crypto.subtle.sign(
    { name: 'ECDSA', hash: 'SHA-256' },
    key,
    new TextEncoder().encode(`${header}.${payload}`)
  )
  return `${header}.${payload}.${b64url(signature)}`
}

type Resource = { id: string; attributes?: Record<string, unknown> }

async function request(
  method: string,
  path: string,
  body?: unknown
): Promise<{ ok: boolean; status: number; json: any }> {
  const res = await fetch(`${API}${path}`, {
    method,
    headers: {
      Authorization: `Bearer ${await token()}`,
      'Content-Type': 'application/json',
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  return { ok: res.ok, status: res.status, json: text ? JSON.parse(text) : {} }
}

async function call(
  method: string,
  path: string,
  body?: unknown
): Promise<any> {
  const res = await request(method, path, body)
  if (!res.ok)
    throw new Error(
      `${method} ${path} failed (${res.status}): ${JSON.stringify(res.json)}`
    )
  return res.json
}

async function findGroup(
  name: string,
  kind: 'internal' | 'external'
): Promise<Resource> {
  const query = new URLSearchParams({
    'filter[app]': appId,
    'filter[name]': name,
    'filter[isInternalGroup]': String(kind === 'internal'),
  })
  const group = (
    (await call('GET', `/betaGroups?${query}`)).data as Resource[]
  ).find(g => g.attributes?.name === name)
  if (!group) {
    throw new Error(
      `No ${kind} TestFlight group named "${name}". Make it in App Store Connect, or change TESTFLIGHT_${kind.toUpperCase()}_GROUP in the workflow.`
    )
  }
  return group
}

// App Store Connect can report a build as VALID before its beta groups can see it,
// and then answers 404 for the build. Retry for up to 10 minutes.
async function addToGroup(group: Resource, name: string): Promise<void> {
  const path = `/betaGroups/${group.id}/relationships/builds`
  const deadline = Date.now() + 10 * 60_000
  for (;;) {
    const res = await request('POST', path, { data: [buildRef] })
    if (res.ok) break
    if (res.status !== 404 || Date.now() > deadline)
      throw new Error(
        `POST ${path} failed (${res.status}): ${JSON.stringify(res.json)}`
      )
    console.log(`"${name}" cannot see the build yet (404), retrying`)
    await Bun.sleep(30_000)
  }
  console.log(`Added the build to "${name}"`)
}

const buildQuery = new URLSearchParams({
  'filter[app]': appId,
  'filter[version]': buildNumber,
  'filter[preReleaseVersion.version]': env('APP_VERSION'),
  'fields[builds]': 'processingState',
})
const deadline = Date.now() + 45 * 60_000
let build: Resource | undefined
for (;;) {
  build = (await call('GET', `/builds?${buildQuery}`)).data[0]
  const state = build?.attributes?.processingState
  console.log(`Build ${buildNumber}: ${state ?? 'not visible yet'}`)
  if (state === 'VALID') break
  if (state === 'FAILED' || state === 'INVALID')
    throw new Error(`Build processing ended with ${state}`)
  if (Date.now() > deadline)
    throw new Error('Build did not finish processing in 45 minutes')
  await Bun.sleep(30_000)
}
const buildRef = { type: 'builds', id: build!.id }

const internalGroup = await findGroup(distribution.internalGroup, 'internal')

const whatsNew = (
  process.env.WHAT_TO_TEST?.trim() || `Build ${buildNumber}`
).slice(0, 4000)
const localization: Resource | undefined = (
  await call('GET', `/builds/${buildRef.id}/betaBuildLocalizations`)
).data[0]
if (localization) {
  await call('PATCH', `/betaBuildLocalizations/${localization.id}`, {
    data: {
      type: 'betaBuildLocalizations',
      id: localization.id,
      attributes: { whatsNew },
    },
  })
} else {
  await call('POST', '/betaBuildLocalizations', {
    data: {
      type: 'betaBuildLocalizations',
      attributes: { locale: 'en-US', whatsNew },
      relationships: { build: { data: buildRef } },
    },
  })
}

// A group with automatic distribution gets every build, and App Store Connect refuses to add one to it.
if (internalGroup.attributes?.hasAccessToAllBuilds) {
  console.log(
    `"${distribution.internalGroup}" gets every build (automatic distribution)`
  )
} else {
  await addToGroup(internalGroup, distribution.internalGroup)
}

if (distribution.externalGroup === null) {
  console.log(
    'Skipped the external group and Beta App Review (DISTRIBUTE_EXTERNAL is not true)'
  )
} else {
  const externalGroup = await findGroup(distribution.externalGroup, 'external')
  await addToGroup(externalGroup, distribution.externalGroup)

  // Already submitted or approved, another build of this version in review,
  // or incomplete Test Information comes back as 409/422. Warn and continue:
  // the build is already in the tester groups. Later builds of an approved
  // marketing version are auto-approved.
  const review = await request('POST', '/betaAppReviewSubmissions', {
    data: {
      type: 'betaAppReviewSubmissions',
      relationships: { build: { data: buildRef } },
    },
  })
  if (review.ok) {
    console.log('Submitted the build for Beta App Review')
  } else {
    const detail =
      review.json.errors?.[0]?.detail ?? JSON.stringify(review.json)
    console.log(
      `::warning::Beta App Review submission failed (${review.status}): ${detail}`
    )
  }
}
