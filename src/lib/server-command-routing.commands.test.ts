import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import {
  COMMAND_OWNERS,
  PATH_ARGUMENT_KEYS,
  ROUTED_ARGUMENT_KEYS,
} from './server-command-routing'

interface CommandSpec {
  /** Desktop-only: never sent to a Jean server. */
  local?: boolean
  /** JSON keys of the typed argument struct; null for a raw handler. */
  args: string[] | null
}

/**
 * Every command the desktop binary links. Written by
 * `go test ./cmd/jean/ -run TestCommandsFixtureIsCurrent -update`; that Go
 * test fails while the file is stale.
 */
const COMMANDS: Record<string, CommandSpec> = JSON.parse(
  readFileSync(`${process.cwd()}/cmd/jean/testdata/commands.json`, 'utf8')
)

/**
 * Commands that read an owner-looking key yet belong to the active transport.
 * Each needs a reason: anything else must name its owner in COMMAND_OWNERS.
 */
const ACTIVE_SERVER_COMMANDS: Record<string, string> = {
  load_ui_state: 'clientId names this desktop client, not a server resource',
  save_ui_state: 'clientId names this desktop client, not a server resource',
  init_git_in_folder:
    'GitInitModal runs its whole add-project flow on the active server',
  resolve_claude_command: 'resolves a CLI binary path on the active server',
  open_file_in_default_app: 'desktop-only: opens a file on this machine',
  register_push_device:
    'installationId names this phone; sent to each server with invokeOnServer',
  unregister_push_device:
    'installationId names this phone; sent to each server with invokeOnServer',
  set_push_presence:
    'installationId names this phone; sent to each server with invokeOnServer',
}

/**
 * Raw `core.Register` handlers read their arguments by hand, so the fixture
 * cannot list their keys. These read owner-looking keys.
 */
const RAW_HANDLER_OWNER_KEYS: Record<string, readonly string[]> = {
  load_ui_state: ['clientId'],
  save_ui_state: ['clientId'],
  set_recent_session_pinned: ['sessionId'],
  set_active_worktree_for_polling: ['worktreeId', 'worktreePath'],
  clear_auto_fix_failures: ['projectId'],
  get_auto_fix_status: ['projectId'],
  preview_auto_fix_issues: ['projectId'],
  request_auto_fix_scan: ['projectId'],
  start_parallel_tasks: ['sessionId'],
}

/** Raw `core.Register` handlers that read no owner-looking key. */
const RAW_HANDLERS_WITHOUT_OWNER_KEYS = new Set([
  'check_antigravity_cli_auth',
  'check_antigravity_cli_installed',
  'check_antigravity_cli_version_exists',
  'check_claude_cli_version_exists',
  'check_coderabbit_cli_auth',
  'check_coderabbit_cli_installed',
  'check_coderabbit_cli_version_exists',
  'check_codex_cli_version_exists',
  'check_commandcode_cli_auth',
  'check_commandcode_cli_installed',
  'check_commandcode_cli_version_exists',
  'check_devin_cli_auth',
  'check_devin_cli_installed',
  'check_devin_cli_version_exists',
  'check_grok_cli_auth',
  'check_grok_cli_installed',
  'check_grok_cli_version_exists',
  'check_kimi_cli_auth',
  'check_kimi_cli_installed',
  'check_kimi_cli_version_exists',
  'check_kiro_cli_auth',
  'check_kiro_cli_installed',
  'check_kiro_cli_version_exists',
  'check_muse_cli_auth',
  'check_muse_cli_installed',
  'check_opinionated_plugin_status',
  'check_pi_cli_auth',
  'check_pi_cli_installed',
  'check_pi_cli_version_exists',
  'delete_pi_provider',
  'detect_antigravity_in_path',
  'detect_coderabbit_in_path',
  'detect_commandcode_in_path',
  'detect_devin_in_path',
  'detect_grok_in_path',
  'detect_kimi_in_path',
  'detect_kiro_in_path',
  'detect_muse_in_path',
  'detect_pi_in_path',
  'get_antigravity_install_command',
  'get_available_antigravity_versions',
  'get_available_coderabbit_versions',
  'get_available_commandcode_versions',
  'get_available_devin_versions',
  'get_available_grok_versions',
  'get_available_kimi_versions',
  'get_available_kiro_versions',
  'get_available_pi_versions',
  'get_commandcode_install_command',
  'get_devin_cli_binary_path',
  'get_devin_install_command',
  'get_grok_install_command',
  'get_grok_usage',
  'get_kimi_install_command',
  'get_kiro_cli_binary_path',
  'get_kiro_install_command',
  'get_muse_install_command',
  'get_native_client_id',
  'get_pinned_recent_session_ids',
  'get_server_capabilities',
  'get_server_platform',
  'get_server_preferences',
  'install_antigravity_cli',
  'install_claude_cli',
  'install_coderabbit_cli',
  'install_codex_cli',
  'install_commandcode_cli',
  'install_devin_cli',
  'install_kiro_cli',
  'install_muse_cli',
  'install_opinionated_plugin',
  'install_pi_cli',
  'list_antigravity_models',
  'list_commandcode_models',
  'list_devin_models',
  'list_grok_models',
  'list_kimi_models',
  'list_kiro_agents',
  'list_kiro_models',
  'list_muse_models',
  'list_pi_models',
  'load_preferences',
  'login_antigravity_cli_device',
  'login_grok_cli_device',
  'login_kimi_cli_device',
  'patch_preferences',
  'run_cli_path_update',
  'save_preferences',
  'set_all_worktrees_for_polling',
  'set_app_focus_state',
  'set_pr_worktrees_for_polling',
  'trigger_immediate_git_poll',
  'trigger_immediate_remote_poll',
  'uninstall_antigravity_cli',
  'uninstall_coderabbit_cli',
  'uninstall_commandcode_cli',
  'uninstall_devin_cli',
  'uninstall_grok_cli',
  'uninstall_kimi_cli',
  'uninstall_kiro_cli',
  'uninstall_muse_cli',
  'uninstall_opinionated_plugin',
  'uninstall_pi_cli',
  'update_antigravity_cli',
  'update_coderabbit_cli',
  'update_commandcode_cli',
  'update_devin_cli',
  'update_grok_cli',
  'update_kimi_cli',
  'update_kiro_cli',
  'update_muse_cli',
  'update_server_preferences',
  'upsert_pi_provider',
])

const OWNER_LOOKING_KEY = /(path|Path|_id|Id|Ids|_ids)$/

/**
 * Argument keys of each command that can reach a Jean server, with raw
 * handlers filled in from the tables.
 */
function serverCommandKeys(): Map<string, readonly string[]> {
  return new Map(
    Object.entries(COMMANDS)
      .filter(([, spec]) => !spec.local)
      .map(([command, spec]) => [
        command,
        spec.args ?? RAW_HANDLER_OWNER_KEYS[command] ?? [],
      ])
  )
}

/**
 * A command is routed when the transport can find its owner: a routed id or
 * registered path in its arguments, or a COMMAND_OWNERS entry. Other owner-
 * looking keys (messageId, rpcId, checkpointId) are then scoped under that
 * routed resource.
 */
function unroutedCommands(): string[] {
  return [...serverCommandKeys()].flatMap(([command, keys]) => {
    const routedByKey = keys.some(
      key => ROUTED_ARGUMENT_KEYS.has(key) || PATH_ARGUMENT_KEYS.has(key)
    )
    const ownerLooking = keys.filter(key => OWNER_LOOKING_KEY.test(key))
    if (routedByKey || ownerLooking.length === 0) return []
    if (command in COMMAND_OWNERS || command in ACTIVE_SERVER_COMMANDS) {
      return []
    }
    return [`${command} (reads ${ownerLooking.join(', ')})`]
  })
}

describe('server command ownership', () => {
  it('reads the Go command fixture', () => {
    expect(Object.keys(COMMANDS).length).toBeGreaterThan(400)
    expect(COMMANDS.read_pasted_text?.args).toContain('path')
    expect(COMMANDS.attach_session_reference?.args).toContain('targetSessionId')
    expect(COMMANDS.dialog_open?.local).toBe(true)
  })

  it('lists every raw handler exactly once', () => {
    const raw = Object.keys(COMMANDS).filter(
      command => COMMANDS[command]?.args === null
    )
    const listed = [
      ...Object.keys(RAW_HANDLER_OWNER_KEYS),
      ...RAW_HANDLERS_WITHOUT_OWNER_KEYS,
    ]
    expect(
      raw.filter(command => !listed.includes(command)),
      [
        'These commands are registered with core.Register, so their argument',
        'keys are unknown. Register them with core.Command or',
        'core.CommandRequired, or list them in RAW_HANDLER_OWNER_KEYS (with',
        'the ids and paths they read) or RAW_HANDLERS_WITHOUT_OWNER_KEYS.',
      ].join(' ')
    ).toEqual([])
    expect(listed.filter(command => COMMANDS[command]?.args !== null)).toEqual(
      []
    )
  })

  it('routes every command that addresses a server-owned resource', () => {
    expect(
      unroutedCommands(),
      [
        'These commands read a path or id whose owning Jean server the',
        'transport cannot see, so native multi-server clients send them to the',
        'wrong server. Add each to COMMAND_OWNERS in',
        'src/lib/server-command-routing.ts (owner: the id keys callers must',
        'send, or fanOut: the mixed-server array key). Add it to',
        'ACTIVE_SERVER_COMMANDS in this file only when it has no owner.',
      ].join(' ')
    ).toEqual([])
  })

  it('keeps table entries pointed at real commands and arguments', () => {
    const stale = [
      ...Object.keys(COMMAND_OWNERS),
      ...Object.keys(ACTIVE_SERVER_COMMANDS),
    ].filter(command => !(command in COMMANDS))
    expect(stale).toEqual([])

    const missingArgs = Object.entries(COMMAND_OWNERS).flatMap(
      ([command, spec]) => {
        const args = COMMANDS[command]?.args
        if (!args) return []
        const named =
          'fanOut' in spec
            ? [spec.fanOut]
            : 'routeBy' in spec
              ? spec.routeBy
              : []
        return named
          .filter(key => !args.includes(key))
          .map(key => `${command}.${key}`)
      }
    )
    expect(missingArgs).toEqual([])
  })
})
