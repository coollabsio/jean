import { describe, expect, it } from 'vitest'
import {
  clearServerResourcePaths,
  decorateServerEvent,
  decorateServerResult,
  resolveServerCommand,
  registerServerResourcePath,
  routeServerCommand,
  stripServerScope,
} from './server-command-routing'

describe('server command routing', () => {
  it('routes path-only GitHub and Git commands to the owning server', () => {
    clearServerResourcePaths()
    registerServerResourcePath('remote', '/srv/jean')

    expect(
      resolveServerCommand({ projectPath: '/srv/jean', state: 'open' })
    ).toEqual({
      serverId: 'remote',
      args: { projectPath: '/srv/jean', state: 'open' },
    })
  })

  it('rejects an ambiguous path instead of using the wrong server', () => {
    clearServerResourcePaths()
    registerServerResourcePath('one', '/srv/jean')
    registerServerResourcePath('two', '/srv/jean')

    expect(() => resolveServerCommand({ repoPath: '/srv/jean' })).toThrow(
      'ambiguous'
    )
  })

  it('leaves a raw id unscoped when the command has no path', () => {
    clearServerResourcePaths()
    registerServerResourcePath('remote', '/srv/project')

    expect(resolveServerCommand({ sessionId: 'session-1' })).toBeNull()
    expect(resolveServerCommand({ worktreeId: 'local-worktree' })).toBeNull()
  })

  it('resolves a shared path to the local server from a raw worktree id', () => {
    clearServerResourcePaths()
    registerServerResourcePath('local', '/srv/project')
    registerServerResourcePath('remote', '/srv/project')

    const expected = {
      serverId: 'local',
      args: {
        worktreeId: 'local-worktree',
        worktreePath: '/srv/project',
        name: 'New session',
      },
    }
    // create_session sends the id and the path together. Either property order
    // has to select the local worktree instead of failing as ambiguous.
    expect(
      resolveServerCommand({
        worktreeId: 'local-worktree',
        worktreePath: '/srv/project',
        name: 'New session',
      })
    ).toEqual(expected)
    expect(
      resolveServerCommand({
        worktreePath: '/srv/project',
        name: 'New session',
        worktreeId: 'local-worktree',
      })
    ).toEqual(expected)
  })

  it('does not send a raw local id to the only registered remote path owner', () => {
    clearServerResourcePaths()
    registerServerResourcePath('remote', '/srv/project')

    expect(() =>
      resolveServerCommand({
        worktreePath: '/srv/project',
        worktreeId: 'local-worktree',
      })
    ).toThrow('another Jean server')
  })

  it('lets a scoped id select its server when the path is shared', () => {
    clearServerResourcePaths()
    registerServerResourcePath('server-a', '/srv/project')
    registerServerResourcePath('server-b', '/srv/project')

    const expected = {
      serverId: 'server-b',
      args: { worktreeId: 'worktree-1', worktreePath: '/srv/project' },
    }
    expect(
      resolveServerCommand({
        worktreePath: '/srv/project',
        worktreeId: 'server-b:worktree-1',
      })
    ).toEqual(expected)
    expect(
      resolveServerCommand({
        worktreeId: 'server-b:worktree-1',
        worktreePath: '/srv/project',
      })
    ).toEqual(expected)
    expect(
      resolveServerCommand({
        payload: { worktreePath: '/srv/project' },
        worktreeId: 'server-b:worktree-1',
      })
    ).toEqual({
      serverId: 'server-b',
      args: {
        payload: { worktreePath: '/srv/project' },
        worktreeId: 'worktree-1',
      },
    })
  })

  it('keeps an explicit server when its ids were already stripped', () => {
    clearServerResourcePaths()
    registerServerResourcePath('local', '/srv/project')
    registerServerResourcePath('server-a', '/srv/project')
    registerServerResourcePath('server-b', '/srv/project')

    expect(
      resolveServerCommand(
        {
          worktreePath: '/srv/project',
          worktreeId: 'worktree-1',
          sessionId: 'server-b:session-1',
        },
        { explicitServerId: 'server-b' }
      )
    ).toEqual({
      serverId: 'server-b',
      args: {
        worktreePath: '/srv/project',
        worktreeId: 'worktree-1',
        sessionId: 'session-1',
      },
    })
    expect(
      stripServerScope('server-b', {
        worktreePath: '/srv/project',
        worktreeId: 'worktree-1',
        sessionId: 'server-b:session-1',
      })
    ).toEqual({
      worktreePath: '/srv/project',
      worktreeId: 'worktree-1',
      sessionId: 'session-1',
    })
  })

  it('rejects ids that name two servers even when a path matches one of them', () => {
    clearServerResourcePaths()
    registerServerResourcePath('remote', '/srv/project')

    expect(() =>
      resolveServerCommand({
        worktreePath: '/srv/project',
        worktreeId: 'local-worktree',
        sessionId: 'remote:session-1',
      })
    ).toThrow('several Jean servers')
  })

  it('lets one unique path disambiguate another shared path', () => {
    clearServerResourcePaths()
    registerServerResourcePath('server-a', '/srv/project')
    registerServerResourcePath('server-b', '/srv/project')
    registerServerResourcePath('server-b', '/srv/project/feature')

    expect(
      resolveServerCommand({
        repoPath: '/srv/project',
        worktreePath: '/srv/project/feature',
      })
    ).toEqual({
      serverId: 'server-b',
      args: {
        repoPath: '/srv/project',
        worktreePath: '/srv/project/feature',
      },
    })
  })

  it('adds server ownership to resource ids in events', () => {
    expect(
      decorateServerEvent('remote', {
        worktree_id: 'wt-1',
        sessionId: 'session-1',
        output: 'unchanged',
      })
    ).toEqual({
      worktree_id: 'remote:wt-1',
      sessionId: 'remote:session-1',
      output: 'unchanged',
    })
  })

  it('decorates worktree lifecycle events with their remote owner', () => {
    expect(
      decorateServerEvent(
        'remote',
        {
          worktree: {
            id: 'wt-1',
            project_id: 'project-1',
            path: '/srv/project/wt-1',
          },
          autoOpenInJean: false,
        },
        'worktree:created'
      )
    ).toEqual({
      worktree: {
        id: 'remote:wt-1',
        project_id: 'remote:project-1',
        path: '/srv/project/wt-1',
        serverId: 'remote',
        resourceId: 'wt-1',
      },
      autoOpenInJean: false,
    })

    expect(
      decorateServerEvent(
        'remote',
        { id: 'wt-1', project_id: 'project-1' },
        'worktree:setup_complete'
      )
    ).toEqual({ id: 'remote:wt-1', project_id: 'remote:project-1' })
  })

  it('routes terminal commands and gives remote terminal events the same id', () => {
    expect(
      resolveServerCommand({ terminalId: 'remote%3Adev:terminal%2F1' })
    ).toEqual({
      serverId: 'remote:dev',
      args: { terminalId: 'terminal/1' },
    })
    expect(
      decorateServerEvent('remote:dev', { terminal_id: 'terminal/1' })
    ).toEqual({ terminal_id: 'remote%3Adev:terminal%2F1' })
  })

  it('extracts one server and restores backend resource ids', () => {
    expect(
      resolveServerCommand({
        projectId: 'remote%3Aone:project%2F1',
        worktreeId: 'remote%3Aone:worktree%2F1',
        name: 'keep:literal',
      })
    ).toEqual({
      serverId: 'remote:one',
      args: {
        projectId: 'project/1',
        worktreeId: 'worktree/1',
        name: 'keep:literal',
      },
    })
  })

  it('rejects mixed server resource arguments', () => {
    expect(() =>
      resolveServerCommand({
        projectId: 'one:p1',
        worktreeId: 'two:w1',
      })
    ).toThrow('several Jean servers')
  })

  it('routes and strips every item id in remote reorder commands', () => {
    expect(
      resolveServerCommand({
        itemIds: ['remote:one', 'remote:two'],
        parentId: 'remote:folder',
      })
    ).toEqual({
      serverId: 'remote',
      args: {
        itemIds: ['one', 'two'],
        parentId: 'folder',
      },
    })
  })

  it('routes remote folder commands and strips the folder id', () => {
    expect(
      resolveServerCommand({ folderId: 'remote:folder', name: 'Renamed' })
    ).toEqual({
      serverId: 'remote',
      args: { folderId: 'folder', name: 'Renamed' },
    })
  })

  it('decorates a renamed remote folder', () => {
    expect(
      decorateServerResult('remote', 'rename_folder', { id: 'folder' })
    ).toMatchObject({ id: 'remote:folder', serverId: 'remote' })
  })

  it('scopes remote unread session lists like full session lists', () => {
    for (const command of ['list_all_sessions', 'list_unread_sessions']) {
      expect(
        decorateServerResult('r1', command, {
          entries: [
            {
              project_id: 'p1',
              worktree_id: 'w1',
              sessions: [{ id: 's1', worktree_id: 'w1' }],
            },
          ],
        })
      ).toMatchObject({
        entries: [
          {
            project_id: 'r1:p1',
            worktree_id: 'r1:w1',
            sessions: [{ id: 'r1:s1', worktree_id: 'r1:w1' }],
          },
        ],
      })
    }
  })

  it('routes and scopes the worktrees of remote sub-sessions', () => {
    const command = 'list_sub_session_worktrees'
    expect(routeServerCommand(command, { sessionId: 'r1:lead' })).toEqual([
      { serverId: 'r1', args: { sessionId: 'lead' } },
    ])
    expect(
      decorateServerResult('r1', command, [{ id: 'w1', project_id: 'p1' }])
    ).toEqual([
      {
        id: 'r1:w1',
        project_id: 'r1:p1',
        serverId: 'r1',
        resourceId: 'w1',
      },
    ])
  })

  it('scopes remote message search hits', () => {
    expect(
      decorateServerResult('r1', 'search_session_messages', {
        hits: [{ session_id: 's1', project_id: 'p1', worktree_id: 'w1' }],
        truncated: false,
      })
    ).toEqual({
      hits: [
        { session_id: 'r1:s1', project_id: 'r1:p1', worktree_id: 'r1:w1' },
      ],
      truncated: false,
    })
  })

  it('decorates a moved remote project', () => {
    expect(
      decorateServerResult('remote', 'move_item', {
        id: 'project',
        parent_id: 'folder',
      })
    ).toMatchObject({
      id: 'remote:project',
      parent_id: 'remote:folder',
      serverId: 'remote',
      resourceId: 'project',
    })
  })

  it('does not route resource ids stored inside UI state', () => {
    expect(
      resolveServerCommand({
        uiState: {
          active_project_id: 'one:p1',
          active_worktree_id: 'one:w1',
          last_opened_per_project: {
            'two:p2': { worktree_id: 'two:w2', session_id: 'two:s2' },
          },
        },
      })
    ).toBeNull()
  })

  it('decorates project and worktree response identities', () => {
    expect(
      decorateServerResult('r1', 'bootstrap_project', {
        worktrees: [{ id: 'w1', project_id: 'p1', name: 'Worktree' }],
        sessionsByWorktree: { w1: { sessions: [{ id: 's1' }] } },
        runStates: [{ sessionId: 's1', worktreeId: 'w1', status: 'running' }],
      })
    ).toEqual({
      worktrees: [
        {
          id: 'r1:w1',
          project_id: 'r1:p1',
          name: 'Worktree',
          serverId: 'r1',
          resourceId: 'w1',
        },
      ],
      sessionsByWorktree: {
        'r1:w1': {
          sessions: [{ id: 'r1:s1', serverId: 'r1', resourceId: 's1' }],
        },
      },
      runStates: [
        { sessionId: 'r1:s1', worktreeId: 'r1:w1', status: 'running' },
      ],
    })
  })

  it('scopes run-state snapshot identities', () => {
    expect(
      decorateServerResult('r1', 'get_run_states', [
        { sessionId: 's1', worktreeId: 'w1', status: 'idle', statusVersion: 2 },
      ])
    ).toEqual([
      {
        sessionId: 'r1:s1',
        worktreeId: 'r1:w1',
        status: 'idle',
        statusVersion: 2,
      },
    ])
  })

  it('decorates session mutation responses and their owner references', () => {
    expect(
      decorateServerResult('r1', 'create_session', {
        id: 's1',
        worktree_id: 'w1',
        parent_session_id: 's0',
      })
    ).toEqual({
      id: 'r1:s1',
      worktree_id: 'r1:w1',
      parent_session_id: 'r1:s0',
      serverId: 'r1',
      resourceId: 's1',
    })
  })

  it('scopes the delegating session of a loaded session', () => {
    expect(
      decorateServerResult('r1', 'get_session', {
        id: 's1',
        delegated_by: {
          origin_session_id: 's0',
          origin_worktree_id: 'w0',
          origin_name: 'Planner',
        },
      })
    ).toEqual({
      id: 'r1:s1',
      delegated_by: {
        origin_session_id: 'r1:s0',
        origin_worktree_id: 'r1:w0',
        origin_name: 'Planner',
      },
      serverId: 'r1',
      resourceId: 's1',
    })
  })

  it('scopes every created worktree like its lifecycle events', () => {
    const event = decorateServerEvent(
      'r1',
      { id: 'w1', project_id: 'p1', path: '/repo/next' },
      'worktree:creating'
    ) as { id: string }
    for (const command of [
      'create_worktree',
      'create_worktree_from_existing_branch',
      'checkout_pr',
      'import_worktree',
    ]) {
      expect(
        decorateServerResult('r1', command, {
          id: 'w1',
          project_id: 'p1',
          path: '/repo/next',
        })
      ).toMatchObject({ id: event.id, project_id: 'r1:p1' })
    }
  })

  it('decorates the worktree and session of a forked session', () => {
    expect(
      decorateServerResult('r1', 'fork_session_to_worktree', {
        worktree: { id: 'w1', project_id: 'p1' },
        session: { id: 's1', worktree_id: 'w1' },
      })
    ).toMatchObject({
      worktree: { id: 'r1:w1', project_id: 'r1:p1' },
      session: { id: 'r1:s1', worktree_id: 'r1:w1' },
    })
  })

  it('scopes the next active session id returned by close', () => {
    expect(decorateServerResult('r1', 'close_session', 's2')).toBe('r1:s2')
    expect(decorateServerResult('r1', 'close_session', null)).toBeNull()
  })

  it('decorates background investigation session and worktree identities', () => {
    expect(
      decorateServerResult('r1', 'start_background_investigation', {
        sessionId: 's1',
        worktreeId: 'w1',
        status: 'investigation_started',
      })
    ).toEqual({
      sessionId: 'r1:s1',
      worktreeId: 'r1:w1',
      status: 'investigation_started',
    })
  })

  it('scopes the worktree ids started by a prompt on models', () => {
    expect(
      decorateServerResult('r1', 'start_prompt_on_models', {
        worktreeIds: ['w1', 'w2'],
      })
    ).toEqual({ worktreeIds: ['r1:w1', 'r1:w2'] })
  })

  it('strips the scope from ids owned by the target server', () => {
    expect(
      stripServerScope('remote-1', {
        path: '/srv/qrcode',
        parentId: 'remote-1:folder-7',
      })
    ).toEqual({ path: '/srv/qrcode', parentId: 'folder-7' })
  })

  it('keeps ids owned by another server scoped', () => {
    expect(
      stripServerScope('remote-1', { parentId: 'remote-2:folder-7' })
    ).toEqual({ parentId: 'remote-2:folder-7' })
  })

  it('leaves raw ids and missing arguments alone', () => {
    expect(stripServerScope('remote-1', { parentId: 'folder-7' })).toEqual({
      parentId: 'folder-7',
    })
    expect(stripServerScope('remote-1')).toBeUndefined()
  })

  it('splits a mixed-server polling batch into one call per owning server', () => {
    clearServerResourcePaths()

    expect(
      routeServerCommand('set_all_worktrees_for_polling', {
        worktrees: [
          { worktreeId: 'w-local', worktreePath: '/home/me/w' },
          { worktreeId: 'remote-1:w-remote', worktreePath: '/srv/w' },
          { worktreeId: 'w-local-2', worktreePath: '/home/me/w2' },
        ],
      })
    ).toEqual([
      {
        serverId: 'local',
        args: {
          worktrees: [
            { worktreeId: 'w-local', worktreePath: '/home/me/w' },
            { worktreeId: 'w-local-2', worktreePath: '/home/me/w2' },
          ],
        },
      },
      {
        serverId: 'remote-1',
        args: {
          worktrees: [{ worktreeId: 'w-remote', worktreePath: '/srv/w' }],
        },
      },
    ])
  })

  it('splits a project reorder across servers and keeps raw ids on the active transport', () => {
    expect(
      routeServerCommand('reorder_projects', {
        projectIds: ['remote-1:p2', 'p1', 'remote-1:p3'],
      })
    ).toEqual([
      { serverId: 'remote-1', args: { projectIds: ['p2', 'p3'] } },
      { serverId: null, args: { projectIds: ['p1'] } },
    ])
    expect(
      routeServerCommand('reorder_projects', {
        projectIds: ['remote-1:p2', 'remote-1:p3'],
      })
    ).toEqual([{ serverId: 'remote-1', args: { projectIds: ['p2', 'p3'] } }])
  })

  it('routes a session reference to the server that owns both sessions', () => {
    expect(
      routeServerCommand('attach_session_reference', {
        targetSessionId: 'remote-1:target',
        sourceSessionId: 'remote-1:source',
      })
    ).toEqual([
      {
        serverId: 'remote-1',
        args: { targetSessionId: 'target', sourceSessionId: 'source' },
      },
    ])
  })

  it('routes a session reference by its local target, not its remote source', () => {
    expect(
      routeServerCommand('attach_session_reference', {
        targetSessionId: 'target',
        sourceSessionId: 'remote-1:source',
      })
    ).toEqual([
      {
        serverId: null,
        args: { targetSessionId: 'target', sourceSessionId: 'remote-1:source' },
      },
    ])
  })

  it('routes a session reference to its remote target with a local source', () => {
    expect(
      routeServerCommand('attach_session_reference', {
        targetSessionId: 'remote-1:target',
        sourceSessionId: 'source',
      })
    ).toEqual([
      {
        serverId: 'remote-1',
        args: { targetSessionId: 'target', sourceSessionId: 'source' },
      },
    ])
    expect(
      routeServerCommand('attach_session_reference', {
        targetSessionId: 'remote-1:target',
        sourceSessionId: 'remote-2:source',
      })
    ).toEqual([
      {
        serverId: 'remote-1',
        args: { targetSessionId: 'target', sourceSessionId: 'remote-2:source' },
      },
    ])
  })

  it('names the fix when a path command has no owner', () => {
    expect(() =>
      routeServerCommand('read_file_content', { path: '/srv/a.ts' })
    ).toThrow(
      'read_file_content cannot tell which Jean server owns its arguments. Send sessionId or worktreeId or projectId with it, or call invokeForServer.'
    )
    expect(
      routeServerCommand('read_file_content', { path: '/srv/a.ts' }, true)
    ).toEqual([{ serverId: null, args: { path: '/srv/a.ts' } }])
  })
})
