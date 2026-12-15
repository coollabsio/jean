// The files that carry Jean's release version. bump-version, prepare-release
// and assert-release-version all read and write this one table, so a new
// version file is added here once.

import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

// Each pattern captures the text before the version and the version itself.
// Files are edited in place so hand-formatted JSON keeps its layout.
export const VERSION_FILES = [
  { path: 'package.json', pattern: /^( {2}"version": )"([^"]*)"/m },
  { path: 'mygo.json', pattern: /^( {2}"version": )"([^"]*)"/m },
  // The iPhone app (TestFlight) carries the same version as the desktop app.
  { path: 'mobile/mygo.json', pattern: /^( {2}"version": )"([^"]*)"/m },
  { path: 'internal/app/app.go', pattern: /^(var Version = )"([^"]*)"/m },
]

export function readVersions(root) {
  return VERSION_FILES.map(({ path, pattern }) => {
    const match = readFileSync(resolve(root, path), 'utf8').match(pattern)
    if (!match) throw new Error(`${path} has no version field`)
    return { path, version: match[2] }
  })
}

export function writeVersions(root, version) {
  for (const { path, pattern } of VERSION_FILES) {
    const file = resolve(root, path)
    const text = readFileSync(file, 'utf8')
    if (!pattern.test(text)) throw new Error(`${path} has no version field`)
    writeFileSync(file, text.replace(pattern, `$1"${version}"`))
  }
}
