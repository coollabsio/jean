import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import {
  cpSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

const MYGO_JSON = `{
  "name": "Jean",
  "version": "1.2.3",
  "linux": { "categories": ["Development"] }
}
`
const APP_GO = `package app

// Version is the product version.
var Version = "1.2.3"
`

function makeRepo() {
  const root = mkdtempSync(join(tmpdir(), 'jean-release-version-'))
  mkdirSync(join(root, 'scripts'))
  mkdirSync(join(root, 'internal/app'), { recursive: true })
  mkdirSync(join(root, 'mobile'))
  for (const file of [
    'bump-version.js',
    'assert-release-version.js',
    'release-versions.mjs',
  ]) {
    cpSync(`scripts/${file}`, join(root, 'scripts', file))
  }
  writeFileSync(
    join(root, 'package.json'),
    JSON.stringify(
      { name: 'jean', version: '1.2.3', type: 'module' },
      null,
      2
    ) + '\n'
  )
  writeFileSync(join(root, 'mygo.json'), MYGO_JSON)
  writeFileSync(join(root, 'mobile/mygo.json'), MYGO_JSON)
  writeFileSync(join(root, 'internal/app/app.go'), APP_GO)
  return root
}

const read = (root, path) => readFileSync(join(root, path), 'utf8')

test('bump-version updates package.json, both mygo.json files and the Go app version', () => {
  const root = makeRepo()
  try {
    execFileSync('node', ['scripts/bump-version.js', '1.2.4'], { cwd: root })

    assert.equal(JSON.parse(read(root, 'package.json')).version, '1.2.4')
    assert.equal(JSON.parse(read(root, 'mygo.json')).version, '1.2.4')
    assert.equal(JSON.parse(read(root, 'mobile/mygo.json')).version, '1.2.4')
    // The hand-formatted inline object keeps its layout.
    assert.match(
      read(root, 'mygo.json'),
      /"linux": \{ "categories": \["Development"\] \}/
    )
    assert.match(
      read(root, 'internal/app/app.go'),
      /^var Version = "1\.2\.4"$/m
    )
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('bump-version minor bumps from package.json', () => {
  const root = makeRepo()
  try {
    execFileSync('node', ['scripts/bump-version.js', 'minor'], { cwd: root })
    assert.equal(JSON.parse(read(root, 'mygo.json')).version, '1.3.0')
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('assert-release-version passes when every file matches the tag', () => {
  const root = makeRepo()
  try {
    const result = spawnSync(
      'node',
      ['scripts/assert-release-version.js', 'v1.2.3'],
      { cwd: root, encoding: 'utf8' }
    )
    assert.equal(result.status, 0, result.stderr)
    assert.match(result.stdout, /✓ internal\/app\/app\.go: 1\.2\.3/)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('assert-release-version names the file that lags behind', () => {
  const root = makeRepo()
  try {
    writeFileSync(
      join(root, 'internal/app/app.go'),
      APP_GO.replace('1.2.3', '1.2.2')
    )
    const result = spawnSync(
      'node',
      ['scripts/assert-release-version.js', 'v1.2.3'],
      { cwd: root, encoding: 'utf8' }
    )
    assert.equal(result.status, 1)
    assert.match(result.stdout, /✗ internal\/app\/app\.go: 1\.2\.2/)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})
