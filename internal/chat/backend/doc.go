// Package backend is the contract between the chat orchestrator and the chat
// backends. Both sides build against this package only, so the wave 3b
// workers compile on their own.
//
// # What is here
//
//   - Backend, the per-turn interface every backend implements, and the
//     capabilities some backends add: OneShotter, NamingOneShotter, Steerer,
//     Resumer, DefaultModelResolver, CodexApprovalResponder, PermissionAsker.
//   - The registry: Register from a backend's init(), Lookup and Capability
//     from the orchestrator. An unregistered backend is an *UnavailableError
//     with the Rust "CLI not installed" text.
//   - TurnRequest and TurnResult (Rust: the execute_* arguments and
//     UnifiedResponse), SteerRequest, ResumeRequest, OneShotRequest.
//   - RunOneShot (backend or Claude fallback) and ResolveMagicPromptBackend.
//   - The seams between orchestrator slices: Queue (SetQueue/QueueService),
//     Send (SetSender), SpawnNaming (SetNamer).
//   - The shared chat events (events.go, byte-checked against the Rust
//     structs in testdata/events.golden) and the Events emitter.
//   - Detached-host socket helpers (hostsock.go), ExtractJSONObject,
//     PersistCodexGoal, and the Codex helpers other owners need (codex.go).
//
// # Rules
//
//   - A backend package imports this package, model, store, registry, proc,
//     mcp, core, platform, preferences, projects, integrations, and its own
//     internal/cli package. It never imports another backend or an
//     orchestrator package. Calls up go through QueueService.
//   - An orchestrator package never imports a backend package. It reaches
//     backends through Lookup, Capability, and RunOneShot.
//   - Orchestrator slices never import each other, except internal/chat
//     (the root), which may import every slice and is merged last. A slice
//     that needs another one uses a seam.
//   - Backend-specific policy that needs no backend code stays in the
//     orchestrator as a switch on model.Backend, as in Rust (which backends
//     get synthetic history, which get chat:done from send_chat_message,
//     which get a cancel flag, persist_salvaged_resume_id).
//   - Every package below registers its commands with core.Command in
//     init() and gets a blank import in internal/modules.
//
// # Wave 3b ownership
//
// Each owner below lists its Go package, the Rust it ports, the commands it
// registers ("commands:" lines; together they are exactly the commands
// `node scripts/go-port-status.mjs --missing` reported on 2026-12-06), the
// contract it implements, and the hooks of lower packages it installs.
//
// Backends (one worker each; the worker registers the backend with
// backend.Register(model.Backend<Name>, impl) from init()):
//
// claude: internal/chat/claude
//   - Rust: chat/claude.rs, claude_host.rs, claude_permissions.rs; the Claude
//     arm of send_chat_message (session-not-found retry and stale-id clear
//     through store.WithSessionsMut, plan-mode web tools, waiting_for_plan),
//     the Claude branch of resume_session, steer_text_into_claude_turn, every
//     Claude one-shot spawn (execute_summarization_claude's Claude arm,
//     naming.rs's Claude arm, projects claude_one_shot_args and
//     extract_structured_output, checkpoints' Claude arm, with
//     extract_claude_structured_output).
//   - Implements: Backend, OneShotter, Steerer, Resumer, PermissionAsker.
//   - Installs: core.RegisterHostMode("--jean-claude-host").
//   - commands: respond_claude_permission
//
// codex: internal/chat/codex (codex_server may be a subpackage)
//   - Rust: chat/codex.rs, codex_server.rs; the Codex arm (add_dirs, provider
//     profile from CustomProfileName, codex_reasoning_effort, plan-mode
//     search), the Codex branch of resume_session, steer_input_into_codex_turn
//     and codex_steer_input_from_queued_message, flush_pending_codex_goal,
//     extract_codex_goal_objective, codex_thread_id_for_session.
//   - Implements: Backend, OneShotter, Steerer, Resumer, DefaultModelResolver.
//   - Installs: registry.SetCodexInterrupter, store.RegisterBackendLog(Codex,
//     with HasVisibleArtifacts), projects.CodexSkillsList.
//   - respond_codex_command_approval offers the response to
//     Capability[CodexApprovalResponder](model.BackendDevin) first.
//   - commands: approve_codex_command, respond_codex_command_approval, respond_codex_file_change_approval, respond_codex_permissions_request, respond_codex_user_input_request, respond_codex_mcp_elicitation, respond_codex_dynamic_tool_call, codex_goal_set, codex_goal_get, codex_goal_clear
//
// opencode: internal/chat/opencode (1.x and 2.x in one package: Rust
// opencode.rs and opencode_v2 call each other)
//   - Rust: chat/opencode.rs, opencode_v2/*; the OpenCode arm (effort map,
//     waiting_for_plan), resume_opencode_turn, steer_text_into_opencode_turn,
//     naming.rs generate_names_opencode.
//   - Implements: Backend, OneShotter, NamingOneShotter, Steerer, Resumer.
//   - Installs: registry.SetOpenCodeAborter.
//   - commands: answer_opencode_question, respond_opencode_permission
//
// cursor: internal/chat/cursor
//   - Rust: chat/cursor.rs and its arm.
//   - Implements: Backend, OneShotter.
//
// pi: internal/chat/pi
//   - Rust: chat/pi.rs; the Pi arm (pi_agent_owns_policy from preferences),
//     the Pi branch of resume_session, steer_text_into_pi_turn.
//   - Implements: Backend, OneShotter, Steerer, Resumer.
//   - Installs: core.RegisterHostMode("--jean-pi-rpc-host"),
//     registry.RegisterHostAborter("pi"), store.RegisterBackendLog(Pi).
//
// grok, kimi, acp (one worker): internal/chat/grok, internal/chat/kimi,
// internal/chat/acp
//   - Rust: chat/grok.rs, kimi.rs, acp_permissions.rs; their arms and
//     resume_session branches; steer_text_into_grok_turn.
//   - acp must not import grok or kimi (they import acp): grok and kimi
//     register their socket path functions with acp from init().
//   - Implements: grok Backend, OneShotter, Steerer, Resumer; kimi Backend,
//     OneShotter, Resumer.
//   - Installs: core.RegisterHostMode("--jean-grok-acp-host",
//     "--jean-kimi-acp-host"), registry.RegisterHostAborter("grok", "kimi"),
//     store.RegisterBackendLog(Grok, Kimi).
//   - commands: get_acp_permission_requests, respond_acp_permission
//
// muse: internal/chat/muse
//   - Rust: chat/muse.rs, its arm and resume_session branch,
//     muse_cli/commands.rs's use of chat::muse (spawn_serve, initialize).
//   - Implements: Backend, OneShotter, Resumer.
//   - Installs: core.RegisterHostMode("--jean-muse-msp-host"),
//     registry.RegisterHostAborter("muse"), store.RegisterBackendLog(Muse),
//     cli/muse.SetModelLister.
//
// devin: internal/chat/devin
//   - Rust: chat/devin.rs, devin_protocol.rs, devin_permissions.rs and the
//     Devin arm.
//   - Implements: Backend, CodexApprovalResponder.
//   - Installs: store.RegisterBackendLog(Devin).
//
// antigravity, commandcode (one worker): internal/chat/antigravity,
// internal/chat/commandcode
//   - Rust: chat/antigravity.rs (with the Antigravity branch of
//     resume_session), commandcode.rs, their arms.
//   - Implements: antigravity Backend, OneShotter, Resumer; commandcode
//     Backend, OneShotter.
//   - Installs: store.RegisterBackendLog(Antigravity).
//
// Orchestrator:
//
// chat-send: internal/chat (root; integration package, merged last)
//   - Rust: chat/commands.rs send_chat_message (+ _checked, _inner, the
//     UnifiedResponse handling, append_synthetic_reply,
//     persist_salvaged_resume_id, withdraw_unstarted_run,
//     emit_user_turn_outcome, clear_claude_goal_banner), cancel_chat_message,
//     resume_session (dispatch to Resumer), resume_recovered_runs, the
//     per-backend system prompt assembly that becomes
//     TurnRequest.SystemPrompt (the arms' prompt blocks,
//     build_kimi_system_prompt, resolve_*_global_system_prompt, and the
//     prompt half of claude.rs build_claude_args with
//     execution_mode_instruction); chat/mod.rs, handoff.rs,
//     context_instructions.rs, auth_failure.rs, jean_mcp.rs, startup_scan.rs.
//   - Implements: the Send seam (SetSender).
//   - Installs: terminal.SetTerminalContextBuilder,
//     projects.CancelWorktreeProcesses, server.SetInitChat (with the
//     session reads of internal/chat/sessions), core.OnStart (startup scan).
//   - Calls: QueueService().DrainQueue and ReportRunEnd, SpawnNaming.
//   - commands: send_chat_message, cancel_chat_message, clear_session_history, mark_plan_approved, save_cancelled_message, has_running_sessions, resume_session, check_resumable_sessions
//
// chat-sessions: internal/chat/sessions
//   - Rust: chat/commands.rs session reads, CRUD and settings,
//     resolve_default_model_for_backend, get_mcp_servers, check_mcp_health
//     (with the per-backend listers in internal/cli/*).
//   - Installs: mcp.SetServerLister, mcp.RegisterRefresher("codex", ...)
//     (Rust mcp_external fetch has Codex; Go has none yet),
//     projects.InitServerSession.
//   - Calls: QueueService().DrainQueue (get_session),
//     Capability[DefaultModelResolver].
//   - commands: get_sessions, list_sessions_summary, get_session, get_session_status, get_run_states, list_all_sessions, list_unread_sessions, get_unread_session_count, load_older_session_messages, create_session, rename_session, close_session, restore_session, reorder_sessions, set_active_session, set_session_last_opened, set_sessions_last_opened_bulk, set_session_backend, set_session_provider, set_session_model, set_session_thinking_level, set_session_effort_level, set_session_devin_config, set_session_devin_location, update_session_state, broadcast_session_setting, get_session_debug_info, get_mcp_servers, check_mcp_health
//
// chat-queue: internal/chat/queue
//   - Rust: chat/commands.rs queue functions (push_queued_message,
//     queued_message_to_send_request, trigger/start/drain_backend_queue,
//     queue holds, drain_queue_into_*_turn, trigger_*_queue_steer,
//     queued_message_is_steerable*, the steer_* commands as thin calls to
//     Capability[Steerer]), chat/delegation.rs, chat/wakeup.rs.
//   - Implements: Queue (SetQueue).
//   - Installs: background.SetWakeupFirer, projects.SendPromptToNewWorktree.
//   - Calls: Send with FromQueueDrain for drains.
//   - commands: enqueue_message, dequeue_message, remove_queued_message, update_queued_message, clear_message_queue, move_queued_message_front, steer_codex_turn, steer_opencode_turn, steer_pi_turn, steer_claude_turn, steer_grok_turn, cancel_session_wakeup, get_scheduled_wakeup, list_pending_wakeups
//
// chat-naming: internal/chat/naming
//   - Rust: chat/naming.rs; chat/commands.rs regenerate_session_name,
//     trigger_terminal_session_naming, generate_context_from_session with
//     execute_summarization_claude (as RunOneShot) and CONTEXT_SUMMARY_SCHEMA.
//   - Implements: SetNamer.
//   - Installs: terminal.SetSessionNamer.
//   - commands: regenerate_session_name, generate_context_from_session
//
// chat-history (one to three workers): internal/chat/nativehistory,
// internal/chat/search, internal/chat/secrets
//   - Rust: chat/native_history.rs; chat/search.rs and usage_summary.rs;
//     chat/secrets.rs.
//   - commands: list_native_cli_sessions, bind_native_cli_session, track_native_cli_session, search_session_messages, get_usage_summary, save_secret_request, secret_request_status, list_secrets, delete_secret, forget_secret_request
//
// Outside internal/chat (above chat in the import order; internal/projects
// itself never imports these):
//
// projects-chatops: internal/projects/chatops
//   - Rust: projects/commands.rs and git.rs worktree lifecycle and PR
//     linking, multi_model_prompt.rs start_prompt_on_models,
//     cleanup_worktree_for_merged_pr.
//   - Installs: background.SetMergedPRCleanup.
//   - commands: remove_project, bootstrap_project, get_recent_worktrees, create_worktree, create_worktree_from_existing_branch, checkout_pr, delete_worktree, fork_session_to_worktree, start_prompt_on_models, git_push, detect_and_link_pr, link_worktree_pr, detect_open_pr_for_branch, merge_github_pr, open_pull_request, cleanup_deleted_items
//
// projects-aiops: internal/projects/aiops
//   - Rust: projects/commands.rs PR, commit, review, release-notes and
//     CodeRabbit commands with their jobs; execute_codex_review (with
//     SplitFastCodexModel, CodexOneShotModelVerbosity); the magic-prompt
//     dispatchers become ResolveMagicPromptBackend + RunOneShot +
//     ExtractJSONObject or the projects balanced-brace extractor.
//   - Installs: projects.GenerateMergeCommitMessage,
//     projects.GenerateCheckpointRestoreJSON.
//   - commands: list_github_releases, generate_release_notes, create_pr_with_ai_content, cancel_create_pr_with_ai_content, create_commit_with_ai, start_commit_job, get_commit_job, run_review_with_ai, start_review_job, get_review_job, list_review_jobs, cancel_review_job, cancel_review_with_ai, run_coderabbit_review, trigger_coderabbit_pr_review
//
// autofix: internal/autofix
//   - Rust: auto_fix/ (sends through Send, events through Events).
//   - commands: get_auto_fix_status, request_auto_fix_scan, preview_auto_fix_issues, clear_auto_fix_failures
//
// mcpserver: internal/mcpserver
//   - Rust: jean_mcp_core.rs, jean_mcp_socket.rs, jean_mcp_stdio.rs (sends
//     through Send; Claude permission prompts through
//     Capability[PermissionAsker](model.BackendClaude)).
//   - Installs: jeanmcp.SetSocketStatus, core.RegisterHostMode("--jean-mcp-stdio").
//   - commands: start_background_investigation
package backend
