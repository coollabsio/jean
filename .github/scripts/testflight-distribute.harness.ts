// Test-only entry: replaces fetch and Bun.sleep, then runs the distributor.
// testflight-distribute.test.ts starts this. It must not call Apple.

const callsPath = process.env.MOCK_CALLS_PATH
if (!callsPath) {
  console.error('MOCK_CALLS_PATH is not set')
  process.exit(2)
}

type Recorded = {
  method: string
  pathname: string
  search: Record<string, string>
  body: unknown
  processingState?: string
}

const calls: Recorded[] = []

async function persist(): Promise<void> {
  await Bun.write(callsPath!, JSON.stringify(calls))
}

let buildPolls = 0
const reviewStatus = Number(process.env.MOCK_REVIEW_STATUS ?? '201')
const reviewDetail = process.env.MOCK_REVIEW_DETAIL ?? ''

let sleepMocked = false
Bun.sleep = (async () => {
  sleepMocked = true
  calls.push({ method: 'SLEEP', pathname: '', search: {}, body: null })
  await persist()
}) as typeof Bun.sleep

await Bun.sleep(1)
if (!sleepMocked) {
  console.error('could not mock Bun.sleep')
  process.exit(2)
}
calls.length = 0
await persist()

const INTERNAL_GROUP = '90309f2b-bf6f-47b1-b1f9-0f1a547e3daf'
const PUBLIC_GROUP = '1ebb3275-c466-4620-b5c9-e660ca7a896f'

globalThis.fetch = (async (input, init) => {
  const url = new URL(String(input))
  if (url.origin !== 'https://api.appstoreconnect.apple.com') {
    throw new Error(`refusing non-ASC host ${url.origin}`)
  }
  const method = init?.method ?? 'GET'
  const search: Record<string, string> = {}
  url.searchParams.forEach((value, key) => {
    search[key] = value
  })
  let body: unknown = null
  if (typeof init?.body === 'string' && init.body.length > 0) {
    body = JSON.parse(init.body)
  }
  const recorded: Recorded = {
    method,
    pathname: url.pathname,
    search,
    body,
  }

  const record = async (extra?: Partial<Recorded>) => {
    calls.push({ ...recorded, ...extra })
    await persist()
  }

  if (method === 'GET' && url.pathname === '/v1/builds') {
    buildPolls += 1
    const processingState = buildPolls === 1 ? 'PROCESSING' : 'VALID'
    await record({ processingState })
    return Response.json({
      data: [{ id: 'build-1', attributes: { processingState } }],
    })
  }

  if (method === 'GET' && url.pathname === '/v1/betaGroups') {
    await record()
    const name = search['filter[name]']
    const internal = search['filter[isInternalGroup]']
    if (name === 'coolLabs Team' && internal === 'true') {
      return Response.json({
        data: [
          {
            id: INTERNAL_GROUP,
            attributes: {
              name,
              isInternalGroup: true,
              hasAccessToAllBuilds: false,
            },
          },
        ],
      })
    }
    if (name === 'Public' && internal === 'false') {
      return Response.json({
        data: [
          {
            id: PUBLIC_GROUP,
            attributes: { name, isInternalGroup: false },
          },
        ],
      })
    }
    return Response.json({ data: [] })
  }

  if (
    method === 'GET' &&
    url.pathname === '/v1/builds/build-1/betaBuildLocalizations'
  ) {
    await record()
    return Response.json({
      data: [{ id: 'loc-1', attributes: { locale: 'en-US', whatsNew: '' } }],
    })
  }

  if (
    method === 'PATCH' &&
    url.pathname === '/v1/betaBuildLocalizations/loc-1'
  ) {
    await record()
    return Response.json({
      data: { id: 'loc-1', type: 'betaBuildLocalizations' },
    })
  }

  if (
    method === 'POST' &&
    (url.pathname === `/v1/betaGroups/${INTERNAL_GROUP}/relationships/builds` ||
      url.pathname === `/v1/betaGroups/${PUBLIC_GROUP}/relationships/builds`)
  ) {
    await record()
    return new Response(null, { status: 204 })
  }

  if (method === 'POST' && url.pathname === '/v1/betaAppReviewSubmissions') {
    await record()
    if (reviewStatus >= 200 && reviewStatus < 300) {
      return Response.json(
        { data: { id: 'submission-1', type: 'betaAppReviewSubmissions' } },
        { status: reviewStatus }
      )
    }
    return Response.json(
      { errors: [{ status: String(reviewStatus), detail: reviewDetail }] },
      { status: reviewStatus }
    )
  }

  await record()
  return Response.json(
    { errors: [{ detail: `unexpected ${method} ${url.pathname}` }] },
    { status: 500 }
  )
}) as typeof fetch

try {
  await import('./testflight-distribute')
} finally {
  await persist()
}
