import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import path from 'path'
import { execSync } from 'child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'fs'

function gitSha(): string {
  try {
    return execSync('git rev-parse --short=12 HEAD', {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
  } catch {
    return 'unknown'
  }
}

function packageVersion(): string {
  try {
    const pkg = JSON.parse(readFileSync('package.json', 'utf8')) as {
      version?: string
    }
    return pkg.version ?? '0.0.0'
  } catch {
    return '0.0.0'
  }
}

const appVersion = packageVersion()
const buildGitSha = gitSha()
const builtAt = new Date().toISOString()
const webBuildInfo = {
  webBuildId:
    process.env.JEAN_WEB_BUILD_ID ?? `${appVersion}-${buildGitSha}-${builtAt}`,
  appVersion,
  gitSha: buildGitSha,
  builtAt,
}

function jeanWebBuildInfoPlugin(): Plugin {
  return {
    name: 'jean-web-build-info',
    writeBundle(options) {
      const outDir = path.resolve(String(options.dir ?? 'dist'))
      mkdirSync(outDir, { recursive: true })
      writeFileSync(
        path.join(outDir, 'jean-build.json'),
        `${JSON.stringify(webBuildInfo, null, 2)}\n`
      )
    },
  }
}

// Icons used only by lazy code would each get a tiny shared chunk, and a lazy
// view would wait for dozens of requests (about 40% of its chunks). These
// icons go into one lazy "icons" chunk. Icons the boot code imports stay in
// the entry. The icon barrels re-export every icon, so the boot icons are
// found by the names that boot modules import from them.
const ICON_BARREL = /[\\/]src[\\/]components[\\/]icons[\\/]reicon\.ts$/
const REICON_INDEX = /[\\/]node_modules[\\/]reicon-react[\\/]index\.js$/
const REICON_ICON = /[\\/]node_modules[\\/]reicon-react[\\/]icons[\\/]([^\\/]+)\.js$/
const APP_ICON = /[\\/]src[\\/]components[\\/]icons[\\/]([^\\/]+)\.tsx$/

function isIconModule(id: string): boolean {
  return REICON_ICON.test(id) || APP_ICON.test(id)
}

interface AstNode {
  type: string
  source?: { value: unknown } | null
  specifiers?: {
    type: string
    imported?: { name?: string; value?: string }
    local?: { name?: string; value?: string }
    exported?: { name?: string; value?: string }
  }[]
}
interface ModuleGraph {
  getModuleIds: () => IterableIterator<string>
  getModuleInfo: (id: string) => {
    isEntry: boolean
    moduleSideEffects: boolean | 'no-treeshake'
    importedIds: readonly string[]
    ast: { body: AstNode[] } | null
  } | null
}

const nameOf = (n?: { name?: string; value?: string }) => n?.name ?? n?.value

let bootIcons: Set<string> | undefined
function isBootIcon(id: string, graph: ModuleGraph): boolean {
  bootIcons ??= findBootIcons(graph)
  return bootIcons.has(id)
}

function findBootIcons(graph: ModuleGraph): Set<string> {
  const ids = Array.from(graph.getModuleIds())
  const byFile = new Map<string, string>()
  for (const id of ids) {
    const m = REICON_ICON.exec(id)
    if (m) byFile.set(`reicon:${m[1]}`, id)
    const a = APP_ICON.exec(id)
    if (a) byFile.set(`app:${a[1]}`, id)
  }
  // Barrel export name -> icon module.
  const barrel = new Map<string, string>()
  const barrelId = ids.find(id => ICON_BARREL.test(id))
  for (const node of (barrelId && graph.getModuleInfo(barrelId)?.ast?.body) ||
    []) {
    if (node.type !== 'ExportNamedDeclaration' || !node.source) continue
    const source = String(node.source.value)
    for (const spec of node.specifiers ?? []) {
      const local = nameOf(spec.local)
      const exported = nameOf(spec.exported)
      if (!local || !exported) continue
      const file =
        source === 'reicon-react'
          ? byFile.get(`reicon:${local}`)
          : byFile.get(`app:${source.replace(/^\.\//, '')}`)
      if (file) barrel.set(exported, file)
    }
  }
  // Walk the static imports from the entries, not through the barrels, and
  // keep the icons the walked modules import by name.
  const icons = new Set<string>()
  const seen = new Set<string>()
  const queue = ids.filter(id => graph.getModuleInfo(id)?.isEntry)
  for (const id of queue) {
    if (seen.has(id)) continue
    seen.add(id)
    const info = graph.getModuleInfo(id)
    if (!info) continue
    if (ICON_BARREL.test(id) || REICON_INDEX.test(id)) {
      // Boot runs the barrel's imports that have side effects (the app's own
      // icon components) even when it uses none of their names.
      queue.push(
        ...info.importedIds.filter(
          i => graph.getModuleInfo(i)?.moduleSideEffects !== false
        )
      )
      continue
    }
    if (isIconModule(id)) icons.add(id)
    queue.push(...info.importedIds)
    for (const node of info.ast?.body ?? []) {
      const source = node.source ? String(node.source.value) : ''
      const fromBarrel = /(^|\/)reicon$/.test(source)
      if (!fromBarrel && source !== 'reicon-react') continue
      for (const spec of node.specifiers ?? []) {
        const name = nameOf(spec.imported ?? spec.local)
        if (!name) continue
        const file = fromBarrel
          ? barrel.get(name)
          : byFile.get(`reicon:${name}`)
        if (file) queue.push(file)
      }
    }
  }
  return icons
}

// Warns when the lazy icons chunk is loaded at boot: an icon import that
// findBootIcons does not see. The app still works; boot just loads more.
function iconsChunkCheckPlugin(): Plugin {
  return {
    name: 'jean-icons-chunk-check',
    generateBundle(_options, bundle) {
      const entry = Object.values(bundle).find(
        c => c.type === 'chunk' && c.isEntry
      )
      if (!entry || entry.type !== 'chunk') return
      const seen = new Set<string>()
      const queue = [entry.fileName]
      for (const file of queue) {
        if (seen.has(file)) continue
        seen.add(file)
        const chunk = bundle[file]
        if (chunk?.type !== 'chunk') continue
        if (chunk.name === 'icons') {
          this.warn(
            'The lazy "icons" chunk is loaded at boot. Check findBootIcons in vite.config.ts.'
          )
          return
        }
        queue.push(...chunk.imports)
      }
    },
  }
}

// https://vitejs.dev/config/
export default defineConfig(async () => ({
  plugins: [
    react(),
    tailwindcss(),
    jeanWebBuildInfoPlugin(),
    iconsChunkCheckPlugin(),
  ],
  define: {
    __JEAN_WEB_BUILD_INFO__: JSON.stringify(webBuildInfo),
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    chunkSizeWarningLimit: 600, // Prevent warnings for template's bundled components
    rollupOptions: {
      output: {
        manualChunks(id, graph) {
          // Vite's preload helper is shared by every lazy import. Pin it to the
          // boot-time React chunk so Rollup doesn't hoist it into a lazy chunk
          // (e.g. terminal) and force the entry to preload that chunk.
          if (id.includes('vite/preload-helper')) return 'react'
          // Every icon calls createIcon, boot icons too. Pin it to a boot chunk,
          // or Rollup moves it into the icons chunk and the entry loads that.
          if (/[\\/]reicon-react[\\/]createIcon\.js$/.test(id)) return 'react'
          if (isIconModule(id) && !isBootIcon(id, graph)) return 'icons'
          if (!id.includes('node_modules')) return undefined

          if (id.includes('@xterm') || id.includes('ghostty-web')) {
            return 'terminal'
          }
          // Keep React in its own vendor chunk; otherwise Rollup folds it into
          // the first manual chunk that uses it (markdown) and the entry has
          // to preload markdown just to get React.
          if (/[\\/]node_modules[\\/](react|react-dom|scheduler)[\\/]/.test(id)) {
            return 'react'
          }
          if (
            id.includes('react-markdown') ||
            id.includes('rehype-raw') ||
            id.includes('remark-gfm') ||
            id.includes('remend')
          ) {
            return 'markdown'
          }
          // Pierre edit mode is only needed when a code editor / editable diff opens.
          if (
            id.includes('@pierre/diffs/edit') ||
            id.includes('@pierre/diffs/dist/edit') ||
            id.includes('@pierre/diffs/dist/editor')
          ) {
            return 'pierre-edit'
          }
          return undefined
        },
      },
    },
  },
  // Keep `mygo dev` output (Go build errors) visible.
  clearScreen: false,
  // mygo.json's devUrl expects this port; fail instead of moving.
  server: {
    port: 1420,
    strictPort: true,
  },
}))
