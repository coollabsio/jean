// Signs one Windows file with Azure Artifact Signing through jsign.
// The release workflow sets mygo.json windows.signCommand to run this for
// Jean.exe, the uninstaller and the installer. jsign reads AZURE_TENANT_ID,
// AZURE_CLIENT_ID and AZURE_CLIENT_SECRET from the environment itself.
// Docs: https://ebourg.github.io/jsign/ ("Signing with Azure Artifact Signing")
import { spawnSync } from 'node:child_process'
import { copyFileSync, mkdtempSync, renameSync, rmSync } from 'node:fs'
import path from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { URL } from 'node:url'

// Azure errors worth another attempt: InternalError, HTTP 429/5xx and
// dropped connections. Credential and permission errors never match.
const TRANSIENT =
  /\bInternalError - |HTTP Error (?:429|5\d\d)\b|java\.net\.(?:SocketTimeoutException|ConnectException)\b|Connection reset\b/
const ATTEMPTS = 4

const file = process.argv[2]
const env = name => {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set`)
  return value
}
if (!file) throw new Error('usage: node scripts/windows/sign.mjs <file>')

const args = [
  '-jar',
  env('JSIGN_JAR'),
  '--storetype',
  'TRUSTEDSIGNING',
  '--keystore',
  new URL(env('AZURE_TRUSTED_SIGNING_ENDPOINT')).host,
  '--alias',
  `${env('AZURE_TRUSTED_SIGNING_ACCOUNT_NAME')}/${env('AZURE_TRUSTED_SIGNING_CERTIFICATE_PROFILE_NAME')}`,
  '--alg',
  'SHA-256',
  '--tsaurl',
  'http://timestamp.acs.microsoft.com',
  '--tsmode',
  'RFC3161',
  '--replace',
]

for (let attempt = 1; ; attempt++) {
  // jsign changes its input in place: sign a copy, so that a failed attempt
  // never leaves a half-signed file.
  const dir = mkdtempSync(path.join(path.dirname(file), '.jsign-'))
  const copy = path.join(dir, path.basename(file))
  try {
    copyFileSync(file, copy)
    const run = spawnSync('java', [...args, copy], {
      stdio: ['ignore', 'inherit', 'pipe'],
      encoding: 'utf8',
    })
    process.stderr.write(run.stderr ?? '')
    if (run.status === 0) {
      renameSync(copy, file)
      break
    }
    if (attempt >= ATTEMPTS || !TRANSIENT.test(run.stderr ?? '')) {
      throw new Error(
        `jsign failed signing ${file} (exit ${run.status ?? run.error})`
      )
    }
    console.error(
      `Transient Azure error signing ${file}, attempt ${attempt} of ${ATTEMPTS}; retrying`
    )
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
  await sleep(5000 * 2 ** (attempt - 1))
}
