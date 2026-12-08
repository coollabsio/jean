#!/usr/bin/env node

import { readVersions } from './release-versions.mjs'

const input = process.argv[2]

if (!input) {
  console.error('Usage: node scripts/assert-release-version.js <vX.Y.Z|X.Y.Z>')
  process.exit(1)
}

const expected = input.startsWith('v') ? input.slice(1) : input

if (!/^\d+\.\d+\.\d+([-.+][0-9A-Za-z.-]+)?$/.test(expected)) {
  console.error(`Release version must look like v1.2.3 or 1.2.3, got: ${input}`)
  process.exit(1)
}

let hasMismatch = false

console.log(`Expected release version: ${expected}`)
for (const { path, version } of readVersions(process.cwd())) {
  const ok = version === expected
  console.log(`${ok ? '✓' : '✗'} ${path}: ${version}`)
  if (!ok) {
    hasMismatch = true
  }
}

if (hasMismatch) {
  console.error(
    `Release version mismatch. Commit version updates before publishing ${input}.`
  )
  process.exit(1)
}
