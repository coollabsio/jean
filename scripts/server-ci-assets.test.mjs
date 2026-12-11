import assert from 'node:assert/strict'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { mkdtempSync } from 'node:fs'
import test from 'node:test'

const read = path => readFileSync(path, 'utf8')

test('server release workflow builds Go binaries and publishes docker image', () => {
  const workflow = read('.github/workflows/server-release.yml')

  assert.doesNotMatch(workflow, /workflow_id: 'ci-build\.yml'/)
  assert.doesNotMatch(workflow, /\b(?:cargo|rust)/i)
  assert.match(workflow, /needs: metadata/)
  assert.match(workflow, /CGO_ENABLED: '0'/)
  assert.match(workflow, /go build -trimpath -ldflags "\$ldflags"/)
  assert.match(workflow, /\.\/cmd\/jean-server/)
  for (const target of [
    'linux/amd64',
    'linux/arm64',
    'darwin/amd64',
    'darwin/arm64',
    'windows/amd64',
    'windows/arm64',
  ]) {
    assert.ok(workflow.includes(target), target)
  }
  assert.match(workflow, /jean-server-linux-amd64-\$\{VERSION\}\.tar\.gz/)
  assert.match(workflow, /jean-server-linux-arm64-\$\{VERSION\}\.tar\.gz/)
  assert.match(workflow, /server-latest\.json/)
  assert.match(workflow, /docker\/build-push-action@v6/)
  assert.match(workflow, /ghcr\.io/)
})

test('server archives use the names install-jean-server.sh downloads', () => {
  const workflow = read('.github/workflows/server-release.yml')
  const installer = read('scripts/install-jean-server.sh')

  // The installer downloads jean-server-linux-<arch>-<version>.tar.gz and
  // finds jean-server-linux-<arch> inside, which embeds the frontend.
  assert.match(
    installer,
    /ASSET="jean-server-\$\{ASSET_ARCH\}-\$\{VERSION_NUM\}\.tar\.gz"/
  )
  assert.match(installer, /ASSET_ARCH="linux-\$\{ARCH\}"/)
  assert.match(workflow, /-o "bin\/jean-server-\$\{os\}-\$\{arch\}\$\{ext\}"/)
  assert.match(
    workflow,
    /tar -C "\$stage" -czf "artifacts\/\$\{asset\}-\$\{VERSION\}\.tar\.gz" "\$name"$/m
  )
  assert.doesNotMatch(workflow, /cp -R dist/)
})

test('native release workflow does not require a previous CI build', () => {
  const workflow = read('.github/workflows/release.yml')

  assert.doesNotMatch(workflow, /workflow_id: 'ci-build\.yml'/)
  assert.match(workflow, /needs: prepare-release/)
})

test('Dockerfile builds and runs jean-server headlessly as non-root user', () => {
  const dockerfile = read('Dockerfile.server')

  assert.match(dockerfile, /bun run build/)
  assert.match(dockerfile, /FROM golang:/)
  assert.match(dockerfile, /CGO_ENABLED=0 go build .*\.\/cmd\/jean-server/)
  assert.match(dockerfile, /jeanmcp\.BuildMode=prod/)
  // The binary embeds the frontend the first stage builds.
  assert.match(dockerfile, /COPY webdist\.go \.\//)
  assert.match(dockerfile, /COPY --from=frontend \/app\/dist \.\/dist/)
  assert.doesNotMatch(dockerfile, /JEAN_DIST_DIR/)
  assert.doesNotMatch(dockerfile, /\b(?:cargo|rust)/i)
  assert.match(dockerfile, /USER jean/)
  assert.match(dockerfile, /chown -R jean:jean \/home\/jean/)
  assert.match(dockerfile, /JEAN_HOST=0\.0\.0\.0/)
  assert.doesNotMatch(dockerfile, /webkit|gtk|appindicator|xvfb|xauth/i)
  assert.match(dockerfile, /jean-server-entrypoint/)
  assert.match(
    dockerfile,
    /ENTRYPOINT \["\/usr\/local\/bin\/jean-server-entrypoint"\]/
  )
})

/** Shared assertions: server images ship GitHub CLI from the official apt repo. */
function assertServerImageInstallsGh(dockerfile) {
  assert.match(
    dockerfile,
    /cli\.github\.com\/packages\/githubcli-archive-keyring\.gpg/
  )
  assert.match(dockerfile, /cli\.github\.com\/packages stable main/)
  assert.match(
    dockerfile,
    /apt-get update && apt-get install -y --no-install-recommends gh/
  )
  // Keep gh install in the same runtime package layer (no extra FROM/RUN stage).
  assert.match(
    dockerfile,
    /openssh-client[\s\S]*githubcli-archive-keyring[\s\S]*apt-get install -y --no-install-recommends gh[\s\S]*useradd/
  )
}

function assertServerImageIncludesUserLocalBin(dockerfile) {
  assert.match(
    dockerfile,
    /PATH="\/home\/jean\/\.local\/bin:\$\{PATH\}"/,
    'the running server must find CLIs installed in the jean user local bin directory'
  )
}

test('Dockerfile.server installs GitHub CLI for onboarding and PATH tools', () => {
  const dockerfile = read('Dockerfile.server')
  assertServerImageInstallsGh(dockerfile)
  assertServerImageIncludesUserLocalBin(dockerfile)
})

test('Dockerfile.server-runtime installs GitHub CLI for onboarding and PATH tools', () => {
  const dockerfile = read('Dockerfile.server-runtime')
  assertServerImageInstallsGh(dockerfile)
  assertServerImageIncludesUserLocalBin(dockerfile)
})

test('Dockerfile.server-runtime ships only the binary, which embeds the frontend', () => {
  const dockerfile = read('Dockerfile.server-runtime')
  assert.doesNotMatch(dockerfile, /COPY dist|JEAN_DIST_DIR/)
})

/** Shared assertions: all mutable state below the server user's home persists. */
function assertServerImagePersistsJeanHome(dockerfile) {
  assert.match(dockerfile, /VOLUME \["\/home\/jean"\]/)
  assert.doesNotMatch(
    dockerfile,
    /VOLUME \["\/home\/jean\/\.local\/share\/com\.jean\.desktop"\]/
  )
}

test('server images persist worktrees, credentials, and CLI state', () => {
  assertServerImagePersistsJeanHome(read('Dockerfile.server'))
  assertServerImagePersistsJeanHome(read('Dockerfile.server-runtime'))
})

test('headless Docker example mounts the complete Jean home directory', () => {
  const documentation = read('docs/headless-server.md')

  assert.match(documentation, /-v jean-home:\/home\/jean/)
  assert.match(documentation, /chown -R 1000:1000 \/home\/jean/)
  assert.doesNotMatch(
    documentation,
    /-v jean-data:\/home\/jean\/\.local\/share\/com\.jean\.desktop/
  )
})

test('Docker entrypoint bootstraps the packaged GitHub CLI as Jean-managed', () => {
  const entrypoint = read('scripts/docker-entrypoint.sh')

  assert.doesNotMatch(entrypoint, /Xvfb|DISPLAY|WAYLAND|sleep/i)
  assert.match(entrypoint, /\.local\/share\/com\.jean\.desktop/)
  assert.match(entrypoint, /managed_gh="\$data_dir\/gh-cli\/gh"/)
  assert.match(entrypoint, /command -v gh/)
  assert.match(entrypoint, /install -m 0755/)
  assert.match(entrypoint, /exec jean-server "\$@"/)
})

test('Docker entrypoint preserves an updated Jean-managed GitHub CLI', () => {
  const root = mkdtempSync(join(tmpdir(), 'jean-entrypoint-'))
  const binDir = join(root, 'bin')
  const dataDir = join(root, 'data')
  const managedDir = join(dataDir, 'gh-cli')
  mkdirSync(binDir, { recursive: true })
  mkdirSync(managedDir, { recursive: true })
  writeFileSync(join(binDir, 'gh'), '#!/bin/sh\necho image-gh\n', {
    mode: 0o755,
  })
  writeFileSync(join(binDir, 'jean-server'), '#!/bin/sh\nexit 0\n', {
    mode: 0o755,
  })
  const managedGh = join(managedDir, 'gh')
  writeFileSync(managedGh, '#!/bin/sh\necho updated-gh\n', { mode: 0o755 })

  execFileSync('sh', ['scripts/docker-entrypoint.sh'], {
    env: {
      ...process.env,
      HOME: root,
      JEAN_DATA_DIR: dataDir,
      PATH: `${binDir}:${process.env.PATH}`,
    },
  })

  assert.match(readFileSync(managedGh, 'utf8'), /updated-gh/)
})

test('Docker entrypoint seeds the packaged GitHub CLI in the managed location', () => {
  const root = mkdtempSync(join(tmpdir(), 'jean-entrypoint-'))
  const binDir = join(root, 'bin')
  const dataDir = join(root, 'data')
  mkdirSync(binDir, { recursive: true })
  writeFileSync(join(binDir, 'gh'), '#!/bin/sh\necho image-gh\n', {
    mode: 0o755,
  })
  writeFileSync(join(binDir, 'jean-server'), '#!/bin/sh\nexit 0\n', {
    mode: 0o755,
  })

  execFileSync('sh', ['scripts/docker-entrypoint.sh'], {
    env: {
      ...process.env,
      HOME: root,
      JEAN_DATA_DIR: dataDir,
      PATH: `${binDir}:${process.env.PATH}`,
    },
  })

  const managedGh = join(dataDir, 'gh-cli', 'gh')
  assert.equal(existsSync(managedGh), true)
  assert.match(readFileSync(managedGh, 'utf8'), /image-gh/)
})
