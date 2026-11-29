#!/usr/bin/env node
// Seed jean-server one with a git project, a base worktree session, and a
// user message so the simulator tour is not an empty welcome screen.
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const args = process.argv.slice(2)
function flag(name) {
  const index = args.indexOf(name)
  return index === -1 ? '' : (args[index + 1] ?? '')
}

const home = flag('--home')
const repo = flag('--repo')
const url = flag('--url')
const token = flag('--token')
if (!home || !repo || !url || !token) {
  console.error('usage: ios-seed-demo.mjs --home DIR --repo DIR --url URL --token TOKEN')
  process.exit(1)
}

function walk(dir, found) {
  let entries
  try {
    entries = readdirSync(dir)
  } catch {
    return
  }
  for (const name of entries) {
    const path = join(dir, name)
    let info
    try {
      info = statSync(path)
    } catch {
      continue
    }
    if (info.isDirectory()) walk(path, found)
    else if (name === 'metadata.json') found.push(path)
  }
}

async function invoke(ws, command, commandArgs) {
  const id = `seed-${command}-${Math.random().toString(16).slice(2)}`
  const payload = JSON.stringify({
    type: 'invoke',
    id,
    command,
    args: commandArgs ?? {},
  })
  const result = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      ws.removeEventListener('message', onMessage)
      reject(new Error(`${command} timed out`))
    }, 45000)
    const onMessage = event => {
      let message
      try {
        message = JSON.parse(event.data)
      } catch {
        return
      }
      if (message.id !== id) return
      clearTimeout(timer)
      ws.removeEventListener('message', onMessage)
      if (message.type === 'error') reject(new Error(message.error || command))
      else resolve(message.data)
    }
    ws.addEventListener('message', onMessage)
    ws.send(payload)
  })
  return result
}

const ws = new WebSocket(
  `${url.replace(/^http/, 'ws')}/ws?token=${encodeURIComponent(token)}`
)
await new Promise((resolve, reject) => {
  const timer = setTimeout(() => reject(new Error('websocket open timed out')), 15000)
  ws.addEventListener('open', () => {
    clearTimeout(timer)
    resolve()
  })
  ws.addEventListener('error', () => {
    clearTimeout(timer)
    reject(new Error('websocket failed'))
  })
})

let project
try {
  project = await invoke(ws, 'add_project', { path: repo })
} catch (error) {
  const message = error instanceof Error ? error.message : String(error)
  if (!message.includes('already exists')) throw error
  const projects = await invoke(ws, 'list_projects', {})
  project = Array.isArray(projects)
    ? projects.find(item => item?.path === repo || item?.name === 'demo-repo')
    : null
}
const projectId = project?.id
if (!projectId) throw new Error('add_project returned no id')
const worktrees = await invoke(ws, 'list_worktrees', { projectId })
const worktree = Array.isArray(worktrees)
  ? worktrees.find(item => item?.id && item?.path)
  : null
if (!worktree) throw new Error('project has no worktree')
const session = await invoke(ws, 'create_session', {
  worktreeId: worktree.id,
  worktreePath: worktree.path,
  name: 'Layout check',
})
const sessionId = session?.id
if (!sessionId) throw new Error('create_session returned no id')

const metadataFiles = []
walk(home, metadataFiles)
const metadataPath = metadataFiles.find(path => path.includes(sessionId))
if (!metadataPath) {
  throw new Error(`metadata.json for ${sessionId} was not under ${home}`)
}
const metadata = JSON.parse(readFileSync(metadataPath, 'utf8'))
const now = Math.floor(Date.now() / 1000)
metadata.runs = Array.isArray(metadata.runs) ? metadata.runs : []
metadata.runs.push(
  {
    run_id: 'ios-e2e-run',
    user_message_id: 'ios-e2e-user',
    user_message: 'How does the iOS header sit under the status bar?',
    started_at: now,
    ended_at: now,
    status: 'completed',
  },
  {
    run_id: 'ios-e2e-run-2',
    user_message_id: 'ios-e2e-user-2',
    user_message:
      'The buttons should be one 44pt row, with the page below that row.',
    started_at: now,
    ended_at: now,
    status: 'completed',
  }
)
writeFileSync(metadataPath, JSON.stringify(metadata))
ws.close()
console.log(`seeded project ${projectId} session ${sessionId}`)
