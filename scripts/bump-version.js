#!/usr/bin/env node

import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { readVersions, writeVersions } from './release-versions.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')

const bump = process.argv[2] || 'patch'
const isExplicitVersion = /^\d+\.\d+\.\d+$/.test(bump)
if (!isExplicitVersion && !['patch', 'minor', 'major'].includes(bump)) {
  console.error(`Usage: node scripts/bump-version.js [patch|minor|major|x.y.z]`)
  process.exit(1)
}

const current = readVersions(root)[0].version
const [major, minor, patch] = current.split('.').map(Number)

const newVersion = isExplicitVersion
  ? bump
  : bump === 'major'
    ? `${major + 1}.0.0`
    : bump === 'minor'
      ? `${major}.${minor + 1}.0`
      : `${major}.${minor}.${patch + 1}`

writeVersions(root, newVersion)

console.log(`Bumped version: ${current} → ${newVersion}`)
