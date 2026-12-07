//! Run log storage for JSONL-based persistence
//!
//! This module handles writing and reading JSONL log files that contain
//! the raw Claude CLI output. Each run (Claude execution) gets its own file.

use std::fs::{self, File, OpenOptions};
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

use uuid::Uuid;

use super::storage::{
    get_session_dir, load_metadata, save_metadata, with_existing_metadata_mut, with_metadata_mut,
};
use super::types::{
    is_claude_compaction_summary_text, Backend, ChatMessage, ContentBlock, LoadedMessages,
    MessageRole, RunEntry, RunStatus, SessionMetadata, SubagentUsage, ToolCall, UsageData,
};

// ============================================================================
// Run Log Writer
// ============================================================================

/// Writer for streaming JSONL log output
pub struct RunLogWriter {
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: String,
    session_name: String,
    order: u32,
    run_id: String,
    #[allow(dead_code)] // Will be used when detached streaming is fully connected
    file: File,
}

impl RunLogWriter {
    /// Get the run ID
    pub fn run_id(&self) -> &str {
        &self.run_id
    }

    /// Write a line to the JSONL log file (sync, immediate)
    #[allow(dead_code)] // Will be used when detached streaming is fully connected
    pub fn write_line(&mut self, line: &str) -> Result<(), String> {
        log::trace!(
            "RunLogWriter: writing line ({} bytes) to run {}",
            line.len(),
            self.run_id
        );

        writeln!(self.file, "{line}").map_err(|e| format!("Failed to write to run log: {e}"))?;

        // Flush immediately for crash safety
        self.file
            .flush()
            .map_err(|e| format!("Failed to flush run log: {e}"))?;

        Ok(())
    }

    /// Mark the run as completed and update the metadata
    pub fn complete(
        &mut self,
        assistant_message_id: &str,
        claude_session_id: Option<&str>,
        usage: Option<UsageData>,
    ) -> Result<(), String> {
        let now = now_timestamp();
        let run_id = self.run_id.clone();
        let claude_sid = claude_session_id.map(|s| s.to_string());

        let mut checkpoint_id: Option<String> = None;

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.status = RunStatus::Completed;
                    run.ended_at = Some(now);
                    run.assistant_message_id = Some(assistant_message_id.to_string());
                    run.claude_session_id = claude_sid.clone();
                    run.usage = usage.clone();
                    checkpoint_id = run.checkpoint_id.clone();
                }

                // Update metadata's claude_session_id for resumption
                if let Some(sid) = claude_sid {
                    metadata.claude_session_id = Some(sid);
                }

                Ok(())
            },
        )?;

        // Capture end-of-turn tree + file list for the AI checkpoint.
        if let Some(cp_id) = checkpoint_id {
            if let Err(e) = crate::projects::checkpoints::finalize_checkpoint(
                &self.app,
                &self.worktree_id,
                &cp_id,
            ) {
                log::warn!(
                    "[Checkpoint] finalize on complete failed run={} cp={}: {e}",
                    self.run_id,
                    cp_id
                );
            }
        }

        log::trace!("Run completed: {}", self.run_id);
        Ok(())
    }

    /// Mark the run as cancelled and update the metadata.
    /// If a `claude_session_id` is provided, persist it so the next run can resume context.
    ///
    /// This is the undo-send path: a cancelled run with no assistant id is hidden
    /// from history. Provider rejections use [`Self::reject_without_output`].
    pub fn cancel(
        &mut self,
        assistant_message_id: Option<&str>,
        claude_session_id: Option<&str>,
    ) -> Result<(), String> {
        self.finish_cancelled(assistant_message_id, claude_session_id, false)
    }

    /// Persist a provider rejection that produced no assistant output.
    ///
    /// The user request stays on the run and remains visible in history and
    /// provider-switch handoff. API/MCP sessions have no composer to restore
    /// into, so this is what a later backend switch reads. Explicit
    /// cancel/undo-send must keep using [`Self::cancel`] so withdrawn text is
    /// not put back into context.
    pub fn reject_without_output(&mut self) -> Result<(), String> {
        self.finish_cancelled(None, None, true)
    }

    fn finish_cancelled(
        &mut self,
        assistant_message_id: Option<&str>,
        claude_session_id: Option<&str>,
        provider_rejected: bool,
    ) -> Result<(), String> {
        let now = now_timestamp();
        let run_id = self.run_id.clone();
        let asst_id = assistant_message_id.map(|s| s.to_string());
        let claude_sid = claude_session_id.map(|s| s.to_string());
        let mut checkpoint_id: Option<String> = None;

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    checkpoint_id = run.checkpoint_id.clone();
                    run.status = RunStatus::Cancelled;
                    run.ended_at = Some(now);
                    run.cancelled = true;
                    run.provider_rejected = provider_rejected;
                    run.assistant_message_id = asst_id;
                    run.claude_session_id = claude_sid.clone();
                }

                // Persist session ID so the next run can --resume with full context
                if let Some(sid) = claude_sid {
                    metadata.claude_session_id = Some(sid);
                }

                Ok(())
            },
        )?;

        // Still finalize so the user can review / restore partial AI changes.
        if let Some(cp_id) = checkpoint_id {
            if let Err(e) = crate::projects::checkpoints::finalize_checkpoint(
                &self.app,
                &self.worktree_id,
                &cp_id,
            ) {
                log::warn!(
                    "[Checkpoint] finalize on cancel failed run={} cp={}: {e}",
                    self.run_id,
                    cp_id
                );
            }
        }

        if provider_rejected {
            log::trace!("Run rejected before output: {}", self.run_id);
        } else {
            log::trace!("Run cancelled: {}", self.run_id);
        }
        Ok(())
    }

    /// Mark the run as crashed (for recovery)
    #[allow(dead_code)]
    pub fn mark_crashed(&mut self) -> Result<(), String> {
        let now = now_timestamp();
        let run_id = self.run_id.clone();

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.status = RunStatus::Crashed;
                    run.ended_at = Some(now);
                    run.recovered = true;
                }
                Ok(())
            },
        )?;

        log::trace!("Run marked as crashed: {}", self.run_id);
        Ok(())
    }

    /// Set the PID of the detached Claude CLI process
    #[allow(dead_code)] // PID is now set via pid_callback, but kept for potential future use
    pub fn set_pid(&mut self, pid: u32) -> Result<(), String> {
        let run_id = self.run_id.clone();

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.pid = Some(pid);
                }
                Ok(())
            },
        )?;

        log::trace!("Set PID {} for run: {}", pid, self.run_id);
        Ok(())
    }

    /// Get the path to the JSONL output file for this run
    pub fn output_file_path(&self) -> Result<PathBuf, String> {
        let session_dir = get_session_dir(&self.app, &self.session_id)?;
        Ok(session_dir.join(format!("{}.jsonl", self.run_id)))
    }

    /// Get the path to the input file for this run
    pub fn input_file_path(&self) -> Result<PathBuf, String> {
        let session_dir = get_session_dir(&self.app, &self.session_id)?;
        Ok(session_dir.join(format!("{}.input.jsonl", self.run_id)))
    }

    /// Get the session ID
    #[allow(dead_code)] // Will be used when detached streaming is fully connected
    pub fn session_id(&self) -> &str {
        &self.session_id
    }

    /// Resume an existing run - opens the run for updating its metadata.
    ///
    /// This is used when resuming a detached process that was still running
    /// after the app restarted.
    pub fn resume(app: &tauri::AppHandle, session_id: &str, run_id: &str) -> Result<Self, String> {
        let session_dir = get_session_dir(app, session_id)?;
        let jsonl_path = session_dir.join(format!("{run_id}.jsonl"));

        // Open existing file in append mode
        let file = OpenOptions::new()
            .append(true)
            .open(&jsonl_path)
            .map_err(|e| format!("Failed to open run log file for resume: {e}"))?;

        // Load metadata
        let metadata = load_metadata(app, session_id)?
            .ok_or_else(|| format!("No metadata found for session: {session_id}"))?;

        log::trace!("Resumed RunLogWriter for run: {run_id}");

        Ok(Self {
            app: app.clone(),
            session_id: session_id.to_string(),
            worktree_id: metadata.worktree_id.clone(),
            session_name: metadata.name.clone(),
            order: metadata.order,
            run_id: run_id.to_string(),
            file,
        })
    }

    /// Set the Codex thread ID and (optionally) turn ID on the run entry.
    /// Called after thread/start or thread/resume returns the thread ID,
    /// and again after turn/started returns the turn ID.
    pub fn set_codex_ids(&mut self, thread_id: &str, turn_id: Option<&str>) -> Result<(), String> {
        let run_id = self.run_id.clone();
        let tid = thread_id.to_string();
        let tuid = turn_id.map(|s| s.to_string());

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.codex_thread_id = Some(tid);
                    run.codex_turn_id = tuid;
                }
                metadata.codex_thread_id = Some(thread_id.to_string());
                Ok(())
            },
        )?;

        log::trace!(
            "Set codex IDs for run {}: thread={thread_id}, turn={turn_id:?}",
            self.run_id
        );
        Ok(())
    }

    /// Record the OpenCode 2.x turn of this run, so a restarted Jean can
    /// re-attach to it (`repair_session_runs`).
    pub fn set_opencode_turn(&mut self, turn: super::types::OpenCodeTurnRef) -> Result<(), String> {
        let run_id = self.run_id.clone();
        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.opencode_turn = Some(turn);
                }
                Ok(())
            },
        )
    }

    /// Clear the Codex turn ID (turn completed successfully).
    pub fn clear_codex_turn_id(&mut self) -> Result<(), String> {
        let run_id = self.run_id.clone();

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.codex_turn_id = None;
                }
                Ok(())
            },
        )?;

        Ok(())
    }

    /// Mark the run as crashed (used when resume fails)
    pub fn crash(&mut self) -> Result<(), String> {
        let now = now_timestamp();
        let run_id = self.run_id.clone();

        with_metadata_mut(
            &self.app,
            &self.session_id,
            &self.worktree_id,
            &self.session_name,
            self.order,
            |metadata| {
                if let Some(run) = metadata.find_run_mut(&run_id) {
                    run.status = RunStatus::Crashed;
                    run.ended_at = Some(now);
                    run.recovered = true;
                    run.assistant_message_id = Some(uuid::Uuid::new_v4().to_string());
                }
                Ok(())
            },
        )?;

        log::trace!("Run marked as crashed: {}", self.run_id);
        Ok(())
    }
}

fn reconcile_completed_running_runs(
    metadata: &mut SessionMetadata,
    ended_at: u64,
    mut has_result: impl FnMut(&str) -> bool,
    mut extract_provider_session_id: impl FnMut(&str) -> Option<String>,
) -> bool {
    let metadata_backend = metadata.backend.clone();
    let mut reconciled = false;
    let mut claude_session_id = metadata.claude_session_id.clone();
    let mut kimi_session_id = metadata.kimi_session_id.clone();
    let mut muse_session_id = metadata.muse_session_id.clone();
    let mut devin_session_id = metadata.devin_session_id.clone();

    for run in &mut metadata.runs {
        if run.status != RunStatus::Running || !has_result(&run.run_id) {
            continue;
        }

        run.status = RunStatus::Completed;
        run.ended_at = Some(ended_at);
        run.recovered = true;
        if run.assistant_message_id.is_none() {
            run.assistant_message_id = Some(Uuid::new_v4().to_string());
        }
        if run_uses_devin_history_parser(&metadata_backend, run) {
            if run.devin_session_id.is_none() {
                run.devin_session_id = extract_provider_session_id(&run.run_id);
            }
            if let Some(session_id) = run.devin_session_id.clone() {
                devin_session_id = Some(session_id);
            }
        } else if run.backend.as_ref().unwrap_or(&metadata_backend) == &Backend::Kimi {
            if run.kimi_session_id.is_none() {
                run.kimi_session_id = extract_provider_session_id(&run.run_id);
            }
            if let Some(session_id) = run.kimi_session_id.clone() {
                kimi_session_id = Some(session_id);
            }
        } else if run.backend.as_ref().unwrap_or(&metadata_backend) == &Backend::Muse {
            if run.muse_session_id.is_none() {
                run.muse_session_id = extract_provider_session_id(&run.run_id);
            }
            if let Some(session_id) = run.muse_session_id.clone() {
                muse_session_id = Some(session_id);
            }
        } else {
            if run.claude_session_id.is_none() {
                run.claude_session_id = extract_provider_session_id(&run.run_id);
            }
            if let Some(session_id) = run.claude_session_id.clone() {
                claude_session_id = Some(session_id);
            }
        }
        reconciled = true;
    }

    if reconciled {
        metadata.claude_session_id = claude_session_id;
        metadata.kimi_session_id = kimi_session_id;
        metadata.muse_session_id = muse_session_id;
        metadata.devin_session_id = devin_session_id;
        metadata.is_reviewing = false;
        if metadata.status_override.as_deref() == Some("review") {
            metadata.status_override = None;
        }
    }

    reconciled
}

/// Mark Running runs without a live process as Crashed. Returns true if any
/// run changed. Caller must ensure the session is not actively managed.
fn mark_orphaned_running_runs_crashed(
    metadata: &mut SessionMetadata,
    ended_at: u64,
    mut is_alive: impl FnMut(u32) -> bool,
) -> bool {
    let mut changed = false;
    for run in &mut metadata.runs {
        if run.status != RunStatus::Running || run.pid.is_some_and(&mut is_alive) {
            continue;
        }
        log::warn!(
            "Marking orphaned Running run {} as crashed (pid: {:?})",
            run.run_id,
            run.pid
        );
        run.status = RunStatus::Crashed;
        run.ended_at.get_or_insert(ended_at);
        run.recovered = true;
        if run.assistant_message_id.is_none() {
            run.assistant_message_id = Some(Uuid::new_v4().to_string());
        }
        changed = true;
    }
    changed
}

/// Finish stale Running/Resumable runs for a session that has no managed
/// process (orphaned by a Jean crash). Runs with a result line become
/// Completed, the rest Cancelled. Returns true if any run changed.
pub fn finish_orphaned_runs(app: &tauri::AppHandle, session_id: &str) -> Result<bool, String> {
    let Some(mut metadata) = load_metadata(app, session_id)? else {
        return Ok(false);
    };
    let now = now_timestamp();
    let mut changed = reconcile_completed_running_runs(
        &mut metadata,
        now,
        |run_id| jsonl_has_result_line(app, session_id, run_id),
        |run_id| extract_session_id_from_jsonl(app, session_id, run_id),
    );
    for run in &mut metadata.runs {
        if run.status != RunStatus::Running && run.status != RunStatus::Resumable {
            continue;
        }
        run.status = RunStatus::Cancelled;
        run.cancelled = true;
        run.ended_at.get_or_insert(now);
        run.recovered = true;
        if run.assistant_message_id.is_none() {
            run.assistant_message_id = Some(Uuid::new_v4().to_string());
        }
        changed = true;
    }
    if changed {
        save_metadata(app, &metadata)?;
    }
    Ok(changed)
}

/// Start a new run - creates JSONL file and updates metadata
#[allow(clippy::too_many_arguments)]
pub fn start_run(
    app: &tauri::AppHandle,
    session_id: &str,
    worktree_id: &str,
    session_name: &str,
    order: u32,
    user_message_id: &str,
    user_message: &str,
    model: Option<&str>,
    execution_mode: Option<&str>,
    thinking_level: Option<&str>,
    effort_level: Option<&str>,
    backend: Option<Backend>,
    custom_profile_name: Option<&str>,
) -> Result<RunLogWriter, String> {
    let run_id = Uuid::new_v4().to_string();
    let now = now_timestamp();

    // Ensure session directory exists
    let session_dir = get_session_dir(app, session_id)?;

    // Create JSONL file
    let jsonl_path = session_dir.join(format!("{run_id}.jsonl"));
    log::trace!("Creating run log file at: {jsonl_path:?}");
    let mut file = OpenOptions::new()
        .create(true)
        .write(true)
        .truncate(true)
        .open(&jsonl_path)
        .map_err(|e| format!("Failed to create run log file: {e}"))?;

    // Write metadata header as first line (ensures file is never empty)
    let meta = serde_json::json!({
        "_run_meta": true,
        "run_id": run_id,
        "session_id": session_id,
        "worktree_id": worktree_id,
        "user_message_id": user_message_id,
        "model": model,
        "execution_mode": execution_mode,
        "thinking_level": thinking_level,
        "started_at": now,
    });
    writeln!(file, "{meta}").map_err(|e| format!("Failed to write run log header: {e}"))?;
    file.flush()
        .map_err(|e| format!("Failed to flush run log header: {e}"))?;
    log::trace!("Run log file created with metadata header");

    // Add run entry to metadata
    let run_entry = RunEntry {
        run_id: run_id.clone(),
        user_message_id: user_message_id.to_string(),
        user_message: user_message.to_string(),
        model: model.map(|s| s.to_string()),
        execution_mode: execution_mode.map(|s| s.to_string()),
        thinking_level: thinking_level.map(|s| s.to_string()),
        effort_level: effort_level.map(|s| s.to_string()),
        backend: backend.clone(),
        custom_profile_name: custom_profile_name.map(|s| s.to_string()),
        started_at: now,
        ended_at: None,
        status: RunStatus::Running,
        assistant_message_id: None,
        cancelled: false,
        provider_rejected: false,
        recovered: false,
        claude_session_id: None,
        pid: None,   // Set later via set_pid() after spawning detached process
        usage: None, // Set on completion via complete()
        codex_thread_id: None,
        codex_turn_id: None,
        opencode_turn: None,
        cursor_chat_id: None,
        grok_session_id: None,
        kimi_session_id: None,
        devin_session_id: None,
        kiro_session_id: None,
        antigravity_session_id: None,
        muse_session_id: None,
        checkpoint_id: None,
    };

    with_metadata_mut(
        app,
        session_id,
        worktree_id,
        session_name,
        order,
        |metadata| {
            // The JSONL journal is the source of truth. If final metadata
            // persistence was interrupted after a result was written, repair
            // the stale Running status before applying the duplicate guard.
            reconcile_completed_running_runs(
                metadata,
                now,
                |run_id| jsonl_has_result_line(app, session_id, run_id),
                |run_id| extract_session_id_from_jsonl(app, session_id, run_id),
            );

            // send_chat_message already rejected sessions with a live managed
            // process, so a Running run whose process is gone was orphaned by a
            // Jean crash (e.g. disk full) and never recovered. Mark it crashed
            // instead of blocking every new prompt forever.
            mark_orphaned_running_runs_crashed(metadata, now, |pid| {
                super::detached::is_process_alive(pid)
            });

            // Guard: if there's already a Running run, reject to prevent duplicates.
            // This is a safety net — the primary guard is in send_chat_message.
            let has_running = metadata.runs.iter().any(|r| r.status == RunStatus::Running);
            if has_running {
                return Err(format!(
                    "Session {session_id} already has a Running run — refusing to create duplicate"
                ));
            }

            if let Some(ref b) = backend {
                metadata.backend = b.clone();
            }
            metadata.runs.push(run_entry.clone());
            Ok(())
        },
    )?;

    log::trace!(
        "Started run {} for session {} (user_message_id: {})",
        run_id,
        session_id,
        user_message_id
    );

    Ok(RunLogWriter {
        app: app.clone(),
        session_id: session_id.to_string(),
        worktree_id: worktree_id.to_string(),
        session_name: session_name.to_string(),
        order,
        run_id,
        file,
    })
}

/// Write the input file for a detached Claude CLI run.
///
/// The input file contains the user message in stream-json format,
/// which Claude CLI reads via stdin redirection.
pub fn write_input_file(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
    message: &str,
) -> Result<PathBuf, String> {
    let session_dir = get_session_dir(app, session_id)?;
    let input_path = session_dir.join(format!("{run_id}.input.jsonl"));

    log::trace!("Writing input file at: {input_path:?}");

    // Create the stream-json input message format
    let input_message = serde_json::json!({
        "type": "user",
        "message": {
            "role": "user",
            "content": message
        }
    });

    let mut file =
        File::create(&input_path).map_err(|e| format!("Failed to create input file: {e}"))?;

    writeln!(file, "{input_message}").map_err(|e| format!("Failed to write input message: {e}"))?;

    file.flush()
        .map_err(|e| format!("Failed to flush input file: {e}"))?;

    log::trace!("Input file written successfully");

    Ok(input_path)
}

/// Delete the input file for a run (cleanup after completion).
pub fn delete_input_file(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> Result<(), String> {
    let session_dir = get_session_dir(app, session_id)?;
    let input_path = session_dir.join(format!("{run_id}.input.jsonl"));

    if input_path.exists() {
        fs::remove_file(&input_path).map_err(|e| format!("Failed to delete input file: {e}"))?;
        log::trace!("Deleted input file: {input_path:?}");
    }

    Ok(())
}

// ============================================================================
// Run Log Reader & Parser
// ============================================================================

/// Get the path to a run's JSONL file
pub fn get_run_log_path(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> Result<PathBuf, String> {
    let session_dir = get_session_dir(app, session_id)?;
    Ok(session_dir.join(format!("{run_id}.jsonl")))
}

/// Drop everything after the `_run_meta` header of a run's output file.
///
/// Used before retrying a Claude run in the same output file (e.g. after a
/// stale `--resume` id), so the retry's tailer does not re-read the failed
/// attempt's output and history replay does not show it.
pub fn truncate_run_output_to_header(path: &Path) -> Result<(), String> {
    let contents =
        fs::read_to_string(path).map_err(|e| format!("Failed to read run output: {e}"))?;
    let header: String = contents
        .lines()
        .next()
        .filter(|line| line.contains("\"_run_meta\""))
        .map(|line| format!("{line}\n"))
        .unwrap_or_default();
    fs::write(path, header).map_err(|e| format!("Failed to truncate run output: {e}"))
}

/// Read all lines from a run's JSONL file
pub fn read_run_log(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> Result<Vec<String>, String> {
    let path = get_run_log_path(app, session_id, run_id)?;

    if !path.exists() {
        return Ok(vec![]);
    }

    let file = File::open(&path).map_err(|e| format!("Failed to open run log: {e}"))?;

    let reader = BufReader::new(file);
    let lines: Result<Vec<_>, _> = reader.lines().collect();

    lines.map_err(|e| format!("Failed to read run log: {e}"))
}

/// Extract plain text from a tool_result `content` field.
///
/// Content can be a plain string (most tools) OR an array of content blocks
/// (Task/Agent subagent reports return `[{ "type": "text", "text": "..." }]`).
/// Image blocks become an `[image]` placeholder so image-only results
/// (e.g. screenshots) are not empty.
/// Shared by live streaming and history rebuild so reloaded sessions keep reports.
pub(crate) fn tool_result_content_to_string(content: &serde_json::Value) -> String {
    if let Some(s) = content.as_str() {
        return s.to_string();
    }
    if let Some(arr) = content.as_array() {
        return arr
            .iter()
            .filter_map(|item| match item.get("type").and_then(|t| t.as_str()) {
                Some("text") => item
                    .get("text")
                    .and_then(|t| t.as_str())
                    .map(|s| s.to_string()),
                Some("image") => Some("[image]".to_string()),
                _ => None,
            })
            .collect::<Vec<_>>()
            .join("\n");
    }
    String::new()
}

/// `Some(true)` when a tool_result block is flagged `is_error: true`, else `None`.
/// Shared by live streaming and history rebuild.
pub(crate) fn tool_result_is_error(block: &serde_json::Value) -> Option<bool> {
    (block.get("is_error").and_then(|v| v.as_bool()) == Some(true)).then_some(true)
}

/// Claude subagent update carried by one stream line, keyed by the parent
/// Task/Agent tool use id. Live totals come from `system/task_progress` (and
/// `task_notification` when it has `usage`); final totals and `resolvedModel`
/// from the `tool_use_result` on the Task/Agent tool_result line. The live
/// model comes from the subagent's own assistant lines (`parent_tool_use_id`),
/// which carry no totals (`None`).
fn claude_subagent_update(
    msg: &serde_json::Value,
) -> Option<(String, Option<(u64, u64, u64)>, Option<String>)> {
    let u64_field = |obj: &serde_json::Value, key: &str| obj.get(key).and_then(|v| v.as_u64());
    let str_field = |obj: &serde_json::Value, key: &str| {
        obj.get(key)
            .and_then(|v| v.as_str())
            .filter(|s| !s.is_empty())
            .map(str::to_string)
    };
    match msg.get("type").and_then(|v| v.as_str())? {
        "system" => {
            let subtype = msg.get("subtype").and_then(|v| v.as_str())?;
            if subtype != "task_progress" && subtype != "task_notification" {
                return None;
            }
            let tool_use_id = msg.get("tool_use_id").and_then(|v| v.as_str())?;
            let usage = msg.get("usage")?;
            Some((
                tool_use_id.to_string(),
                Some((
                    u64_field(usage, "total_tokens")?,
                    u64_field(usage, "tool_uses").unwrap_or(0),
                    u64_field(usage, "duration_ms").unwrap_or(0),
                )),
                None,
            ))
        }
        "assistant" => {
            let parent = msg.get("parent_tool_use_id").and_then(|v| v.as_str())?;
            let model = str_field(msg.get("message")?, "model")?;
            Some((parent.to_string(), None, Some(model)))
        }
        "user" => {
            let result = msg
                .get("tool_use_result")
                .or_else(|| msg.get("toolUseResult"))?;
            let total_tokens = u64_field(result, "totalTokens")?;
            let tool_use_id = msg
                .get("message")?
                .get("content")?
                .as_array()?
                .iter()
                .find(|b| b.get("type").and_then(|t| t.as_str()) == Some("tool_result"))?
                .get("tool_use_id")?
                .as_str()?;
            Some((
                tool_use_id.to_string(),
                Some((
                    total_tokens,
                    u64_field(result, "totalToolUseCount").unwrap_or(0),
                    u64_field(result, "totalDurationMs").unwrap_or(0),
                )),
                str_field(result, "resolvedModel"),
            ))
        }
        _ => None,
    }
}

/// Merge one stream line's Claude subagent update into the matching
/// Task/Agent tool call. Returns the tool use id and new usage when it changed.
/// Shared by live streaming and history rebuild.
pub(crate) fn apply_claude_subagent_usage(
    tool_calls: &mut [ToolCall],
    msg: &serde_json::Value,
) -> Option<(String, SubagentUsage)> {
    let (tool_use_id, totals, model) = claude_subagent_update(msg)?;
    let tc = tool_calls.iter_mut().find(|t| t.id == tool_use_id)?;
    let prev = tc.subagent_usage.as_ref();
    let (total_tokens, tool_uses, duration_ms) = totals.unwrap_or_else(|| {
        prev.map(|u| (u.total_tokens, u.tool_uses, u.duration_ms))
            .unwrap_or_default()
    });
    let next = SubagentUsage {
        total_tokens,
        tool_uses,
        duration_ms,
        model: model.or_else(|| prev.and_then(|u| u.model.clone())),
    };
    if prev == Some(&next) {
        return None;
    }
    tc.subagent_usage = Some(next.clone());
    Some((tool_use_id, next))
}

/// Parse JSONL lines and build a ChatMessage
/// This replicates the parsing logic from execute_claude_streaming
pub fn parse_run_to_message(lines: &[String], run: &RunEntry) -> Result<ChatMessage, String> {
    let mut content = String::new();
    let mut tool_calls: Vec<ToolCall> = Vec::new();
    let mut seen_tool_use_ids: std::collections::HashSet<String> = std::collections::HashSet::new();
    let mut content_blocks: Vec<ContentBlock> = Vec::new();
    // Track tool IDs that received error responses (is_error: true).
    // Used to filter out denied blocking tools (AskUserQuestion/ExitPlanMode)
    // that Claude retried multiple times.
    let mut errored_tool_ids: std::collections::HashSet<String> = std::collections::HashSet::new();
    let mut errored_tool_outputs: std::collections::HashMap<String, String> =
        std::collections::HashMap::new();
    // OpenCode echoes the user prompt as the first text block in assistant messages.
    // Skip it during replay so the prompt doesn't appear twice.
    let mut skipped_prompt_echo = false;

    // Mirror live-stream Monitor gating (see claude.rs): while a Monitor tool
    // call is armed and its initial post-arm result has fired, subsequent
    // assistant text is a per-notification wake-up and must NOT be written
    // into the chat message `content` — otherwise all tick text lands in the
    // persisted chat blob when the run completes.
    struct MonitorArm {
        initial_turn_finished: bool,
    }
    let mut armed_monitors: std::collections::HashMap<String, MonitorArm> =
        std::collections::HashMap::new();
    // Reconstruct per-tool Monitor event logs so they survive session reload.
    // Frontend MonitorExpanded consumes `tool_call.output` when in-memory
    // `events` are empty (after reload). Each entry encodes
    // `<unix_ms>|<text>` so the UI can render real relative timestamps.
    let mut monitor_event_log: std::collections::HashMap<String, Vec<String>> =
        std::collections::HashMap::new();
    // Track the most recent timestamp seen in the stream (from user-msg
    // ISO 8601 `timestamp` field). System and assistant messages don't
    // carry explicit timestamps, so we fall back to this.
    let mut last_ms: u64 = (run.started_at as u64).saturating_mul(1000);
    fn parse_iso8601_ms(s: &str) -> Option<u64> {
        // Very small ISO 8601 parser: "YYYY-MM-DDTHH:MM:SS(.fff)?Z".
        // Good enough for Claude CLI's output; avoids pulling a date lib.
        use std::num::ParseIntError;
        fn part(s: &str, a: usize, b: usize) -> Result<i64, ParseIntError> {
            s[a..b].parse::<i64>()
        }
        if s.len() < 19 {
            return None;
        }
        let year = part(s, 0, 4).ok()?;
        let month = part(s, 5, 7).ok()?;
        let day = part(s, 8, 10).ok()?;
        let hour = part(s, 11, 13).ok()?;
        let minute = part(s, 14, 16).ok()?;
        let second = part(s, 17, 19).ok()?;
        // Optional .fff
        let mut ms: i64 = 0;
        let mut idx = 19;
        if s.as_bytes().get(idx) == Some(&b'.') {
            idx += 1;
            let end = s[idx..]
                .find(|c: char| !c.is_ascii_digit())
                .map(|n| idx + n)
                .unwrap_or(s.len());
            if let Ok(frac) = part(s, idx, end) {
                let digits = (end - idx) as u32;
                ms = match digits {
                    1 => frac * 100,
                    2 => frac * 10,
                    3 => frac,
                    _ => frac / 10i64.pow(digits - 3),
                };
            }
        }
        // Days-since-epoch via civil_from_days (no leap-second concerns here).
        let y = if month <= 2 { year - 1 } else { year };
        let era = y.div_euclid(400);
        let yoe = (y - era * 400) as i64;
        let doy = (153 * (month + (if month > 2 { -3 } else { 9 })) + 2) / 5 + day - 1;
        let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
        let days = era * 146097 + doe - 719468;
        let total_secs = days * 86400 + hour * 3600 + minute * 60 + second;
        Some((total_secs * 1000 + ms) as u64)
    }

    for line in lines {
        if line.trim().is_empty() {
            continue;
        }

        let msg: serde_json::Value = match serde_json::from_str(line) {
            Ok(m) => m,
            Err(_) => continue,
        };

        // Skip metadata header line (has _run_meta: true)
        if msg
            .get("_run_meta")
            .and_then(|v| v.as_bool())
            .unwrap_or(false)
        {
            continue;
        }

        // Track parent_tool_use_id for sub-agent tool calls
        // Must reset to None for root-level messages, otherwise parallel Tasks get wrong parent
        let current_parent_tool_use_id = msg
            .get("parent_tool_use_id")
            .and_then(|v| v.as_str())
            .map(|s| s.to_string());

        // Update last-seen absolute timestamp from message's `timestamp` field.
        if let Some(ts_str) = msg.get("timestamp").and_then(|v| v.as_str()) {
            if let Some(ms) = parse_iso8601_ms(ts_str) {
                last_ms = ms;
            }
        }

        let msg_type = msg.get("type").and_then(|v| v.as_str()).unwrap_or("");

        apply_claude_subagent_usage(&mut tool_calls, &msg);

        match msg_type {
            "steered_user_message" => {
                if let Some(text) = msg.get("text").and_then(|v| v.as_str()) {
                    content_blocks.push(ContentBlock::UserInput {
                        text: text.to_string(),
                    });
                }
            }
            "assistant" => {
                // Synthetic API-error message from Claude CLI (top-level `error`
                // code, not a subagent). Live streaming reports it as chat:error
                // and keeps it out of the reply; mirror that here.
                if msg.get("error").and_then(|v| v.as_str()).is_some()
                    && current_parent_tool_use_id.is_none()
                {
                    continue;
                }

                // Subagent (Task/Agent) text and thinking are not part of the
                // main reply (live streaming skips them too). Tool calls stay.
                let is_subagent = current_parent_tool_use_id.is_some();

                // Text-routing gate (mirrors live-stream logic): if ANY armed
                // Monitor has initial_turn_finished=true, this assistant turn
                // is a per-notification wake-up, so skip its text from chat.
                let in_monitor_wakeup = armed_monitors.values().any(|a| a.initial_turn_finished);

                if let Some(message) = msg.get("message") {
                    if let Some(blocks) = message.get("content").and_then(|c| c.as_array()) {
                        for block in blocks {
                            let block_type =
                                block.get("type").and_then(|v| v.as_str()).unwrap_or("");

                            match block_type {
                                "text" if !is_subagent => {
                                    if let Some(text) = block.get("text").and_then(|v| v.as_str()) {
                                        // Skip CLI placeholder text emitted when extended
                                        // thinking starts before any real text content
                                        if text == "(no content)"
                                            || is_claude_compaction_summary_text(text)
                                        {
                                            continue;
                                        }
                                        if !skipped_prompt_echo
                                            && content_blocks.is_empty()
                                            && text.trim() == run.user_message.trim()
                                        {
                                            skipped_prompt_echo = true;
                                            continue;
                                        }
                                        // Route this block's text to either chat or
                                        // Monitor event log. We split on lines so we
                                        // can peel off `[Monitor notification...]`
                                        // fragments that the CLI bakes into Claude's
                                        // assistant text when Monitor output drains
                                        // mid-turn. CLI emits multiple shapes
                                        // (`[Monitor notification]`,
                                        // `[Monitor notification: <payload>]`, …);
                                        // prefix match without closing bracket catches all.
                                        let monitor_target = if !armed_monitors.is_empty()
                                            || in_monitor_wakeup
                                        {
                                            armed_monitors.iter().next().map(|(id, _)| id.clone())
                                        } else {
                                            None
                                        };

                                        let mut chat_buf = String::new();
                                        for raw_line in text.split_inclusive('\n') {
                                            let trimmed = raw_line.trim_end_matches('\n');
                                            let is_notification = trimmed
                                                .trim_start()
                                                .starts_with("[Monitor notification");
                                            if is_notification || in_monitor_wakeup {
                                                // Flush any queued chat text first.
                                                if !chat_buf.is_empty() {
                                                    content.push_str(&chat_buf);
                                                    content_blocks.push(ContentBlock::Text {
                                                        text: chat_buf.clone(),
                                                    });
                                                    chat_buf.clear();
                                                }
                                                if let Some(ref id) = monitor_target {
                                                    let line = trimmed.trim();
                                                    if !line.is_empty() {
                                                        monitor_event_log
                                                            .entry(id.clone())
                                                            .or_default()
                                                            .push(format!("{last_ms}|{line}"));
                                                    }
                                                }
                                            } else {
                                                chat_buf.push_str(raw_line);
                                            }
                                        }
                                        if !chat_buf.is_empty() {
                                            content.push_str(&chat_buf);
                                            content_blocks
                                                .push(ContentBlock::Text { text: chat_buf });
                                        }
                                    }
                                }
                                "tool_use" => {
                                    let id = block
                                        .get("id")
                                        .and_then(|v| v.as_str())
                                        .unwrap_or("")
                                        .to_string();
                                    // Same tool_use can appear in more than one
                                    // assistant line; keep the first, like the
                                    // live parser (`seen_tool_use_ids`).
                                    if !id.is_empty() && !seen_tool_use_ids.insert(id.clone()) {
                                        continue;
                                    }
                                    let name = block
                                        .get("name")
                                        .and_then(|v| v.as_str())
                                        .unwrap_or("")
                                        .to_string();
                                    let input = block
                                        .get("input")
                                        .cloned()
                                        .unwrap_or(serde_json::Value::Null);

                                    // Track armed Monitors so we can gate subsequent text.
                                    if name == "Monitor" {
                                        armed_monitors.insert(
                                            id.clone(),
                                            MonitorArm {
                                                initial_turn_finished: false,
                                            },
                                        );
                                    }

                                    tool_calls.push(ToolCall {
                                        id: id.clone(),
                                        name,
                                        input,
                                        output: None,
                                        parent_tool_use_id: current_parent_tool_use_id.clone(),
                                        is_error: None,
                                        subagent_usage: None,
                                    });

                                    content_blocks.push(ContentBlock::ToolUse { tool_call_id: id });
                                }
                                "thinking" if !is_subagent => {
                                    // Newer Claude models emit an empty thinking block
                                    // before the real one. Live streaming skips it, so
                                    // the snapshot must too or reopen merges duplicate.
                                    if let Some(thinking) = block
                                        .get("thinking")
                                        .and_then(|v| v.as_str())
                                        .filter(|t| !t.is_empty())
                                    {
                                        content_blocks.push(ContentBlock::Thinking {
                                            thinking: thinking.to_string(),
                                        });
                                    }
                                }
                                _ => {}
                            }
                        }
                    }
                }
            }
            "user" => {
                // User messages contain tool results
                if let Some(message) = msg.get("message") {
                    if let Some(blocks) = message.get("content").and_then(|c| c.as_array()) {
                        for block in blocks {
                            let block_type =
                                block.get("type").and_then(|v| v.as_str()).unwrap_or("");

                            if block_type == "tool_result" {
                                let tool_id = block
                                    .get("tool_use_id")
                                    .and_then(|v| v.as_str())
                                    .unwrap_or("");
                                // Content can be a string OR an array of content blocks
                                // (Task/Agent subagent final reports use the array shape).
                                let output = block
                                    .get("content")
                                    .map(tool_result_content_to_string)
                                    .unwrap_or_default();
                                let is_error = block
                                    .get("is_error")
                                    .and_then(|v| v.as_bool())
                                    .unwrap_or(false);

                                // Track errored tool results for filtering
                                if is_error && !tool_id.is_empty() {
                                    errored_tool_ids.insert(tool_id.to_string());
                                    errored_tool_outputs
                                        .insert(tool_id.to_string(), output.clone());
                                }

                                // For armed Monitors, capture the tool_result text
                                // into the event log instead of overwriting .output
                                // (which we'll fill with the event log at the end).
                                if armed_monitors.contains_key(tool_id) {
                                    if !output.is_empty() {
                                        monitor_event_log
                                            .entry(tool_id.to_string())
                                            .or_default()
                                            .push(format!("{last_ms}|{output}"));
                                    }
                                } else if let Some(tc) =
                                    tool_calls.iter_mut().find(|t| t.id == tool_id)
                                {
                                    // Non-Monitor tool: normal output update
                                    tc.output = Some(output);
                                    tc.is_error = is_error.then_some(true);
                                }
                            }
                        }
                    }
                }
            }
            "result" => {
                // Each `result` closes a turn; flip the post-arm flag on every
                // armed Monitor so subsequent assistant text is gated out.
                for arm in armed_monitors.values_mut() {
                    arm.initial_turn_finished = true;
                }
                // Advance wall-clock cursor by this turn's duration so
                // Monitor event timestamps within the next turn are distinct.
                if let Some(dur) = msg.get("duration_ms").and_then(|v| v.as_u64()) {
                    last_ms = last_ms.saturating_add(dur);
                }
                // Use result if we somehow missed content. Error results
                // (`is_error: true`) are failures, not reply text.
                let is_error_result = msg.get("is_error").and_then(|v| v.as_bool()) == Some(true);
                if content.is_empty() && !is_error_result {
                    if let Some(result) = msg.get("result").and_then(|v| v.as_str()) {
                        content = result.to_string();
                    }
                }
            }
            "system" => {
                let subtype = msg.get("subtype").and_then(|v| v.as_str()).unwrap_or("");
                let tool_id = msg.get("tool_use_id").and_then(|v| v.as_str());

                // Capture Monitor lifecycle events into its event log.
                if matches!(
                    subtype,
                    "task_started" | "task_updated" | "task_notification"
                ) {
                    if let Some(id) = tool_id.filter(|id| armed_monitors.contains_key(*id)) {
                        let line = match subtype {
                            "task_started" => {
                                let desc = msg
                                    .get("description")
                                    .and_then(|v| v.as_str())
                                    .unwrap_or("");
                                if desc.is_empty() {
                                    "task started".to_string()
                                } else {
                                    format!("task started — {desc}")
                                }
                            }
                            "task_updated" => {
                                let s = msg
                                    .get("patch")
                                    .and_then(|p| p.get("status"))
                                    .and_then(|v| v.as_str())
                                    .unwrap_or("updated");
                                format!("task {s}")
                            }
                            "task_notification" => {
                                let s = msg
                                    .get("status")
                                    .and_then(|v| v.as_str())
                                    .unwrap_or("update");
                                let summary =
                                    msg.get("summary").and_then(|v| v.as_str()).unwrap_or("");
                                if summary.is_empty() {
                                    s.to_string()
                                } else {
                                    format!("{s} — {summary}")
                                }
                            }
                            _ => String::new(),
                        };
                        if !line.is_empty() {
                            monitor_event_log
                                .entry(id.to_string())
                                .or_default()
                                .push(format!("{last_ms}|{line}"));
                        }
                    }
                }

                // Disarm Monitor on task_notification { status: "completed" |
                // "error" | "timeout" } so any final summary turn after it
                // lands in chat (as intended).
                if subtype == "task_notification" {
                    let status = msg.get("status").and_then(|v| v.as_str());
                    if matches!(status, Some("completed") | Some("error") | Some("timeout")) {
                        if let Some(id) = tool_id {
                            armed_monitors.remove(id);
                        }
                    }
                }
            }
            _ => {}
        }
    }

    // Materialize Monitor event logs onto each Monitor tool_call.output.
    // Frontend MonitorExpanded falls back to parsing `output` line-by-line
    // when in-memory `events` is empty (after session reload).
    for tc in tool_calls.iter_mut() {
        if tc.name == "Monitor" {
            if let Some(events) = monitor_event_log.remove(&tc.id) {
                if !events.is_empty() {
                    tc.output = Some(events.join("\n"));
                }
            }
        }
    }

    // Filter out blocking tool calls (AskUserQuestion/plan approval) that received
    // error responses. When Jean denies a blocking tool, it sends back an error
    // tool_result. Claude may retry the same tool multiple times, producing duplicate
    // question/plan UIs on recovery. Only filter generic errored blocking tools when
    // non-errored blocking tools of the same type remain — never remove ALL blocking
    // tools, as the last one may be the legitimate pending one.
    //
    // Exception: if Claude CLI says the tool is unavailable/not enabled, there is
    // no pending UI to answer. Drop it unconditionally so Jean does not park the
    // session on an impossible AskUserQuestion/ExitPlanMode approval.
    if !errored_tool_ids.is_empty() {
        let is_unavailable_error = |id: &str| {
            errored_tool_outputs.get(id).is_some_and(|output| {
                output.contains("No such tool available")
                    || output.contains("not enabled in this context")
            })
        };

        let errored_blocking: std::collections::HashSet<String> = tool_calls
            .iter()
            .filter(|tc| {
                (tc.name == "AskUserQuestion"
                    || tc.name == "ExitPlanMode"
                    || tc.name == "CodexPlan"
                    || tc.name == "question")
                    && errored_tool_ids.contains(&tc.id)
            })
            .map(|tc| tc.id.clone())
            .collect();

        let unavailable_blocking: std::collections::HashSet<String> = errored_blocking
            .iter()
            .filter(|id| is_unavailable_error(id))
            .cloned()
            .collect();

        if !unavailable_blocking.is_empty() {
            tool_calls.retain(|tc| !unavailable_blocking.contains(&tc.id));
            content_blocks.retain(|cb| {
                if let ContentBlock::ToolUse { tool_call_id } = cb {
                    !unavailable_blocking.contains(tool_call_id)
                } else {
                    true
                }
            });
        }

        let errored_blocking: std::collections::HashSet<String> = errored_blocking
            .difference(&unavailable_blocking)
            .cloned()
            .collect();

        if !errored_blocking.is_empty() {
            // Only filter if non-errored blocking tools remain — never remove all
            let has_non_errored_blocking = tool_calls.iter().any(|tc| {
                (tc.name == "AskUserQuestion"
                    || tc.name == "ExitPlanMode"
                    || tc.name == "CodexPlan"
                    || tc.name == "question")
                    && !errored_tool_ids.contains(&tc.id)
            });

            if has_non_errored_blocking {
                tool_calls.retain(|tc| !errored_blocking.contains(&tc.id));
                content_blocks.retain(|cb| {
                    if let ContentBlock::ToolUse { tool_call_id } = cb {
                        !errored_blocking.contains(tool_call_id)
                    } else {
                        true
                    }
                });
            }
        }
    }

    Ok(ChatMessage {
        id: run
            .assistant_message_id
            .clone()
            .unwrap_or_else(|| Uuid::new_v4().to_string()),
        session_id: String::new(), // Will be set by caller
        role: MessageRole::Assistant,
        content,
        timestamp: run.ended_at.unwrap_or(run.started_at),
        tool_calls,
        content_blocks,
        cancelled: run.cancelled,
        plan_approved: false,
        model: None,
        backend: None,
        execution_mode: None,
        thinking_level: None,
        effort_level: None,
        custom_profile_name: None,
        recovered: run.recovered,
        usage: run.usage.clone(), // Token usage from metadata
    })
}

fn should_inject_synthetic_exit_plan(
    backend: &Backend,
    run: &RunEntry,
    assistant_msg: &ChatMessage,
) -> bool {
    // Codex history recovery is handled in parse_codex_run_to_message(), which
    // now covers both structured plan events and plain-text final answers.
    let base_match = run.status == RunStatus::Completed
        && run.execution_mode.as_deref() == Some("plan")
        && !assistant_msg.cancelled
        && !assistant_msg.content.trim().is_empty()
        && !assistant_msg
            .tool_calls
            .iter()
            .any(|tc| tc.name == "ExitPlanMode" || tc.name == "CodexPlan");

    match backend {
        Backend::Claude
        | Backend::Opencode
        | Backend::Pi
        | Backend::Commandcode
        | Backend::Kimi
        | Backend::Devin
        | Backend::Antigravity
        | Backend::Muse
        | Backend::Kiro => base_match,
        // Grok owns live injection in grok.rs; recover plan tool on history reload
        // only when assistant text looks like a real plan (not research preamble).
        Backend::Grok => {
            base_match && crate::chat::grok::looks_like_plan_content(&assistant_msg.content)
        }
        Backend::Cursor => false, // Plan approval only on real createPlanToolCall / interaction_query
        _ => false,
    }
}

fn should_inject_synthetic_enter_plan(
    _backend: &Backend,
    _run: &RunEntry,
    _assistant_msg: &ChatMessage,
) -> bool {
    false
}

fn inject_synthetic_enter_plan(_run_id: &str, _assistant_msg: &mut ChatMessage) {}

fn inject_synthetic_exit_plan(backend: &Backend, run_id: &str, assistant_msg: &mut ChatMessage) {
    let synthetic_id = format!("synthetic-exit-plan-{run_id}");
    // Codex uses CodexPlan with plan content; OpenCode uses ExitPlanMode (empty input)
    let (tool_name, input) = if matches!(backend, Backend::Codex) {
        // Only remove text blocks whose content is part of the plan text
        let plan_text = &assistant_msg.content;
        assistant_msg.content_blocks.retain(|cb| match cb {
            ContentBlock::Text { text } => !plan_text.contains(text.as_str()),
            _ => true,
        });
        (
            "CodexPlan",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "codex",
            }),
        )
    } else if matches!(backend, Backend::Devin) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "devin",
            }),
        )
    } else if matches!(backend, Backend::Kimi) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "kimi",
            }),
        )
    } else if matches!(backend, Backend::Antigravity) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "antigravity",
            }),
        )
    } else if matches!(backend, Backend::Muse) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "muse",
            }),
        )
    } else if matches!(backend, Backend::Grok) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "grok",
            }),
        )
    } else if matches!(backend, Backend::Kiro) {
        (
            "ExitPlanMode",
            serde_json::json!({
                "plan": assistant_msg.content,
                "source": "kiro",
            }),
        )
    } else {
        ("ExitPlanMode", serde_json::json!({}))
    };
    assistant_msg.tool_calls.push(ToolCall {
        id: synthetic_id.clone(),
        name: tool_name.to_string(),
        input,
        output: None,
        parent_tool_use_id: None,
        is_error: None,
        subagent_usage: None,
    });
    assistant_msg.content_blocks.push(ContentBlock::ToolUse {
        tool_call_id: synthetic_id,
    });
}

// ============================================================================
// Message Loading
// ============================================================================

/// Load all messages for a session by parsing JSONL files
/// Returns messages in chronological order (user message, then assistant response)
pub fn load_session_messages(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<ChatMessage>, String> {
    Ok(load_session_messages_window(app, session_id, None, None)?.messages)
}

struct RenderableRunWindow {
    run_indices: Vec<usize>,
    start_index: usize,
}

fn select_renderable_run_window<F>(
    runs: &[RunEntry],
    limit: Option<usize>,
    before_run_index: Option<usize>,
    is_renderable: F,
) -> RenderableRunWindow
where
    F: FnMut(usize, &RunEntry) -> bool,
{
    let end = before_run_index.unwrap_or(runs.len()).min(runs.len());
    let max_renderable = limit.unwrap_or(usize::MAX);
    let mut run_indices = Vec::new();
    let mut is_renderable = is_renderable;

    if max_renderable > 0 {
        for index in (0..end).rev() {
            if is_renderable(index, &runs[index]) {
                run_indices.push(index);
                if run_indices.len() >= max_renderable {
                    break;
                }
            }
        }
    }

    run_indices.reverse();
    let start_index = run_indices.first().copied().unwrap_or(0);

    RenderableRunWindow {
        run_indices,
        start_index,
    }
}

fn run_uses_codex_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    if run.model.is_some() {
        run.model
            .as_deref()
            .map(crate::is_codex_model)
            .unwrap_or(false)
    } else {
        metadata_backend == &Backend::Codex
    }
}

fn run_uses_pi_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    run.backend.as_ref() == Some(&Backend::Pi)
        || run
            .model
            .as_deref()
            .map(crate::is_pi_model)
            .unwrap_or(false)
        || (run.model.is_none() && metadata_backend == &Backend::Pi)
}

fn run_uses_grok_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    run.backend.as_ref() == Some(&Backend::Grok)
        || run
            .model
            .as_deref()
            .map(crate::is_grok_model)
            .unwrap_or(false)
        || (run.model.is_none() && metadata_backend == &Backend::Grok)
}

fn run_uses_kimi_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    run.backend.as_ref() == Some(&Backend::Kimi)
        || run
            .model
            .as_deref()
            .map(crate::is_kimi_model)
            .unwrap_or(false)
        || (run.model.is_none() && metadata_backend == &Backend::Kimi)
}

fn run_can_resume_process(metadata_backend: &Backend, run: &RunEntry, process_alive: bool) -> bool {
    // Devin/Kiro have an attached ACP process, not a host that Jean can reconnect to.
    let uses_history_parser = run_uses_devin_history_parser(metadata_backend, run)
        || run_uses_kiro_history_parser(metadata_backend, run);
    process_alive && !uses_history_parser
}

fn run_uses_devin_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    if let Some(backend) = run.backend.as_ref() {
        return backend == &Backend::Devin;
    }
    run.model
        .as_deref()
        .map(crate::is_devin_model)
        .unwrap_or(metadata_backend == &Backend::Devin)
}

fn run_uses_kiro_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    if let Some(backend) = run.backend.as_ref() {
        return backend == &Backend::Kiro;
    }
    run.model
        .as_deref()
        .map(|model| model.starts_with("kiro/"))
        .unwrap_or(metadata_backend == &Backend::Kiro)
}

fn run_uses_antigravity_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    run.backend.as_ref() == Some(&Backend::Antigravity)
        || run
            .model
            .as_deref()
            .is_some_and(|model| model.starts_with("antigravity/"))
        || (run.model.is_none() && metadata_backend == &Backend::Antigravity)
}

fn run_uses_muse_history_parser(metadata_backend: &Backend, run: &RunEntry) -> bool {
    run.backend.as_ref() == Some(&Backend::Muse)
        || run.model.as_deref().is_some_and(crate::is_muse_model)
        || (run.model.is_none() && metadata_backend == &Backend::Muse)
}

fn cancelled_codex_run_has_visible_artifacts(
    app: &tauri::AppHandle,
    session_id: &str,
    metadata_backend: &Backend,
    run: &RunEntry,
) -> bool {
    if run.status != RunStatus::Cancelled || run.assistant_message_id.is_some() {
        return false;
    }
    if !run_uses_codex_history_parser(metadata_backend, run) {
        return false;
    }

    let Ok(lines) = read_run_log(app, session_id, &run.run_id) else {
        return false;
    };

    super::codex::codex_run_log_has_visible_assistant_artifacts(
        &lines,
        run.execution_mode.as_deref() == Some("plan"),
    )
}

fn user_message_from_run(session_id: &str, run: &RunEntry) -> ChatMessage {
    ChatMessage {
        id: run.user_message_id.clone(),
        session_id: session_id.to_string(),
        role: MessageRole::User,
        content: run.user_message.clone(),
        timestamp: run.started_at,
        tool_calls: vec![],
        content_blocks: vec![],
        cancelled: false,
        plan_approved: false,
        model: run.model.clone(),
        backend: run.backend.clone(),
        execution_mode: run.execution_mode.clone(),
        thinking_level: run.thinking_level.clone(),
        effort_level: run.effort_level.clone(),
        custom_profile_name: run.custom_profile_name.clone(),
        recovered: false,
        usage: None,
    }
}

/// Load a window of messages for a session by parsing JSONL files.
///
/// - `limit`: max number of renderable runs (most recent within window) to parse. `None` = all.
/// - `before_run_index`: only parse runs strictly before this index. `None` = up to end.
///
/// Returned `LoadedMessages.loaded_run_start_index` is the index of the first run actually
/// parsed; subsequent paginated loads should pass that value as `before_run_index`.
pub fn load_session_messages_window(
    app: &tauri::AppHandle,
    session_id: &str,
    limit: Option<usize>,
    before_run_index: Option<usize>,
) -> Result<LoadedMessages, String> {
    let metadata = match load_metadata(app, session_id)? {
        Some(m) => m,
        None => {
            log::debug!("[LoadMessages] session={session_id} no metadata found");
            return Ok(LoadedMessages {
                messages: vec![],
                total_runs: 0,
                loaded_run_start_index: 0,
            });
        }
    };

    let total_runs = metadata.runs.len();
    let cancelled_artifact_run_indices = std::cell::RefCell::new(std::collections::HashSet::new());
    let mut is_renderable = |index: usize, run: &RunEntry| {
        if run.is_renderable_in_chat_history() {
            return true;
        }
        if cancelled_codex_run_has_visible_artifacts(app, session_id, &metadata.backend, run) {
            cancelled_artifact_run_indices.borrow_mut().insert(index);
            return true;
        }
        false
    };
    let window =
        select_renderable_run_window(&metadata.runs, limit, before_run_index, &mut is_renderable);

    log::debug!(
        "[LoadMessages] session={session_id} metadata has {} runs (backend={:?}) — renderable window start={} count={}",
        total_runs,
        metadata.backend,
        window.start_index,
        window.run_indices.len(),
    );

    let mut messages = Vec::new();

    for run_index in &window.run_indices {
        let run = &metadata.runs[*run_index];

        // Add user message
        messages.push(user_message_from_run(session_id, run));

        // Add assistant message for every run that should render assistant output.
        // Running logs contain partial JSONL snapshots that we can surface on reload.
        if run.renders_assistant_message()
            || cancelled_artifact_run_indices.borrow().contains(run_index)
        {
            // One corrupt/missing run log must not abort the whole history load —
            // provider-switch handoff and UI history both depend on partial success.
            let lines = match read_run_log(app, session_id, &run.run_id) {
                Ok(lines) => lines,
                Err(e) => {
                    log::warn!(
                        "[LoadMessages] session={session_id} run={} failed to read log: {e}",
                        run.run_id
                    );
                    let mut placeholder = ChatMessage {
                        id: run
                            .assistant_message_id
                            .clone()
                            .unwrap_or_else(|| format!("missing-{}", run.run_id)),
                        session_id: session_id.to_string(),
                        role: MessageRole::Assistant,
                        content:
                            "*Assistant response unavailable (run log missing or unreadable).*"
                                .to_string(),
                        timestamp: run.ended_at.unwrap_or(run.started_at),
                        tool_calls: vec![],
                        content_blocks: vec![],
                        cancelled: run.cancelled,
                        plan_approved: false,
                        model: run.model.clone(),
                        backend: None,
                        execution_mode: run.execution_mode.clone(),
                        thinking_level: run.thinking_level.clone(),
                        effort_level: run.effort_level.clone(),
                        custom_profile_name: None,
                        recovered: run.recovered,
                        usage: run.usage.clone(),
                    };
                    if matches!(run.status, RunStatus::Running | RunStatus::Resumable) {
                        placeholder.id = format!("running-{}", run.run_id);
                    }
                    messages.push(placeholder);
                    continue;
                }
            };

            // Parse JSONL content — route by backend.
            // Per-run model is authoritative when present. Only fall back to
            // session-level metadata.backend for legacy runs with no model stored.
            let use_codex_parser = run_uses_codex_history_parser(&metadata.backend, run);
            let parse_result = if run_uses_devin_history_parser(&metadata.backend, run) {
                super::devin::parse_devin_run_to_message(&lines, run)
            } else if use_codex_parser {
                super::codex::parse_codex_run_to_message(&lines, run)
            } else if run_uses_pi_history_parser(&metadata.backend, run) {
                super::pi::parse_pi_run_to_message(&lines, run)
            } else if run_uses_grok_history_parser(&metadata.backend, run) {
                super::grok::parse_grok_run_to_message(&lines, run)
            } else if run_uses_kimi_history_parser(&metadata.backend, run) {
                super::kimi::parse_kimi_run_to_message(&lines, run)
            } else if run_uses_antigravity_history_parser(&metadata.backend, run) {
                super::antigravity::parse_antigravity_run_to_message(&lines, run)
            } else if run_uses_muse_history_parser(&metadata.backend, run) {
                super::muse::parse_muse_run_to_message(&lines, run)
            } else if run_uses_kiro_history_parser(&metadata.backend, run) {
                super::kiro::parse_kiro_run_to_message(&lines, run)
            } else {
                parse_run_to_message(&lines, run)
            };
            let mut assistant_msg = match parse_result {
                Ok(msg) => msg,
                Err(e) => {
                    log::warn!(
                        "[LoadMessages] session={session_id} run={} failed to parse log: {e}",
                        run.run_id
                    );
                    ChatMessage {
                        id: run
                            .assistant_message_id
                            .clone()
                            .unwrap_or_else(|| format!("unparsed-{}", run.run_id)),
                        session_id: session_id.to_string(),
                        role: MessageRole::Assistant,
                        content: "*Assistant response unavailable (run log parse failed).*"
                            .to_string(),
                        timestamp: run.ended_at.unwrap_or(run.started_at),
                        tool_calls: vec![],
                        content_blocks: vec![],
                        cancelled: run.cancelled,
                        plan_approved: false,
                        model: run.model.clone(),
                        backend: None,
                        execution_mode: run.execution_mode.clone(),
                        thinking_level: run.thinking_level.clone(),
                        effort_level: run.effort_level.clone(),
                        custom_profile_name: None,
                        recovered: run.recovered,
                        usage: run.usage.clone(),
                    }
                }
            };
            let is_cursor_run = run
                .model
                .as_deref()
                .map(crate::is_cursor_model)
                .unwrap_or(metadata.backend == Backend::Cursor);
            if is_cursor_run {
                let original_content = assistant_msg.content.clone();
                let normalized_content = super::cursor::normalize_cursor_content(&original_content);
                if normalized_content != assistant_msg.content {
                    assistant_msg.content = normalized_content.clone();
                    if let Some(ContentBlock::Text { text }) = assistant_msg
                        .content_blocks
                        .iter_mut()
                        .find(|block| matches!(block, ContentBlock::Text { text } if text == &original_content))
                    {
                        *text = normalized_content;
                    }
                }
            }
            let run_backend = run.backend.as_ref().unwrap_or(&metadata.backend);
            assistant_msg.session_id = session_id.to_string();
            if matches!(run.status, RunStatus::Running | RunStatus::Resumable) {
                assistant_msg.id = format!("running-{}", run.run_id);
            } else if run.status == RunStatus::Cancelled && run.assistant_message_id.is_none() {
                assistant_msg.id = format!("cancelled-{}", run.run_id);
            }

            if should_inject_synthetic_enter_plan(run_backend, run, &assistant_msg) {
                inject_synthetic_enter_plan(&run.run_id, &mut assistant_msg);
            }

            // OpenCode/Codex can complete plan-mode runs without a native
            // ExitPlanMode/CodexPlan tool. Recreate the synthetic marker so
            // recovered sessions render the same approval affordances.
            if should_inject_synthetic_exit_plan(run_backend, run, &assistant_msg) {
                inject_synthetic_exit_plan(run_backend, &run.run_id, &mut assistant_msg);
            }

            // For crashed runs with no content (only metadata header), add placeholder
            if run.status == RunStatus::Crashed
                && assistant_msg.content.is_empty()
                && assistant_msg.tool_calls.is_empty()
            {
                assistant_msg.content =
                    "*Response lost - Jean was closed before receiving a response.*".to_string();
            }

            // For completed runs with no content, add placeholder so the
            // assistant message isn't rendered as invisible/empty (#188).
            if run.status == RunStatus::Completed
                && assistant_msg.content.is_empty()
                && assistant_msg.tool_calls.is_empty()
            {
                log::warn!(
                    "Completed run {} for session {} has empty JSONL content",
                    run.run_id,
                    session_id
                );
                assistant_msg.content =
                    "*Response content was not captured for this completed run.*".to_string();
            }

            messages.push(assistant_msg);
        }
    }

    Ok(LoadedMessages {
        messages,
        total_runs,
        loaded_run_start_index: window.start_index,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::chat::types::SessionMetadata;

    #[test]
    fn backend_session_id_ignores_run_header() {
        let header_only = r#"{"_run_meta":true,"session_id":"jean-session","run_id":"r1"}"#;
        assert_eq!(last_backend_session_id(header_only.as_bytes()), None);

        let with_result = format!(
            "{header_only}\n{}\n",
            r#"{"type":"result","session_id":"claude-session"}"#
        );
        assert_eq!(
            last_backend_session_id(with_result.as_bytes()).as_deref(),
            Some("claude-session")
        );
    }

    fn sample_run() -> RunEntry {
        RunEntry {
            run_id: "run-123".to_string(),
            user_message_id: "user-123".to_string(),
            user_message: "continue".to_string(),
            model: Some("gpt-5.4".to_string()),
            execution_mode: Some("plan".to_string()),
            thinking_level: None,
            effort_level: None,
            backend: Some(Backend::Codex),
            custom_profile_name: None,
            started_at: 1,
            ended_at: Some(2),
            status: RunStatus::Completed,
            assistant_message_id: Some("assistant-123".to_string()),
            cancelled: false,
            provider_rejected: false,
            recovered: false,
            claude_session_id: None,
            pid: None,
            usage: None,
            codex_thread_id: None,
            codex_turn_id: None,
            opencode_turn: None,
            cursor_chat_id: None,
            grok_session_id: None,
            kimi_session_id: None,
            devin_session_id: None,
            kiro_session_id: None,
            antigravity_session_id: None,
            muse_session_id: None,
            checkpoint_id: None,
        }
    }

    #[test]
    fn attached_devin_process_is_not_resumable_after_restart() {
        let mut run = sample_run();
        run.backend = Some(Backend::Devin);
        assert!(!run_can_resume_process(&Backend::Devin, &run, true));
        assert!(!run_can_resume_process(&Backend::Devin, &run, false));
        run.backend = Some(Backend::Codex);
        assert!(run_can_resume_process(&Backend::Devin, &run, true));
        assert!(!run_can_resume_process(&Backend::Devin, &run, false));
    }

    #[test]
    fn devin_history_parser_respects_run_backend_before_model_and_session() {
        let mut run = sample_run();
        run.backend = Some(Backend::Devin);
        assert!(run_uses_devin_history_parser(&Backend::Claude, &run));
        run.backend = Some(Backend::Claude);
        run.model = Some("devin/default".to_string());
        assert!(!run_uses_devin_history_parser(&Backend::Devin, &run));
        run.backend = None;
        assert!(run_uses_devin_history_parser(&Backend::Claude, &run));
        run.model = Some("sonnet".to_string());
        assert!(!run_uses_devin_history_parser(&Backend::Devin, &run));
        run.model = None;
        assert!(run_uses_devin_history_parser(&Backend::Devin, &run));
    }

    #[test]
    fn reconciled_devin_run_restores_devin_not_claude_session_id() {
        let mut metadata = SessionMetadata::new(
            "session".to_string(),
            "worktree".to_string(),
            "Devin".to_string(),
            0,
        );
        let mut run = sample_run();
        run.backend = Some(Backend::Devin);
        run.status = RunStatus::Running;
        metadata.runs.push(run);
        reconcile_completed_running_runs(
            &mut metadata,
            42,
            |_| true,
            |_| Some("devin-session".to_string()),
        );
        assert_eq!(metadata.devin_session_id.as_deref(), Some("devin-session"));
        assert_eq!(
            metadata.runs[0].devin_session_id.as_deref(),
            Some("devin-session")
        );
        assert!(metadata.claude_session_id.is_none());
    }

    #[test]
    fn restores_devin_plan_approval_only_after_success() {
        let mut run = sample_run();
        let mut message = sample_assistant_message();
        assert!(should_inject_synthetic_exit_plan(
            &Backend::Devin,
            &run,
            &message
        ));
        run.status = RunStatus::Cancelled;
        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Devin,
            &run,
            &message
        ));
        run.status = RunStatus::Completed;
        inject_synthetic_exit_plan(&Backend::Devin, &run.run_id, &mut message);
        assert_eq!(message.tool_calls[0].input["source"], "devin");
        assert_eq!(message.tool_calls[0].input["plan"], message.content);
        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Devin,
            &run,
            &message
        ));
    }

    #[test]
    fn cancelled_grok_result_is_not_a_successful_result() {
        assert!(jsonl_line_is_cancelled_result(
            r#"{"type":"result","session_id":"s","cancelled":true}"#
        ));
        assert!(jsonl_line_is_cancelled_result(
            r#"{"type": "result", "cancelled": true}"#
        ));
        assert!(!jsonl_line_is_cancelled_result(
            r#"{"type":"result","session_id":"s"}"#
        ));
        assert!(!jsonl_line_is_cancelled_result(
            r#"{"type":"error","error":"rate limit"}"#
        ));
    }

    #[test]
    fn user_message_exposes_effective_provider_metadata() {
        let mut run = sample_run();
        run.custom_profile_name = Some("OpenRouter".to_string());

        let message = user_message_from_run("session-1", &run);

        assert_eq!(message.custom_profile_name.as_deref(), Some("OpenRouter"));
        assert_eq!(message.backend, Some(Backend::Codex));
        assert_eq!(message.model.as_deref(), Some("gpt-5.4"));
    }

    #[test]
    fn antigravity_history_uses_stream_json_parser() {
        let mut run = sample_run();
        run.backend = Some(Backend::Antigravity);
        run.model = Some("antigravity/auto".to_string());
        let lines = vec![
            r#"{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"Hello from Antigravity"}}"#.to_string(),
            r#"{"event":"result","result":{"status":"SUCCESS","response":"Hello from Antigravity"}}"#.to_string(),
        ];

        assert!(run_uses_antigravity_history_parser(
            &Backend::Antigravity,
            &run
        ));
        let message = super::super::antigravity::parse_antigravity_run_to_message(&lines, &run)
            .expect("Antigravity history message");
        assert_eq!(message.content, "Hello from Antigravity");
    }

    fn sample_assistant_message() -> ChatMessage {
        ChatMessage {
            id: "assistant-123".to_string(),
            session_id: "session-123".to_string(),
            role: MessageRole::Assistant,
            content: "Here is the plan".to_string(),
            timestamp: 2,
            tool_calls: vec![],
            content_blocks: vec![ContentBlock::Text {
                text: "Here is the plan".to_string(),
            }],
            cancelled: false,
            plan_approved: false,
            model: None,
            backend: None,
            execution_mode: None,
            thinking_level: None,
            effort_level: None,
            custom_profile_name: None,
            recovered: false,
            usage: None,
        }
    }

    #[test]
    fn completed_jsonl_run_does_not_block_the_next_run() {
        let mut metadata = SessionMetadata::new(
            "session-123".to_string(),
            "worktree-123".to_string(),
            "Test session".to_string(),
            0,
        );
        let mut run = sample_run();
        run.status = RunStatus::Running;
        run.ended_at = None;
        run.assistant_message_id = None;
        metadata.runs.push(run);
        metadata.is_reviewing = true;
        metadata.status_override = Some("review".to_string());

        let reconciled = reconcile_completed_running_runs(
            &mut metadata,
            42,
            |run_id| run_id == "run-123",
            |_| None,
        );

        assert!(reconciled);
        let run = metadata.find_run("run-123").unwrap();
        assert_eq!(run.status, RunStatus::Completed);
        assert_eq!(run.ended_at, Some(42));
        assert!(run.recovered);
        assert!(run.assistant_message_id.is_some());
        assert!(!metadata.is_reviewing);
        assert!(metadata.status_override.is_none());
        assert!(!metadata
            .runs
            .iter()
            .any(|run| run.status == RunStatus::Running));
    }

    #[test]
    fn running_jsonl_without_result_still_blocks_reconciliation() {
        let mut metadata = SessionMetadata::new(
            "session-123".to_string(),
            "worktree-123".to_string(),
            "Test session".to_string(),
            0,
        );
        let mut run = sample_run();
        run.status = RunStatus::Running;
        run.ended_at = None;
        metadata.runs.push(run);

        let reconciled = reconcile_completed_running_runs(&mut metadata, 42, |_| false, |_| None);

        assert!(!reconciled);
        let run = metadata.find_run("run-123").unwrap();
        assert_eq!(run.status, RunStatus::Running);
        assert_eq!(run.ended_at, None);
        assert!(!run.recovered);
    }

    #[test]
    fn orphaned_running_run_no_longer_blocks_the_next_run() {
        let mut metadata = SessionMetadata::new(
            "session-123".to_string(),
            "worktree-123".to_string(),
            "Test session".to_string(),
            0,
        );
        let mut dead = sample_run();
        dead.status = RunStatus::Running;
        dead.ended_at = None;
        dead.assistant_message_id = None;
        dead.pid = Some(111);
        let mut no_pid = dead.clone();
        no_pid.run_id = "run-no-pid".to_string();
        no_pid.pid = None;
        let mut alive = dead.clone();
        alive.run_id = "run-alive".to_string();
        alive.pid = Some(222);
        metadata.runs.extend([dead, no_pid, alive]);

        let changed = mark_orphaned_running_runs_crashed(&mut metadata, 42, |pid| pid == 222);

        assert!(changed);
        for run_id in ["run-123", "run-no-pid"] {
            let run = metadata.find_run(run_id).unwrap();
            assert_eq!(run.status, RunStatus::Crashed);
            assert_eq!(run.ended_at, Some(42));
            assert!(run.recovered);
            assert!(run.assistant_message_id.is_some());
        }
        // A live process (e.g. detached CLI still working) must keep blocking.
        assert_eq!(
            metadata.find_run("run-alive").unwrap().status,
            RunStatus::Running
        );
    }

    #[test]
    fn reconciled_run_preserves_provider_session_context() {
        let mut metadata = SessionMetadata::new(
            "session-123".to_string(),
            "worktree-123".to_string(),
            "Test session".to_string(),
            0,
        );
        let mut run = sample_run();
        run.status = RunStatus::Running;
        metadata.runs.push(run);

        reconcile_completed_running_runs(
            &mut metadata,
            42,
            |_| true,
            |_| Some("claude-session-123".to_string()),
        );

        assert_eq!(
            metadata.claude_session_id.as_deref(),
            Some("claude-session-123")
        );
    }

    #[test]
    fn injects_synthetic_exit_plan_for_completed_opencode_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Opencode,
            &run,
            &msg,
        ));

        inject_synthetic_exit_plan(&Backend::Opencode, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].id, "synthetic-exit-plan-run-123");
    }

    #[test]
    fn injects_synthetic_exit_plan_for_completed_claude_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Claude,
            &run,
            &msg,
        ));

        inject_synthetic_exit_plan(&Backend::Claude, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].id, "synthetic-exit-plan-run-123");
    }

    #[test]
    fn injects_synthetic_exit_plan_for_completed_commandcode_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Commandcode,
            &run,
            &msg,
        ));

        inject_synthetic_exit_plan(&Backend::Commandcode, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].id, "synthetic-exit-plan-run-123");
    }

    #[test]
    fn injects_synthetic_exit_plan_for_completed_pi_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(&Backend::Pi, &run, &msg));

        inject_synthetic_exit_plan(&Backend::Pi, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].id, "synthetic-exit-plan-run-123");
    }

    #[test]
    fn injects_synthetic_exit_plan_for_recovered_kimi_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Kimi,
            &run,
            &msg
        ));

        inject_synthetic_exit_plan(&Backend::Kimi, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].input["source"], "kimi");
        assert_eq!(msg.tool_calls[0].input["plan"], "Here is the plan");
    }

    #[test]
    fn muse_history_uses_msp_parser_and_recovers_plan_tool() {
        let mut run = sample_run();
        run.backend = Some(Backend::Muse);
        run.model = Some("muse/default".to_string());
        run.execution_mode = Some("plan".to_string());
        let lines = vec![
            r#"{"type":"session","session_id":"muse-1"}"#.to_string(),
            r#"{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"itemId":"m","kind":"agentMessage","status":"completed","text":"1. Inspect"}}}"#.to_string(),
            r#"{"type":"result","session_id":"muse-1","cancelled":false}"#.to_string(),
        ];
        assert!(run_uses_muse_history_parser(&Backend::Muse, &run));
        let mut msg = super::super::muse::parse_muse_run_to_message(&lines, &run)
            .expect("Muse history message");
        assert_eq!(msg.content, "1. Inspect");
        assert!(should_inject_synthetic_exit_plan(
            &Backend::Muse,
            &run,
            &msg
        ));
        inject_synthetic_exit_plan(&Backend::Muse, &run.run_id, &mut msg);
        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].input["source"], "muse");
    }

    #[test]
    fn kiro_history_uses_acp_parser_for_agent_message_chunks() {
        // Regression: Kiro runs must route to parse_kiro_run_to_message. The
        // generic parser does not understand ACP session/update frames, so a
        // completed Kiro turn rendered blank ("failed to respond").
        let mut run = sample_run();
        run.backend = Some(Backend::Kiro);
        run.model = Some("kiro/auto".to_string());
        let lines = vec![
            r#"{"session_id":"sess_1","subtype":"init","type":"system"}"#.to_string(),
            r#"{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess_1","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"Reviewed the ","type":"text"}}}}"#.to_string(),
            r#"{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess_1","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"plan.","type":"text"}}}}"#.to_string(),
            r#"{"type":"result","session_id":"sess_1","cancelled":false,"usage":null}"#.to_string(),
        ];
        assert!(run_uses_kiro_history_parser(&Backend::Kiro, &run));
        let msg = super::super::kiro::parse_kiro_run_to_message(&lines, &run)
            .expect("Kiro history message");
        assert_eq!(msg.content, "Reviewed the plan.");
        assert_eq!(msg.backend, Some(Backend::Kiro));
    }

    #[test]
    fn attached_kiro_process_is_not_resumable_after_restart() {
        let mut run = sample_run();
        run.backend = Some(Backend::Kiro);
        assert!(!run_can_resume_process(&Backend::Kiro, &run, true));
        assert!(!run_can_resume_process(&Backend::Kiro, &run, false));
        // Routed by the `kiro/` model prefix alone, still not resumable.
        run.backend = None;
        run.model = Some("kiro/auto".to_string());
        assert!(!run_can_resume_process(&Backend::Claude, &run, true));
        run.backend = Some(Backend::Codex);
        assert!(run_can_resume_process(&Backend::Kiro, &run, true));
        assert!(!run_can_resume_process(&Backend::Kiro, &run, false));
    }

    #[test]
    fn kiro_history_parser_respects_run_backend_before_model_and_session() {
        let mut run = sample_run();
        run.backend = Some(Backend::Kiro);
        run.model = Some("sonnet".to_string());
        assert!(run_uses_kiro_history_parser(&Backend::Claude, &run));
        // A non-Kiro run backend wins over a kiro/ model and Kiro metadata.
        run.backend = Some(Backend::Opencode);
        run.model = Some("kiro/auto".to_string());
        assert!(!run_uses_kiro_history_parser(&Backend::Kiro, &run));
        // Without a run backend the kiro/ model prefix decides.
        run.backend = None;
        assert!(run_uses_kiro_history_parser(&Backend::Claude, &run));
        // A bare `auto` is not Kiro (it collided with OpenCode ids before namespacing).
        run.model = Some("auto".to_string());
        assert!(!run_uses_kiro_history_parser(&Backend::Kiro, &run));
        // Metadata backend is the last fallback.
        run.model = None;
        assert!(run_uses_kiro_history_parser(&Backend::Kiro, &run));
        assert!(!run_uses_kiro_history_parser(&Backend::Claude, &run));
    }

    #[test]
    fn kiro_history_recovers_recorded_tool_calls_with_output() {
        let mut run = sample_run();
        run.backend = Some(Backend::Kiro);
        run.model = Some("kiro/auto".to_string());
        run.execution_mode = Some("build".to_string());
        // Shape of a Kiro run log: init header, persisted session/update frames,
        // then Jean's own result line (the raw prompt reply is not logged).
        let mut lines = vec![
            r#"{"session_id":"sess_kiro_fixture","subtype":"init","type":"system"}"#.to_string(),
        ];
        lines.extend(
            include_str!("fixtures/kiro-acp-turn.jsonl")
                .lines()
                .filter(|line| line.contains(r#""method":"session/update""#))
                .map(str::to_string),
        );
        lines.push(
            r#"{"type":"result","session_id":"sess_kiro_fixture","cancelled":false,"usage":{"input_tokens":1200,"output_tokens":48,"cache_read_input_tokens":900,"cache_creation_input_tokens":16}}"#
                .to_string(),
        );
        let msg = super::super::kiro::parse_kiro_run_to_message(&lines, &run)
            .expect("Kiro history message");
        assert_eq!(msg.id, "assistant-123");
        assert!(msg.content.starts_with("hello.txt was read successfully"));
        assert!(!msg.cancelled);
        assert_eq!(msg.tool_calls.len(), 2);
        assert_eq!(msg.tool_calls[0].id, "toolu_read_hello");
        assert!(msg.tool_calls[0]
            .output
            .as_deref()
            .unwrap()
            .contains("hello from fixture"));
        assert_eq!(msg.tool_calls[1].is_error, Some(true));
        assert_eq!(
            msg.usage.as_ref().map(|usage| usage.input_tokens),
            Some(1200)
        );
        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Kiro,
            &run,
            &msg
        ));
    }

    #[test]
    fn restores_kiro_plan_approval_only_after_success() {
        let mut run = sample_run();
        run.backend = Some(Backend::Kiro);
        let mut message = sample_assistant_message();
        assert!(should_inject_synthetic_exit_plan(
            &Backend::Kiro,
            &run,
            &message
        ));
        run.status = RunStatus::Cancelled;
        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Kiro,
            &run,
            &message
        ));
        run.status = RunStatus::Completed;
        inject_synthetic_exit_plan(&Backend::Kiro, &run.run_id, &mut message);
        assert_eq!(message.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(message.tool_calls[0].input["source"], "kiro");
        assert_eq!(message.tool_calls[0].input["plan"], message.content);
        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Kiro,
            &run,
            &message
        ));
    }

    #[test]
    fn injects_synthetic_exit_plan_for_recovered_antigravity_plan_runs() {
        let run = sample_run();
        let mut msg = sample_assistant_message();

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Antigravity,
            &run,
            &msg
        ));

        inject_synthetic_exit_plan(&Backend::Antigravity, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].input["source"], "antigravity");
        assert_eq!(msg.tool_calls[0].input["plan"], "Here is the plan");
    }

    #[test]
    fn injects_synthetic_exit_plan_for_recovered_grok_plan_runs() {
        let run = sample_run();
        let plan = r#"# Server Migration Plan

## Overview
Move services between instances without downtime.

## Tasks
1. Start instance a on a free port
2. Start instance b on a free port
3. Run transfer and verify both stay healthy

### Testing
- [ ] Smoke both instances
- [ ] Confirm transfer logs are clean
"#;
        let mut msg = ChatMessage {
            content: plan.to_string(),
            ..sample_assistant_message()
        };

        assert!(should_inject_synthetic_exit_plan(
            &Backend::Grok,
            &run,
            &msg
        ));

        inject_synthetic_exit_plan(&Backend::Grok, &run.run_id, &mut msg);

        assert_eq!(msg.tool_calls[0].name, "ExitPlanMode");
        assert_eq!(msg.tool_calls[0].input["source"], "grok");
        assert_eq!(msg.tool_calls[0].input["plan"], plan);
    }

    #[test]
    fn does_not_inject_grok_plan_for_research_preamble() {
        let run = sample_run();
        let msg = ChatMessage {
            content: "I'll draft a full Hermes integration plan with Hermes profiles as a first-class requirement. Gathering Jean's backend patterns first.".to_string(),
            ..sample_assistant_message()
        };

        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Grok,
            &run,
            &msg
        ));
    }

    #[test]
    fn does_not_inject_for_codex_backend() {
        // Codex handles plan events via its own schema-based parser,
        // so no synthetic injection is needed.
        let run = sample_run();
        let msg = sample_assistant_message();

        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Codex,
            &run,
            &msg,
        ));
    }

    #[test]
    fn does_not_inject_when_exit_plan_mode_already_exists() {
        let run = sample_run();
        let mut msg = sample_assistant_message();
        msg.tool_calls.push(ToolCall {
            id: "existing-exit".to_string(),
            name: "ExitPlanMode".to_string(),
            input: serde_json::json!({"plan": "keep existing"}),
            output: None,
            parent_tool_use_id: None,
            is_error: None,
            subagent_usage: None,
        });

        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Opencode,
            &run,
            &msg,
        ));
    }

    #[test]
    fn does_not_inject_for_cursor_when_text_is_not_a_plan() {
        let run = sample_run();
        let msg = ChatMessage {
            content: "Hi — what would you like me to plan?".to_string(),
            ..sample_assistant_message()
        };

        assert!(!should_inject_synthetic_exit_plan(
            &Backend::Cursor,
            &run,
            &msg,
        ));
    }

    #[test]
    fn should_inject_synthetic_enter_plan_always_returns_false() {
        let run = sample_run();
        let msg = sample_assistant_message();

        assert!(!should_inject_synthetic_enter_plan(
            &Backend::Cursor,
            &run,
            &msg,
        ));
    }

    #[test]
    fn inject_synthetic_enter_plan_is_noop_for_cursor() {
        let mut msg = sample_assistant_message();
        let before_tool_count = msg.tool_calls.len();

        inject_synthetic_enter_plan("run-123", &mut msg);

        assert_eq!(msg.tool_calls.len(), before_tool_count);
    }

    #[test]
    fn renderable_window_backfills_past_recent_cancelled_runs() {
        let mut runs = Vec::new();
        for index in 0..3 {
            runs.push(RunEntry {
                run_id: format!("completed-{index}"),
                user_message_id: format!("user-completed-{index}"),
                user_message: format!("completed prompt {index}"),
                started_at: index as u64,
                ended_at: Some(index as u64 + 1),
                ..sample_run()
            });
        }
        for index in 0..10 {
            runs.push(RunEntry {
                run_id: format!("cancelled-{index}"),
                user_message_id: format!("user-cancelled-{index}"),
                user_message: format!("cancelled prompt {index}"),
                started_at: 100 + index as u64,
                ended_at: Some(101 + index as u64),
                status: RunStatus::Cancelled,
                assistant_message_id: None,
                cancelled: true,
                ..sample_run()
            });
        }

        let window = select_renderable_run_window(&runs, Some(10), None, |_, run| {
            run.is_renderable_in_chat_history()
        });

        assert_eq!(window.start_index, 0);
        assert_eq!(window.run_indices, vec![0, 1, 2]);
    }

    #[test]
    fn renderable_window_includes_cancelled_runs_with_assistant_id() {
        let runs = vec![RunEntry {
            run_id: "cancelled-with-assistant".to_string(),
            user_message_id: "user-cancelled".to_string(),
            user_message: "cancelled prompt".to_string(),
            status: RunStatus::Cancelled,
            assistant_message_id: Some("assistant-cancelled".to_string()),
            cancelled: true,
            ..sample_run()
        }];

        let window = select_renderable_run_window(&runs, Some(10), None, |_, run| {
            run.is_renderable_in_chat_history()
        });

        assert_eq!(window.run_indices, vec![0]);
    }

    #[test]
    fn renderable_window_can_include_cancelled_codex_runs_with_persisted_artifacts() {
        let runs = vec![RunEntry {
            run_id: "cancelled-with-artifacts".to_string(),
            user_message_id: "user-cancelled".to_string(),
            user_message: "continue".to_string(),
            status: RunStatus::Cancelled,
            assistant_message_id: None,
            cancelled: true,
            ..sample_run()
        }];

        let window = select_renderable_run_window(&runs, Some(10), None, |_, run| {
            run.is_renderable_in_chat_history() || run.run_id == "cancelled-with-artifacts"
        });

        assert_eq!(window.run_indices, vec![0]);
    }

    #[test]
    fn cancelled_content_keeps_unconsumed_steer_without_duplicates() {
        let run = sample_run();
        // Codex writes its steer on accept; the Claude host writes it only
        // when the CLI consumes it, so "pending" is not on disk at cancel.
        let mut lines = vec![
            r#"{"_run_meta":true}"#.to_string(),
            r#"{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}"#
                .to_string(),
            r#"{"type":"steered_user_message","text":"on disk"}"#.to_string(),
        ];
        let blocks = vec![
            ContentBlock::Text {
                text: "working".to_string(),
            },
            ContentBlock::UserInput {
                text: "on disk".to_string(),
            },
            ContentBlock::UserInput {
                text: "pending".to_string(),
            },
        ];

        let missing = missing_cancelled_content_lines(&lines, "working", &[], &blocks);
        assert_eq!(
            missing,
            vec![serde_json::json!({"type": "steered_user_message", "text": "pending"})]
        );

        lines.extend(missing.iter().map(|l| l.to_string()));
        let message = parse_run_to_message(&lines, &run).unwrap();
        let steers: Vec<&str> = message
            .content_blocks
            .iter()
            .filter_map(|b| match b {
                ContentBlock::UserInput { text } => Some(text.as_str()),
                _ => None,
            })
            .collect();
        assert_eq!(steers, vec!["on disk", "pending"]);

        // Persisting again is a no-op.
        assert!(missing_cancelled_content_lines(&lines, "working", &[], &blocks).is_empty());
    }

    #[test]
    fn parse_run_preserves_steered_user_messages() {
        let run = sample_run();
        let lines = vec![
            r#"{"_run_meta":true}"#.to_string(),
            r#"{"type":"steered_user_message","text":"2"}"#.to_string(),
            r#"{"type":"steered_user_message","text":"3"}"#.to_string(),
            r#"{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}"#
                .to_string(),
        ];

        let message = parse_run_to_message(&lines, &run).unwrap();

        assert!(matches!(
            &message.content_blocks[0],
            ContentBlock::UserInput { text } if text == "2"
        ));
        assert!(matches!(
            &message.content_blocks[1],
            ContentBlock::UserInput { text } if text == "3"
        ));
        assert!(matches!(
            &message.content_blocks[2],
            ContentBlock::Text { text } if text == "done"
        ));
    }

    #[test]
    fn jsonl_tail_completion_requires_host_exit_for_host_backed_runs() {
        let lines = |v: &[&str]| {
            v.iter()
                .map(|l| l.to_string())
                .collect::<Vec<_>>()
                .into_iter()
        };
        let result = r#"{"type":"result","subtype":"success"}"#;
        let exit = r#"{"type":"jean_claude_host_exit","code":0}"#;

        // Plain runs: the first result is enough.
        assert!(jsonl_tail_shows_completion(lines(&[result]), false));
        // Host-backed: a result with a pending steer is not done yet.
        assert!(!jsonl_tail_shows_completion(lines(&[result]), true));
        assert!(jsonl_tail_shows_completion(lines(&[result, exit]), true));
        // Host exited without a result: not completed.
        assert!(!jsonl_tail_shows_completion(lines(&[exit]), true));
    }

    #[test]
    fn parse_run_handles_claude_host_log_without_duplicate_prompt() {
        let run = sample_run();
        // Host-backed Claude run: the host drops the replayed initial prompt
        // and rewrites the steer echo, then adds its own marker lines.
        let lines = vec![
            r#"{"_run_meta":true}"#.to_string(),
            r#"{"type":"jean_claude_host_start"}"#.to_string(),
            r#"{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}"#
                .to_string(),
            r#"{"type":"steered_user_message","text":"also echo"}"#.to_string(),
            r#"{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}"#
                .to_string(),
            r#"{"type":"result","subtype":"success","usage":{"input_tokens":1}}"#.to_string(),
            r#"{"type":"jean_claude_host_exit","code":0}"#.to_string(),
        ];

        let message = parse_run_to_message(&lines, &run).unwrap();

        let user_inputs: Vec<_> = message
            .content_blocks
            .iter()
            .filter_map(|b| match b {
                ContentBlock::UserInput { text } => Some(text.as_str()),
                _ => None,
            })
            .collect();
        assert_eq!(user_inputs, vec!["also echo"]);
        assert!(!message.content.contains(&run.user_message));
        assert!(message.content.contains("working"));
        assert!(message.content.contains("done"));
    }

    #[test]
    fn parse_run_extracts_task_tool_result_from_content_blocks() {
        let run = sample_run();
        let tool_id = "toolu_task_report";
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "message": {
                    "content": [{
                        "type": "tool_use",
                        "id": tool_id,
                        "name": "Task",
                        "input": {
                            "description": "Explore auth",
                            "prompt": "Find how auth works",
                            "subagent_type": "Explore"
                        }
                    }]
                }
            })
            .to_string(),
            serde_json::json!({
                "type": "user",
                "message": {
                    "content": [{
                        "type": "tool_result",
                        "tool_use_id": tool_id,
                        "content": [
                            { "type": "text", "text": "Findings: auth uses JWT middleware." },
                            { "type": "text", "text": "Entry point is `src/auth.rs`." }
                        ]
                    }]
                }
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(msg.tool_calls[0].name, "Task");
        assert_eq!(
            msg.tool_calls[0].output.as_deref(),
            Some("Findings: auth uses JWT middleware.\nEntry point is `src/auth.rs`.")
        );
    }

    #[test]
    fn parse_run_tracks_subagent_usage_from_progress_and_result() {
        let run = sample_run();
        let tool_id = "toolu_agent";
        let task_use = serde_json::json!({
            "type": "assistant",
            "message": {
                "content": [{
                    "type": "tool_use",
                    "id": tool_id,
                    "name": "Agent",
                    "input": { "description": "Research", "prompt": "Look it up" }
                }]
            }
        })
        .to_string();
        let sub_turn = serde_json::json!({
            "type": "assistant",
            "parent_tool_use_id": tool_id,
            "message": { "model": "claude-sonnet-5-5", "content": [{ "type": "text", "text": "ok" }] }
        })
        .to_string();
        let progress = serde_json::json!({
            "type": "system",
            "subtype": "task_progress",
            "tool_use_id": tool_id,
            "usage": { "total_tokens": 29316, "tool_uses": 1, "duration_ms": 4832 }
        })
        .to_string();
        let result = serde_json::json!({
            "type": "user",
            "message": {
                "content": [{ "type": "tool_result", "tool_use_id": tool_id, "content": "done" }]
            },
            "tool_use_result": {
                "status": "completed",
                "totalTokens": 48804,
                "totalToolUseCount": 8,
                "totalDurationMs": 61421,
                "resolvedModel": "claude-opus-5-5"
            }
        })
        .to_string();

        let live = parse_run_to_message(
            &[task_use.clone(), sub_turn.clone(), progress.clone()],
            &run,
        )
        .unwrap();
        assert_eq!(
            live.tool_calls[0].subagent_usage,
            Some(SubagentUsage {
                total_tokens: 29316,
                tool_uses: 1,
                duration_ms: 4832,
                model: Some("claude-sonnet-5-5".to_string())
            })
        );

        let done = parse_run_to_message(&[task_use, sub_turn, progress, result], &run).unwrap();
        assert_eq!(
            done.tool_calls[0].subagent_usage,
            Some(SubagentUsage {
                total_tokens: 48804,
                tool_uses: 8,
                duration_ms: 61421,
                model: Some("claude-opus-5-5".to_string())
            })
        );
    }

    #[test]
    fn parse_run_dedupes_repeated_tool_use_ids() {
        let run = sample_run();
        let question = serde_json::json!({
            "type": "assistant",
            "message": {
                "content": [{
                    "type": "tool_use",
                    "id": "toolu_question",
                    "name": "AskUserQuestion",
                    "input": { "questions": [{ "question": "Which DB?", "options": [] }] }
                }]
            }
        })
        .to_string();
        let lines = vec![question.clone(), question];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.tool_calls.len(), 1);
        let tool_blocks = msg
            .content_blocks
            .iter()
            .filter(|b| matches!(b, ContentBlock::ToolUse { .. }))
            .count();
        assert_eq!(tool_blocks, 1);
    }

    #[test]
    fn parse_run_skips_empty_thinking_blocks() {
        let run = sample_run();
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "message": { "content": [{ "type": "thinking", "thinking": "" }] }
            })
            .to_string(),
            serde_json::json!({
                "type": "assistant",
                "message": { "content": [{ "type": "text", "text": "Hello" }] }
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert!(matches!(
            msg.content_blocks.as_slice(),
            [ContentBlock::Text { text }] if text == "Hello"
        ));
    }

    #[test]
    fn parse_run_extracts_tool_result_from_string_content() {
        let run = sample_run();
        let tool_id = "toolu_read_file";
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "message": {
                    "content": [{
                        "type": "tool_use",
                        "id": tool_id,
                        "name": "Read",
                        "input": { "file_path": "README.md" }
                    }]
                }
            })
            .to_string(),
            serde_json::json!({
                "type": "user",
                "message": {
                    "content": [{
                        "type": "tool_result",
                        "tool_use_id": tool_id,
                        "content": "# Hello\n\nWorld"
                    }]
                }
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.tool_calls.len(), 1);
        assert_eq!(
            msg.tool_calls[0].output.as_deref(),
            Some("# Hello\n\nWorld")
        );
    }

    #[test]
    fn tool_result_content_to_string_handles_shapes() {
        assert_eq!(
            tool_result_content_to_string(&serde_json::json!("plain")),
            "plain"
        );
        assert_eq!(
            tool_result_content_to_string(&serde_json::json!([
                { "type": "text", "text": "a" },
                { "type": "image", "source": {} },
                { "type": "text", "text": "b" }
            ])),
            "a\n[image]\nb"
        );
        assert_eq!(
            tool_result_content_to_string(&serde_json::json!([
                { "type": "image", "source": {} }
            ])),
            "[image]"
        );
        assert_eq!(
            tool_result_content_to_string(&serde_json::json!({ "unexpected": true })),
            ""
        );
    }

    #[test]
    fn tool_result_is_error_only_flags_true() {
        assert_eq!(
            tool_result_is_error(&serde_json::json!({ "is_error": true })),
            Some(true)
        );
        assert_eq!(
            tool_result_is_error(&serde_json::json!({ "is_error": false })),
            None
        );
        assert_eq!(tool_result_is_error(&serde_json::json!({})), None);
    }

    #[test]
    fn parse_run_skips_subagent_text_and_thinking_but_keeps_its_tools() {
        let run = sample_run();
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "parent_tool_use_id": null,
                "message": { "content": [
                    { "type": "text", "text": "Main reply" },
                    { "type": "tool_use", "id": "toolu_task", "name": "Task", "input": {} }
                ]}
            })
            .to_string(),
            serde_json::json!({
                "type": "assistant",
                "parent_tool_use_id": "toolu_task",
                "message": { "content": [
                    { "type": "thinking", "thinking": "subagent thinking" },
                    { "type": "text", "text": "subagent text" },
                    { "type": "tool_use", "id": "toolu_sub_read", "name": "Read", "input": {} }
                ]}
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.content, "Main reply");
        assert!(!msg
            .content_blocks
            .iter()
            .any(|b| matches!(b, ContentBlock::Thinking { .. })));
        assert_eq!(msg.tool_calls.len(), 2);
        assert_eq!(
            msg.tool_calls[1].parent_tool_use_id.as_deref(),
            Some("toolu_task")
        );
    }

    #[test]
    fn parse_run_marks_errored_tool_results() {
        let run = sample_run();
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "message": { "content": [
                    { "type": "tool_use", "id": "toolu_ok", "name": "Bash", "input": {} },
                    { "type": "tool_use", "id": "toolu_bad", "name": "Bash", "input": {} }
                ]}
            })
            .to_string(),
            serde_json::json!({
                "type": "user",
                "message": { "content": [
                    { "type": "tool_result", "tool_use_id": "toolu_ok", "content": "fine" },
                    { "type": "tool_result", "tool_use_id": "toolu_bad", "is_error": true, "content": "exit 1" }
                ]}
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.tool_calls[0].is_error, None);
        assert_eq!(msg.tool_calls[1].is_error, Some(true));
        assert_eq!(msg.tool_calls[1].output.as_deref(), Some("exit 1"));
    }

    #[test]
    fn parse_run_does_not_use_error_results_or_api_errors_as_content() {
        let run = sample_run();
        let error_result = vec![serde_json::json!({
            "type": "result",
            "subtype": "error_max_turns",
            "is_error": true,
            "result": "Reached max turns"
        })
        .to_string()];
        assert_eq!(
            parse_run_to_message(&error_result, &run).unwrap().content,
            ""
        );

        let api_error_after_partial = vec![
            serde_json::json!({
                "type": "assistant",
                "message": { "content": [{ "type": "text", "text": "Partial" }] }
            })
            .to_string(),
            serde_json::json!({
                "type": "assistant",
                "error": "overloaded_error",
                "parent_tool_use_id": null,
                "message": { "content": [{ "type": "text", "text": "API Error: Overloaded" }] }
            })
            .to_string(),
            serde_json::json!({
                "type": "result",
                "subtype": "success",
                "is_error": true,
                "result": "API Error: Overloaded"
            })
            .to_string(),
        ];
        assert_eq!(
            parse_run_to_message(&api_error_after_partial, &run)
                .unwrap()
                .content,
            "Partial"
        );

        let success = vec![serde_json::json!({
            "type": "result",
            "subtype": "success",
            "is_error": false,
            "result": "Done"
        })
        .to_string()];
        assert_eq!(
            parse_run_to_message(&success, &run).unwrap().content,
            "Done"
        );
    }

    #[test]
    fn truncate_run_output_keeps_only_meta_header() {
        let file = tempfile::NamedTempFile::new().unwrap();
        std::fs::write(
            file.path(),
            "{\"_run_meta\":true,\"run_id\":\"r1\"}\nNo conversation found with session ID: abc\n",
        )
        .unwrap();

        truncate_run_output_to_header(file.path()).unwrap();

        assert_eq!(
            std::fs::read_to_string(file.path()).unwrap(),
            "{\"_run_meta\":true,\"run_id\":\"r1\"}\n"
        );
    }

    #[test]
    fn parse_run_drops_unavailable_ask_user_question_errors() {
        let run = sample_run();
        let tool_id = "toolu_unavailable_question";
        let lines = vec![
            serde_json::json!({
                "type": "assistant",
                "message": {
                    "content": [{
                        "type": "tool_use",
                        "id": tool_id,
                        "name": "AskUserQuestion",
                        "input": {
                            "questions": "[{\"question\":\"Pick one\",\"options\":[{\"label\":\"A\"}]}]"
                        }
                    }]
                }
            })
            .to_string(),
            serde_json::json!({
                "type": "user",
                "message": {
                    "content": [{
                        "type": "tool_result",
                        "tool_use_id": tool_id,
                        "is_error": true,
                        "content": "<tool_use_error>Error: No such tool available: AskUserQuestion. AskUserQuestion exists but is not enabled in this context. Use one of the available tools instead.</tool_use_error>"
                    }]
                }
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert!(msg.tool_calls.is_empty());
        assert!(msg.content_blocks.is_empty());
    }

    #[test]
    fn parse_run_skips_claude_compaction_summary_text() {
        let run = RunEntry {
            run_id: "run-compact".to_string(),
            user_message_id: "user-compact".to_string(),
            user_message: "continue".to_string(),
            model: Some("claude-sonnet-4-6".to_string()),
            execution_mode: Some("yolo".to_string()),
            thinking_level: None,
            effort_level: None,
            backend: Some(Backend::Claude),
            custom_profile_name: None,
            started_at: 1,
            ended_at: Some(2),
            status: RunStatus::Cancelled,
            assistant_message_id: Some("assistant-compact".to_string()),
            cancelled: true,
            provider_rejected: false,
            recovered: false,
            claude_session_id: None,
            pid: None,
            usage: None,
            codex_thread_id: None,
            codex_turn_id: None,
            opencode_turn: None,
            cursor_chat_id: None,
            grok_session_id: None,
            kimi_session_id: None,
            devin_session_id: None,
            kiro_session_id: None,
            antigravity_session_id: None,
            muse_session_id: None,
            checkpoint_id: None,
        };

        let lines = vec![
            r#"{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":170298}}"#.to_string(),
            serde_json::json!({
                "type": "assistant",
                "message": {
                    "content": [{
                        "type": "text",
                        "text": "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n- old compacted work\n\nContinue the conversation from where it left off without asking the user any further questions."
                    }]
                }
            })
            .to_string(),
            serde_json::json!({
                "type": "assistant",
                "message": {
                    "content": [{
                        "type": "text",
                        "text": "Actual partial response."
                    }]
                }
            })
            .to_string(),
        ];

        let msg = parse_run_to_message(&lines, &run).unwrap();

        assert_eq!(msg.content, "Actual partial response.");
        assert_eq!(msg.content_blocks.len(), 1);
        assert!(matches!(
            &msg.content_blocks[0],
            ContentBlock::Text { text } if text == "Actual partial response."
        ));
    }
}

/// Mark any running run for this session as cancelled (called by cancel_process)
/// This is called synchronously when the user cancels, before emitting chat:cancelled event.
/// This ensures the metadata is updated immediately, not after tail_claude_output times out.
pub fn mark_running_run_cancelled(app: &tauri::AppHandle, session_id: &str) -> Result<(), String> {
    let mut metadata = match load_metadata(app, session_id)? {
        Some(m) => m,
        None => return Ok(()), // No metadata = nothing to cancel
    };

    let now = now_timestamp();
    let mut modified = false;

    for run in &mut metadata.runs {
        if run.status == RunStatus::Running {
            run.status = RunStatus::Cancelled;
            run.ended_at = Some(now);
            run.cancelled = true;
            // Set a placeholder assistant_message_id so this run is NOT treated
            // as undo_send during the race window between this immediate metadata
            // write and the deferred run_log_writer.cancel() in commands.rs.
            // The command handler will overwrite with the real ID (or None for
            // instant cancel with no content).
            run.assistant_message_id = Some(format!("pending-{}", run.run_id));
            modified = true;
            log::trace!(
                "Marked run {} as cancelled for session {}",
                run.run_id,
                session_id
            );
        }
    }

    if modified {
        save_metadata(app, &metadata)?;
    }

    Ok(())
}

/// Persist partial assistant content to the latest cancelled run's JSONL file.
/// Called by the frontend when a stream is cancelled but partial content was visible.
/// This ensures the content survives app reload (the command handler may not have
/// finished writing the synthetic JSONL line yet).
pub fn persist_partial_cancelled_content(
    app: &tauri::AppHandle,
    session_id: &str,
    content: &str,
    tool_calls: &[ToolCall],
    content_blocks: &[ContentBlock],
) -> Result<(), String> {
    let metadata = match load_metadata(app, session_id)? {
        Some(m) => m,
        None => return Err("No metadata for session".to_string()),
    };

    // Find the latest cancelled run
    let run = metadata
        .runs
        .iter()
        .rev()
        .find(|r| r.status == RunStatus::Cancelled)
        .ok_or("No cancelled run found")?;

    let path = get_run_log_path(app, session_id, &run.run_id)?;
    let existing_lines = read_run_log(app, session_id, &run.run_id).unwrap_or_default();
    let missing_lines =
        missing_cancelled_content_lines(&existing_lines, content, tool_calls, content_blocks);

    if missing_lines.is_empty() {
        log::trace!(
            "JSONL already in sync with frontend payload for session {session_id}, skipping persist"
        );
        return Ok(());
    }

    let mut file = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&path)
        .map_err(|e| format!("Failed to open run log for partial content: {e}"))?;
    for line in &missing_lines {
        writeln!(file, "{line}").map_err(|e| format!("Failed to write partial content: {e}"))?;
    }
    file.flush()
        .map_err(|e| format!("Failed to flush partial content: {e}"))?;

    log::trace!(
        "Reconciled partial cancelled content for session {session_id} \
         (appended {} lines; total payload: {} chars, {} blocks, {} tool calls)",
        missing_lines.len(),
        content.len(),
        content_blocks.len(),
        tool_calls.len(),
    );
    Ok(())
}

/// JSONL lines to append so the cancelled run log holds everything the
/// frontend showed when the user cancelled.
///
/// The frontend's streaming view is authoritative: the backend's incremental
/// writes can lag behind it (web access), and older Claude hosts wrote a steer
/// only when the CLI consumed it, so a steer cancelled before that point
/// exists only in the frontend. Only the pieces the disk is missing
/// are returned. parse_run_to_message() accumulates tool calls and text across
/// assistant lines, so appending does not duplicate.
fn missing_cancelled_content_lines(
    existing_lines: &[String],
    content: &str,
    tool_calls: &[ToolCall],
    content_blocks: &[ContentBlock],
) -> Vec<serde_json::Value> {
    let mut existing_tool_use_ids: std::collections::HashSet<String> =
        std::collections::HashSet::new();
    let mut existing_tool_result_ids: std::collections::HashSet<String> =
        std::collections::HashSet::new();
    // Steer texts on disk, with counts: the same text can be steered twice.
    let mut existing_steers: std::collections::HashMap<String, usize> =
        std::collections::HashMap::new();
    let mut existing_has_text = false;

    for line in existing_lines {
        let msg: serde_json::Value = match serde_json::from_str(line) {
            Ok(m) => m,
            Err(_) => continue,
        };
        let msg_type = msg.get("type").and_then(|v| v.as_str()).unwrap_or("");
        if msg_type == "steered_user_message" {
            if let Some(text) = msg.get("text").and_then(|v| v.as_str()) {
                *existing_steers.entry(text.to_string()).or_default() += 1;
            }
            continue;
        }
        let blocks = msg
            .get("message")
            .and_then(|m| m.get("content"))
            .and_then(|c| c.as_array());
        let Some(blocks) = blocks else { continue };
        for block in blocks {
            let block_type = block.get("type").and_then(|v| v.as_str()).unwrap_or("");
            match (msg_type, block_type) {
                ("assistant", "tool_use") => {
                    if let Some(id) = block.get("id").and_then(|v| v.as_str()) {
                        existing_tool_use_ids.insert(id.to_string());
                    }
                }
                ("assistant", "text") => {
                    let text = block.get("text").and_then(|v| v.as_str()).unwrap_or("");
                    if !text.trim().is_empty() && !is_claude_compaction_summary_text(text) {
                        existing_has_text = true;
                    }
                }
                ("user", "tool_result") => {
                    if let Some(id) = block.get("tool_use_id").and_then(|v| v.as_str()) {
                        existing_tool_result_ids.insert(id.to_string());
                    }
                }
                _ => {}
            }
        }
    }

    let needs_text = !existing_has_text
        && !content.trim().is_empty()
        && !is_claude_compaction_summary_text(content);

    let mut lines: Vec<serde_json::Value> = Vec::new();
    // Blocks for the next synthetic assistant line. Flushed before each
    // missing steer so the steer keeps its place in the stream order.
    let mut blocks: Vec<serde_json::Value> = Vec::new();
    let mut has_new_assistant_content = false;
    let mut wrote_text = !needs_text;
    let flush = |blocks: &mut Vec<serde_json::Value>,
                 has_new: &mut bool,
                 lines: &mut Vec<serde_json::Value>| {
        if *has_new {
            lines.push(serde_json::json!({
                "type": "assistant",
                "message": { "content": std::mem::take(blocks) }
            }));
        }
        blocks.clear();
        *has_new = false;
    };

    for cb in content_blocks {
        match cb {
            ContentBlock::Text { text } => {
                if !wrote_text
                    && !text.trim().is_empty()
                    && !is_claude_compaction_summary_text(text)
                {
                    blocks.push(serde_json::json!({"type": "text", "text": text}));
                    wrote_text = true;
                    has_new_assistant_content = true;
                }
            }
            ContentBlock::ToolUse { tool_call_id } => {
                if existing_tool_use_ids.contains(tool_call_id) {
                    continue;
                }
                let (name, input) = tool_calls
                    .iter()
                    .find(|t| t.id == *tool_call_id)
                    .map(|tc| (tc.name.as_str(), tc.input.clone()))
                    .unwrap_or(("", serde_json::Value::Null));
                blocks.push(serde_json::json!({
                    "type": "tool_use",
                    "id": tool_call_id,
                    "name": name,
                    "input": input
                }));
                has_new_assistant_content = true;
            }
            ContentBlock::Thinking { thinking } => {
                // Rides along with new content only, so a cancel with nothing
                // else missing does not duplicate thinking already on disk.
                blocks.push(serde_json::json!({"type": "thinking", "thinking": thinking}));
            }
            ContentBlock::UserInput { text } => {
                if let Some(count) = existing_steers.get_mut(text).filter(|c| **c > 0) {
                    *count -= 1;
                    continue;
                }
                flush(&mut blocks, &mut has_new_assistant_content, &mut lines);
                lines.push(serde_json::json!({"type": "steered_user_message", "text": text}));
            }
        }
    }

    // Tool calls without a matching ToolUse block in the payload.
    for tc in tool_calls {
        if existing_tool_use_ids.contains(&tc.id)
            || content_blocks.iter().any(
                |cb| matches!(cb, ContentBlock::ToolUse { tool_call_id } if *tool_call_id == tc.id),
            )
        {
            continue;
        }
        blocks.push(serde_json::json!({
            "type": "tool_use",
            "id": tc.id,
            "name": tc.name,
            "input": tc.input
        }));
        has_new_assistant_content = true;
    }

    // Text the disk needs but no Text block carried (e.g. text-only payload).
    if !wrote_text {
        blocks.push(serde_json::json!({"type": "text", "text": content}));
        has_new_assistant_content = true;
    }
    flush(&mut blocks, &mut has_new_assistant_content, &mut lines);

    // Tool results the disk is missing, as user lines so parse_run_to_message()
    // can attach outputs to their tool calls.
    for tc in tool_calls {
        if tc.output.is_none() || existing_tool_result_ids.contains(&tc.id) {
            continue;
        }
        lines.push(serde_json::json!({
            "type": "user",
            "message": {
                "content": [{
                    "type": "tool_result",
                    "tool_use_id": tc.id,
                    "content": tc.output.as_deref().unwrap_or("")
                }]
            }
        }));
    }

    lines
}

// ============================================================================
// Recovery Functions
// ============================================================================

/// Info about a recovered run
#[derive(Debug, Clone, serde::Serialize)]
pub struct RecoveredRun {
    pub session_id: String,
    pub worktree_id: String,
    pub run_id: String,
    pub user_message: String,
    /// True if the process is still running and can be resumed
    pub resumable: bool,
    /// Execution mode of the run (plan/build/yolo) for UI status restoration
    pub execution_mode: Option<String>,
    /// Unix timestamp (seconds) when the run started — used to restore elapsed time on reload
    pub started_at: u64,
}

/// Check for and recover incomplete runs across all sessions: runs a crash
/// left unfinished, and runs whose detached process is still alive. Only
/// sessions the run-state index marks unfinished are read. Blocking.
pub fn recover_incomplete_runs(app: &tauri::AppHandle) -> Result<Vec<RecoveredRun>, String> {
    let unfinished = super::run_state_index::unfinished_session_ids(app)?;
    recover_incomplete_runs_for(app, unfinished)
}

/// Same repair as [`recover_incomplete_runs`], limited to the given sessions.
/// Idempotent: a repaired session is left unchanged by a second pass.
///
/// Each session is read, judged, and written under its metadata lock, and the
/// registry is re-checked inside that lock. A resume tail that finishes in
/// the gap between an unlocked read and this write would otherwise have its
/// completed run overwritten as crashed.
pub fn recover_incomplete_runs_for(
    app: &tauri::AppHandle,
    session_ids: Vec<String>,
) -> Result<Vec<RecoveredRun>, String> {
    let mut recovered = Vec::new();

    for session_id in session_ids {
        // Sessions with active process/cancel-flag registrations are currently
        // being managed by send_chat_message or a resume tail. Without this
        // guard a client refresh would mark an already-tailed run as Resumable
        // and resume_session would start a second tail from the beginning of
        // the file, duplicating every event.
        if super::registry::is_session_actively_managed(&session_id) {
            continue;
        }
        // Cheap unlocked pre-check so sessions with nothing to repair are not
        // rewritten. One unreadable session must not block the others.
        match load_metadata(app, &session_id) {
            Ok(Some(metadata))
                if metadata
                    .runs
                    .iter()
                    .any(|run| matches!(run.status, RunStatus::Running | RunStatus::Resumable)) => {
            }
            Ok(_) => continue,
            Err(e) => {
                log::warn!("Skipping run recovery for session {session_id}: {e}");
                continue;
            }
        }

        let repaired = with_existing_metadata_mut(app, &session_id, |metadata| {
            if super::registry::is_session_actively_managed(&session_id) {
                return Vec::new();
            }
            repair_session_runs(app, &session_id, metadata)
        });
        match repaired {
            Ok(runs) => recovered.extend(runs),
            Err(e) => log::warn!("Failed to save recovered runs for session {session_id}: {e}"),
        }
    }

    if !recovered.is_empty() {
        log::trace!("Recovered {} run(s) from previous session", recovered.len());
    }

    Ok(recovered)
}

/// Settle every unfinished run of one session, with the lock held by the
/// caller. Returns what changed so startup can resume the resumable ones.
fn repair_session_runs(
    app: &tauri::AppHandle,
    session_id: &str,
    metadata: &mut SessionMetadata,
) -> Vec<RecoveredRun> {
    use super::detached::is_process_alive;

    let mut recovered = Vec::new();
    let metadata_backend = metadata.backend.clone();
    let worktree_id = metadata.worktree_id.clone();

    for run in &mut metadata.runs {
        // Handle both Running (normal crash recovery) and Resumable (stale from
        // a previous recovery that never completed — e.g. app crashed twice)
        if run.status == RunStatus::Running || run.status == RunStatus::Resumable {
            let process_alive = run.pid.map(is_process_alive).unwrap_or(false);

            if run_can_resume_process(&metadata_backend, run, process_alive) {
                run.status = RunStatus::Resumable;

                recovered.push(RecoveredRun {
                    session_id: session_id.to_string(),
                    worktree_id: worktree_id.clone(),
                    run_id: run.run_id.clone(),
                    user_message: run.user_message.clone(),
                    resumable: true,
                    execution_mode: run.execution_mode.clone(),
                    started_at: run.started_at,
                });

                log::trace!(
                    "Found resumable run: {} in session {} (PID: {:?})",
                    run.run_id,
                    session_id,
                    run.pid
                );
            } else {
                // No resumable process - check if the run completed successfully.
                // A Grok cancel marker is `type:result` plus `cancelled:true`.
                // That is not a successful completion: keep the partial reply
                // and mark the run cancelled instead of "content was not captured".
                let completed = jsonl_has_result_line(app, session_id, &run.run_id);
                let cancelled_result =
                    !completed && jsonl_has_cancelled_result_line(app, session_id, &run.run_id);

                if completed {
                    run.status = RunStatus::Completed;
                    metadata.is_reviewing = false;
                    if metadata.status_override.as_deref() == Some("review") {
                        metadata.status_override = None;
                    }

                    // Recover the provider-owned session id from JSONL so a
                    // turn that completed while Jean was closed keeps its context.
                    if let Some(sid) = extract_session_id_from_jsonl(app, session_id, &run.run_id) {
                        if run_uses_devin_history_parser(&metadata_backend, run) {
                            run.devin_session_id = Some(sid.clone());
                            metadata.devin_session_id = Some(sid);
                        } else if run.backend.as_ref().unwrap_or(&metadata_backend)
                            == &Backend::Kimi
                        {
                            run.kimi_session_id = Some(sid.clone());
                            metadata.kimi_session_id = Some(sid);
                        } else if run.backend.as_ref().unwrap_or(&metadata_backend)
                            == &Backend::Muse
                        {
                            run.muse_session_id = Some(sid.clone());
                            metadata.muse_session_id = Some(sid);
                        } else if run.claude_session_id.is_none() {
                            run.claude_session_id = Some(sid.clone());
                            metadata.claude_session_id = Some(sid);
                        }
                    }
                } else if run.opencode_turn.is_some() && cfg!(unix) {
                    // The OpenCode 2.x server runs the turn and outlives Jean
                    // on Unix; resume_session re-attaches to it.
                    run.status = RunStatus::Resumable;
                    recovered.push(RecoveredRun {
                        session_id: session_id.to_string(),
                        worktree_id: worktree_id.clone(),
                        run_id: run.run_id.clone(),
                        user_message: run.user_message.clone(),
                        resumable: true,
                        execution_mode: run.execution_mode.clone(),
                        started_at: run.started_at,
                    });
                    continue;
                } else if run.codex_thread_id.is_some() {
                    // Codex sessions can be resumed via thread/resume even after
                    // Jean crashes — threads are persisted to disk by app-server.
                    // Mark as Resumable so resume_session can recover them.
                    run.status = RunStatus::Resumable;

                    recovered.push(RecoveredRun {
                        session_id: session_id.to_string(),
                        worktree_id: worktree_id.clone(),
                        run_id: run.run_id.clone(),
                        user_message: run.user_message.clone(),
                        resumable: true,
                        execution_mode: run.execution_mode.clone(),
                        started_at: run.started_at,
                    });

                    log::trace!(
                        "Found resumable Codex run: {} in session {} (thread_id: {:?})",
                        run.run_id,
                        session_id,
                        run.codex_thread_id
                    );
                    continue;
                } else if cancelled_result {
                    run.status = RunStatus::Cancelled;
                    run.cancelled = true;
                } else {
                    run.status = RunStatus::Crashed;
                }
                if run.ended_at.is_none() {
                    run.ended_at = Some(now_timestamp());
                }
                run.recovered = true;
                if run.assistant_message_id.is_none() {
                    run.assistant_message_id = Some(Uuid::new_v4().to_string());
                }

                recovered.push(RecoveredRun {
                    session_id: session_id.to_string(),
                    worktree_id: worktree_id.clone(),
                    run_id: run.run_id.clone(),
                    user_message: run.user_message.clone(),
                    resumable: false,
                    execution_mode: run.execution_mode.clone(),
                    started_at: run.started_at,
                });

                log::trace!(
                    "Recovered {} run: {} in session {} (user message: {})",
                    if completed { "completed" } else { "crashed" },
                    run.run_id,
                    session_id,
                    run.user_message.chars().take(50).collect::<String>()
                );
            }
        }
    }

    recovered
}

/// Whether any session has an unfinished OpenCode 2.x turn. While one
/// exists, Jean keeps the OpenCode server running across a restart.
pub fn has_incomplete_opencode_turns(app: &tauri::AppHandle) -> bool {
    let Ok(session_ids) = super::run_state_index::unfinished_session_ids(app) else {
        return false;
    };
    session_ids.into_iter().any(|session_id| {
        let Ok(Some(metadata)) = load_metadata(app, &session_id) else {
            return false;
        };
        metadata.runs.iter().any(|run| {
            run.opencode_turn.is_some()
                && matches!(run.status, RunStatus::Running | RunStatus::Resumable)
        })
    })
}

/// Check if a run's JSONL file contains a "type":"result" line,
/// indicating the CLI process completed successfully (vs crashing).
/// Host-backed Claude runs also need the host exit marker: a pending steer
/// can start another turn after a `result`.
pub fn jsonl_has_result_line(app: &tauri::AppHandle, session_id: &str, run_id: &str) -> bool {
    let session_dir = match get_session_dir(app, session_id) {
        Ok(d) => d,
        Err(_) => return false,
    };
    let jsonl_path = session_dir.join(format!("{run_id}.jsonl"));
    let file = match File::open(&jsonl_path) {
        Ok(f) => f,
        Err(_) => return false,
    };

    // The Claude host writes its start marker right after the `_run_meta` header.
    let host_backed = BufReader::new(&file)
        .lines()
        .take(2)
        .map_while(Result::ok)
        .any(|line| {
            super::claude_host::host_marker_type(&line) == Some(super::claude_host::HOST_START_TYPE)
        });

    // Read from the end — the result line is always the last line.
    // For efficiency, read the last 8KB which is more than enough for the result JSON.
    use std::io::{Seek, SeekFrom};
    let mut file = file;
    let file_len = file.metadata().map(|m| m.len()).unwrap_or(0);
    let _ = file.seek(SeekFrom::End(-(file_len.min(8192) as i64)));
    let tail = BufReader::new(file).lines().map_while(Result::ok);
    jsonl_tail_shows_completion(tail, host_backed)
}

fn jsonl_tail_shows_completion(lines: impl Iterator<Item = String>, host_backed: bool) -> bool {
    // Prefer error over result: legacy Grok ACP hosts wrote both, and salvaging
    // those as completed produced empty "content was not captured" runs (#580).
    // A cancelled result is not success either — see jsonl_line_is_cancelled_result.
    let mut has_result = false;
    let mut has_error = false;
    let mut host_exited = false;
    for line in lines {
        if jsonl_line_is_cancelled_result(&line) {
            continue;
        }
        if super::claude_host::host_marker_type(&line) == Some(super::claude_host::HOST_EXIT_TYPE) {
            host_exited = true;
            continue;
        }
        // Compact JSON from serde_json::json! uses no space after `:`.
        if line.contains("\"type\":\"error\"") {
            has_error = true;
        }
        if line.contains("\"type\":\"result\"") {
            has_result = true;
        }
    }
    has_result && !has_error && (host_exited || !host_backed)
}

/// True when the run log ends in a Grok/Kimi cancel marker rather than success.
pub fn jsonl_has_cancelled_result_line(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> bool {
    let session_dir = match get_session_dir(app, session_id) {
        Ok(d) => d,
        Err(_) => return false,
    };
    let jsonl_path = session_dir.join(format!("{run_id}.jsonl"));
    let file = match File::open(&jsonl_path) {
        Ok(f) => f,
        Err(_) => return false,
    };
    let file_len = file.metadata().map(|m| m.len()).unwrap_or(0);
    let reader = if file_len > 8192 {
        use std::io::{Seek, SeekFrom};
        let mut f = file;
        let _ = f.seek(SeekFrom::End(-8192));
        BufReader::new(f)
    } else {
        BufReader::new(file)
    };
    let mut saw_cancelled = false;
    let mut saw_success = false;
    for line in reader.lines().flatten() {
        if jsonl_line_is_cancelled_result(&line) {
            saw_cancelled = true;
        } else if line.contains("\"type\":\"result\"") {
            saw_success = true;
        }
    }
    saw_cancelled && !saw_success
}

/// Cancel markers are compact (`"cancelled":true`) or pretty (`"cancelled": true`).
pub(crate) fn jsonl_line_is_cancelled_result(line: &str) -> bool {
    if !line.contains("\"type\":\"result\"") && !line.contains("\"type\": \"result\"") {
        return false;
    }
    line.contains("\"cancelled\":true")
        || line.contains("\"cancelled\": true")
        || line.contains("\"canceled\":true")
        || line.contains("\"canceled\": true")
}

/// Extract the provider session ID from a run's JSONL file.
/// Looks for the `"session_id"` field in the result line (last ~8KB of file).
/// Returns None if the file doesn't exist, can't be read, or has no session ID.
pub fn extract_session_id_from_jsonl(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> Option<String> {
    let session_dir = get_session_dir(app, session_id).ok()?;
    let jsonl_path = session_dir.join(format!("{run_id}.jsonl"));
    let file = File::open(&jsonl_path).ok()?;

    // Read from the end — the session_id is typically in the result line near EOF.
    let file_len = file.metadata().map(|m| m.len()).unwrap_or(0);
    let reader = if file_len > 8192 {
        use std::io::{Seek, SeekFrom};
        let mut f = file;
        let _ = f.seek(SeekFrom::End(-8192));
        BufReader::new(f)
    } else {
        BufReader::new(file)
    };

    last_backend_session_id(reader)
}

/// Last non-empty `session_id` in run JSONL lines, ignoring Jean's run header.
fn last_backend_session_id(reader: impl BufRead) -> Option<String> {
    let mut last_session_id = None;
    for line in reader.lines().map_while(Result::ok) {
        let Ok(val) = serde_json::from_str::<serde_json::Value>(&line) else {
            continue;
        };
        // The run header carries Jean's own session id, never a backend resume id.
        if val.get("_run_meta").is_some() {
            continue;
        }
        if let Some(sid) = val.get("session_id").and_then(|v| v.as_str()) {
            if !sid.is_empty() {
                last_session_id = Some(sid.to_string());
            }
        }
    }
    last_session_id
}

/// Find all runs with status = Running (incomplete runs that need recovery)
#[allow(dead_code)]
pub fn find_incomplete_runs(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<RunEntry>, String> {
    let metadata = match load_metadata(app, session_id)? {
        Some(m) => m,
        None => return Ok(vec![]),
    };

    let incomplete: Vec<RunEntry> = metadata
        .runs
        .into_iter()
        .filter(|r| r.status == RunStatus::Running)
        .collect();

    Ok(incomplete)
}

/// Mark a run as crashed and recovered
#[allow(dead_code)]
pub fn mark_run_as_crashed(
    app: &tauri::AppHandle,
    session_id: &str,
    run_id: &str,
) -> Result<(), String> {
    let mut metadata = load_metadata(app, session_id)?
        .ok_or_else(|| format!("Metadata not found for session: {session_id}"))?;

    let now = now_timestamp();

    if let Some(run) = metadata.find_run_mut(run_id) {
        run.status = RunStatus::Crashed;
        run.ended_at = Some(now);
        run.recovered = true;
        run.assistant_message_id = Some(Uuid::new_v4().to_string());
    }

    save_metadata(app, &metadata)?;
    Ok(())
}

// ============================================================================
// Cleanup Functions
// ============================================================================

/// Delete all JSONL files for a session (called when deleting session)
#[allow(dead_code)]
pub fn delete_run_logs(app: &tauri::AppHandle, session_id: &str) -> Result<usize, String> {
    let session_dir = get_session_dir(app, session_id)?;

    let mut deleted = 0;

    if session_dir.exists() {
        for entry in fs::read_dir(&session_dir)
            .map_err(|e| format!("Failed to read session directory: {e}"))?
            .flatten()
        {
            let path = entry.path();
            if path.extension().is_some_and(|ext| ext == "jsonl") {
                fs::remove_file(&path).map_err(|e| format!("Failed to delete run log: {e}"))?;
                deleted += 1;
            }
        }
    }

    Ok(deleted)
}

// ============================================================================
// Utility Functions
// ============================================================================

fn now_timestamp() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs()
}
