//! Kiro CLI execution engine.
//!
//! Uses Kiro's ACP server (`kiro-cli acp --agent-engine=v3`) so Jean can render
//! streamed text and tool lifecycle events in the shared chat UI. This is the
//! attached ACP path. Every update is persisted before it is emitted.
//!
//! ACP V3 rules honored here:
//! - Turn completion is signaled by the `session/prompt` response (its
//!   `stopReason`), NOT any `TurnEnd` update.
//! - V3 does not persist cwd/mcpServers/additionalDirectories; re-send them on
//!   every `session/load`. Register the session/update handler before load.
//! - Unknown `sessionUpdate` values and `_meta` siblings are ignored.

use super::kiro_protocol;
use super::types::{ChatMessage, ContentBlock, MessageRole, RunEntry, ToolCall, UsageData};
use crate::http_server::EmitExt;
use serde_json::Value;
use std::io::{BufRead, BufReader, Write};
use std::path::Path;
use std::process::{Child, ChildStdin, ChildStdout, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Arc};
use std::time::{Duration, Instant};
use tauri::AppHandle;

#[derive(Debug, Clone, PartialEq)]
pub(crate) enum KiroStreamItem {
    Text(String),
    Thinking(String),
    ToolStart {
        id: String,
        name: String,
        input: Value,
        output: Option<String>,
        status: Option<String>,
    },
    ToolUpdate {
        id: String,
        name: Option<String>,
        input: Option<Value>,
        output: Option<String>,
        status: Option<String>,
    },
}

pub struct KiroResponse {
    pub content: String,
    pub session_id: String,
    pub tool_calls: Vec<ToolCall>,
    pub content_blocks: Vec<ContentBlock>,
    pub cancelled: bool,
    pub usage: Option<UsageData>,
}

pub struct KiroExecutionOptions<'a> {
    pub app: &'a AppHandle,
    pub jean_session_id: &'a str,
    pub worktree_id: &'a str,
    pub working_dir: &'a Path,
    pub mcp_config: Option<&'a str>,
    pub output_file: &'a Path,
    pub existing_kiro_session_id: Option<&'a str>,
    pub model: Option<&'a str>,
    pub execution_mode: Option<&'a str>,
    pub effort_level: Option<&'a str>,
    pub agent: Option<&'a str>,
    pub message: &'a str,
    pub system_prompt: Option<&'a str>,
    pub pid_callback: Option<Box<dyn FnOnce(u32) + Send>>,
}

/// Map Jean execution modes to Kiro ACP permission modes.
/// plan = read-only planning, build = implement + edit, yolo = autonomous.
/// Map a Jean execution mode to a Kiro ACP `mode` selector value.
///
/// Kiro's advertised modes are workflow/agent presets, not permission levels:
/// `plan` (read-only), `vibe` (default general coding), `autonomous`
/// (full-autonomy), plus spec/bug-fix/review agents. Jean's plan/build/yolo map
/// onto the closest: plan->plan, yolo->autonomous, everything else->vibe. The
/// returned value is still validated against what the session advertises, and
/// falls back gracefully if a build of Kiro renames these.
pub(crate) fn kiro_permission_mode(mode: Option<&str>) -> &'static str {
    match mode.unwrap_or("build") {
        "plan" => "plan",
        "yolo" => "autonomous",
        _ => "vibe",
    }
}

/// Resolve the value for the single `mode` selector that Kiro advertises.
///
/// A user-selected agent and the execution mode compete for the same `mode`
/// selector (ACP V3 folds `/agent` into "Change the advertised mode" - see
/// https://kiro.dev/docs/cli/v3/acp-migration/), so the agent wins when the
/// user picked one. A missing, empty, or "default" sentinel agent means "no
/// override": fall back to the execution-mode-derived mode. The returned value
/// is still validated against what the session advertises by the caller, so an
/// un-advertised agent name is logged and skipped rather than forced.
fn resolved_mode(agent: Option<&str>, execution_mode: Option<&str>) -> String {
    agent
        .map(str::trim)
        .filter(|a| !a.is_empty() && *a != "default")
        .map(str::to_string)
        .unwrap_or_else(|| kiro_permission_mode(execution_mode).to_string())
}

fn kiro_model(model: Option<&str>) -> Option<&str> {
    model
        .and_then(|value| value.strip_prefix("kiro/").or(Some(value)))
        .filter(|value| !value.is_empty() && *value != "default")
}

fn update_from_message(value: &Value) -> Option<&Value> {
    if value.get("method").and_then(Value::as_str) != Some("session/update") {
        return None;
    }
    value.get("params").and_then(|params| params.get("update"))
}

fn text_content(value: &Value) -> Option<String> {
    if let Some(text) = value.as_str() {
        return Some(text.to_string());
    }
    if let Some(text) = value.get("text").and_then(Value::as_str) {
        return Some(text.to_string());
    }
    value.as_array().map(|items| {
        items
            .iter()
            .filter_map(|item| {
                item.get("content")
                    .and_then(|content| content.get("text"))
                    .and_then(Value::as_str)
                    .or_else(|| item.get("text").and_then(Value::as_str))
            })
            .collect::<Vec<_>>()
            .join("\n")
    })
}

fn tool_output(update: &Value) -> Option<String> {
    update
        .get("content")
        .and_then(text_content)
        .filter(|text| !text.is_empty())
        .or_else(|| {
            update
                .get("rawOutput")
                .or_else(|| update.get("output"))
                .filter(|value| !value.is_null())
                .map(|value| {
                    value
                        .as_str()
                        .map(str::to_string)
                        .unwrap_or_else(|| value.to_string())
                })
        })
}

pub(crate) fn parse_kiro_stream_item(value: &Value) -> Option<KiroStreamItem> {
    let update = update_from_message(value)?;
    match update.get("sessionUpdate").and_then(Value::as_str)? {
        "agent_message_chunk" => Some(KiroStreamItem::Text(text_content(update.get("content")?)?)),
        "agent_thought_chunk" => Some(KiroStreamItem::Thinking(text_content(
            update.get("content")?,
        )?)),
        "tool_call" => Some(KiroStreamItem::ToolStart {
            id: update
                .get("toolCallId")
                .or_else(|| update.get("id"))
                .and_then(Value::as_str)
                .unwrap_or("tool")
                .to_string(),
            name: update
                .get("title")
                .or_else(|| update.get("name"))
                .and_then(Value::as_str)
                .unwrap_or("tool")
                .to_string(),
            input: update
                .get("rawInput")
                .or_else(|| update.get("input"))
                .cloned()
                .unwrap_or(Value::Null),
            output: tool_output(update),
            status: update
                .get("status")
                .and_then(Value::as_str)
                .map(str::to_string),
        }),
        "tool_call_update" | "tool_call_result" => {
            let status = update
                .get("status")
                .and_then(Value::as_str)
                .map(str::to_string);
            let output = tool_output(update);
            let name = update
                .get("title")
                .and_then(Value::as_str)
                .map(str::to_string);
            let input = update.get("rawInput").cloned();
            if output.is_none()
                && name.is_none()
                && input.is_none()
                && !matches!(status.as_deref(), Some("completed" | "failed"))
            {
                return None;
            }
            Some(KiroStreamItem::ToolUpdate {
                id: update
                    .get("toolCallId")
                    .or_else(|| update.get("id"))?
                    .as_str()?
                    .to_string(),
                name,
                input,
                output,
                status,
            })
        }
        _ => None,
    }
}

fn send_request(
    stdin: &mut ChildStdin,
    id: i64,
    method: &str,
    params: Value,
) -> Result<(), String> {
    writeln!(
        stdin,
        "{}",
        serde_json::json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params})
    )
    .map_err(|error| format!("Failed to write Kiro ACP request: {error}"))?;
    stdin
        .flush()
        .map_err(|error| format!("Failed to flush Kiro ACP request: {error}"))
}

fn send_response(stdin: &mut ChildStdin, id: &Value, result: Value) -> Result<(), String> {
    writeln!(
        stdin,
        "{}",
        serde_json::json!({"jsonrpc": "2.0", "id": id, "result": result})
    )
    .map_err(|error| format!("Failed to write Kiro ACP response: {error}"))?;
    stdin
        .flush()
        .map_err(|error| format!("Failed to flush Kiro ACP response: {error}"))
}

/// The pipe reader runs separately so silent agents cannot block cancellation.
struct KiroAcpReader {
    lines: mpsc::Receiver<Result<String, String>>,
    cancelled: Arc<AtomicBool>,
    auto_approve: AtomicBool,
}

impl KiroAcpReader {
    fn new(stdout: ChildStdout, cancelled: Arc<AtomicBool>) -> Self {
        let (sender, lines) = mpsc::sync_channel(128);
        std::thread::spawn(move || {
            for line in BufReader::new(stdout).lines() {
                if sender
                    .send(line.map_err(|e| format!("Cannot read Kiro ACP: {e}")))
                    .is_err()
                {
                    break;
                }
            }
        });
        Self {
            lines,
            cancelled,
            auto_approve: AtomicBool::new(false),
        }
    }

    fn next(&self, deadline: Instant) -> Result<Option<Value>, String> {
        if Instant::now() >= deadline {
            return Err("Kiro ACP response timed out".into());
        }
        match self.lines.recv_timeout(Duration::from_millis(100)) {
            Ok(Ok(line)) => Ok(serde_json::from_str(line.trim()).ok()),
            Ok(Err(error)) => Err(error),
            Err(mpsc::RecvTimeoutError::Timeout) => Ok(None),
            Err(mpsc::RecvTimeoutError::Disconnected) => {
                Err("Kiro ACP exited before responding".into())
            }
        }
    }
}

fn handle_reverse_request(
    stdin: &mut ChildStdin,
    value: &Value,
    options: &KiroExecutionOptions<'_>,
    reader: &KiroAcpReader,
) -> Result<bool, String> {
    let (Some(id), Some(method)) = (value.get("id"), value.get("method").and_then(Value::as_str))
    else {
        return Ok(false);
    };
    if method == "session/request_permission" {
        // Stays on Devin's in-process command-approval bridge, not acp_permissions:
        // acp_permissions auto-allows read/search/edit in build (Kiro asks today),
        // and its unix reply path needs a detached host socket Kiro does not have.
        let result = super::devin_permissions::request_permission(
            options.app,
            options.jean_session_id,
            options.worktree_id,
            value,
            options.execution_mode,
            &reader.cancelled,
            &reader.auto_approve,
        )?;
        send_response(stdin, id, result)?;
    } else {
        // We advertise no client filesystem or terminal capabilities.
        writeln!(
            stdin,
            "{}",
            serde_json::json!({"jsonrpc":"2.0","id":id,
            "error":{"code":-32601,"message":"Client method not supported"}})
        )
        .map_err(|e| format!("Cannot reject Kiro request: {e}"))?;
        stdin
            .flush()
            .map_err(|e| format!("Cannot flush Kiro response: {e}"))?;
    }
    Ok(true)
}

fn read_response(
    reader: &KiroAcpReader,
    stdin: &mut ChildStdin,
    id: i64,
    options: &KiroExecutionOptions<'_>,
) -> Result<Value, String> {
    let deadline = Instant::now() + Duration::from_secs(60);
    loop {
        if reader.cancelled.load(Ordering::Acquire) {
            return Err("Kiro request cancelled".into());
        }
        let Some(value) = reader.next(deadline)? else {
            continue;
        };
        if handle_reverse_request(stdin, &value, options, reader)? {
            continue;
        }
        if value.get("id").and_then(Value::as_i64) == Some(id) {
            if let Some(error) = value.get("error") {
                return Err(format!("Kiro ACP request failed: {error}"));
            }
            return Ok(value);
        }
    }
}

fn session_id_from_response(value: &Value) -> Option<String> {
    value
        .get("result")
        .and_then(|result| result.get("sessionId"))
        .and_then(Value::as_str)
        .map(ToOwned::to_owned)
}

fn push_text_block(blocks: &mut Vec<ContentBlock>, text: &str) {
    if let Some(ContentBlock::Text { text: existing }) = blocks.last_mut() {
        existing.push_str(text);
    } else {
        blocks.push(ContentBlock::Text {
            text: text.to_string(),
        });
    }
}

fn usage_from_value(usage: &Value) -> UsageData {
    UsageData {
        input_tokens: usage
            .get("input_tokens")
            .or_else(|| usage.get("inputTokens"))
            .and_then(Value::as_u64)
            .unwrap_or_default(),
        output_tokens: usage
            .get("output_tokens")
            .or_else(|| usage.get("outputTokens"))
            .and_then(Value::as_u64)
            .unwrap_or_default(),
        cache_read_input_tokens: usage
            .get("cache_read_input_tokens")
            .or_else(|| usage.get("cacheReadInputTokens"))
            .and_then(Value::as_u64)
            .unwrap_or_default(),
        cache_creation_input_tokens: usage
            .get("cache_creation_input_tokens")
            .or_else(|| usage.get("cacheCreationInputTokens"))
            .and_then(Value::as_u64)
            .unwrap_or_default(),
        cost_usd: None,
    }
}

fn usage_from_result(value: &Value) -> Option<UsageData> {
    value
        .pointer("/result/_meta/usage")
        .or_else(|| value.pointer("/result/usage"))
        .map(usage_from_value)
}

fn prepared_message(message: &str, system_prompt: Option<&str>) -> String {
    match system_prompt
        .map(str::trim)
        .filter(|value| !value.is_empty())
    {
        Some(prompt) => {
            format!("<system_instructions>\n{prompt}\n</system_instructions>\n\n{message}")
        }
        None => message.to_string(),
    }
}

/// ACP `session/cancel` is a notification (no id): the agent answers the
/// pending `session/prompt` with `stopReason: "cancelled"` instead.
fn cancel_notification(session_id: &str) -> Value {
    serde_json::json!({"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":session_id}})
}

/// A turn counts as cancelled when Jean requested it, even if the agent still
/// reports another stopReason, or when the agent itself reports `cancelled`.
fn prompt_was_cancelled(prompt_response: &Value, cancel_requested: bool) -> bool {
    cancel_requested
        || prompt_response
            .pointer("/result/stopReason")
            .and_then(Value::as_str)
            == Some("cancelled")
}

fn emit(app: &AppHandle, event: &str, value: Value) {
    let _ = app.emit_all(event, &value);
}

/// Set model/effort/mode via `session/set_config_option`. V3 uses configId, not
/// `session/set_model`. Return the current configOptions after applying.
fn configure_session(
    reader: &KiroAcpReader,
    stdin: &mut ChildStdin,
    next_id: &mut i64,
    session_id: &str,
    session_response: &Value,
    options: &KiroExecutionOptions<'_>,
) -> Result<Value, String> {
    let mut config = session_response
        .pointer("/result/configOptions")
        .cloned()
        .unwrap_or(Value::Null);

    // Mode: a user-selected agent overrides the execution-mode-derived value
    // because both ride the single `mode` selector in ACP V3. An un-advertised
    // agent name is still routed through config_selection below, which logs and
    // skips it so Kiro keeps its own default.
    let requested_mode = resolved_mode(options.agent, options.execution_mode);
    let mut setting = vec![("mode".to_string(), requested_mode)];
    if let Some(model) = kiro_model(options.model) {
        setting.push((
            kiro_protocol::config_id_for_model().to_string(),
            model.to_string(),
        ));
    }
    if let Some(effort) = options
        .effort_level
        .filter(|e| !e.is_empty() && *e != "off" && *e != "adaptive")
    {
        setting.push((
            kiro_protocol::config_id_for_effort().to_string(),
            effort.to_string(),
        ));
    }

    for (category, requested) in setting {
        // An advertised selector that doesn't offer the requested value is not
        // fatal: these controls (mode/model/effort) are best-effort, and Kiro
        // may rename or gate values per build/agent. Skip the unsupported one
        // and let Kiro apply its own default rather than aborting the turn.
        let selection = match kiro_protocol::config_selection(&config, &category, &requested) {
            Ok(selection) => selection,
            Err(error) => {
                log::warn!("Skipping Kiro ACP config option: {error}");
                continue;
            }
        };
        let Some((id, value)) = selection else {
            // Category not advertised at all; skip.
            continue;
        };
        let request_id = *next_id;
        *next_id += 1;
        send_request(
            stdin,
            request_id,
            "session/set_config_option",
            serde_json::json!({"sessionId":session_id,"configId":id,"value":value}),
        )?;
        let reply = read_response(reader, stdin, request_id, options)?;
        if let Some(updated) = reply.pointer("/result/configOptions") {
            config = updated.clone();
        }
    }
    Ok(config)
}

fn apply_stream_item(response: &mut KiroResponse, item: KiroStreamItem) {
    match item {
        KiroStreamItem::Text(text) => {
            response.content.push_str(&text);
            push_text_block(&mut response.content_blocks, &text);
        }
        KiroStreamItem::Thinking(thinking) => response
            .content_blocks
            .push(ContentBlock::Thinking { thinking }),
        KiroStreamItem::ToolStart {
            id,
            name,
            input,
            output,
            status,
        } => {
            if !response.tool_calls.iter().any(|tool| tool.id == id) {
                response.content_blocks.push(ContentBlock::ToolUse {
                    tool_call_id: id.clone(),
                });
                response.tool_calls.push(ToolCall {
                    id: id.clone(),
                    name: name.clone(),
                    input: input.clone(),
                    output: None,
                    parent_tool_use_id: None,
                    is_error: None,
                    subagent_usage: None,
                });
            }
            apply_stream_item(
                response,
                KiroStreamItem::ToolUpdate {
                    id,
                    name: Some(name),
                    input: Some(input),
                    output,
                    status,
                },
            );
        }
        KiroStreamItem::ToolUpdate {
            id,
            name,
            input,
            output,
            status,
        } => {
            if let Some(tool) = response.tool_calls.iter_mut().find(|tool| tool.id == id) {
                if let Some(name) = name {
                    tool.name = name;
                }
                if let Some(input) = input {
                    tool.input = input;
                }
                if let Some(output) = output {
                    tool.output = Some(output);
                }
                if status.as_deref() == Some("failed") {
                    tool.is_error = Some(true);
                }
                if matches!(status.as_deref(), Some("completed" | "failed"))
                    && tool.output.is_none()
                {
                    tool.output = Some(
                        if tool.is_error == Some(true) {
                            "Tool failed"
                        } else {
                            ""
                        }
                        .to_string(),
                    );
                }
            }
        }
    }
}

fn empty_response(session_id: Option<&str>) -> KiroResponse {
    KiroResponse {
        content: String::new(),
        session_id: session_id.unwrap_or_default().to_string(),
        tool_calls: vec![],
        content_blocks: vec![],
        cancelled: false,
        usage: None,
    }
}

fn write_log(log: &mut std::fs::File, value: &Value) -> Result<(), String> {
    writeln!(log, "{value}")
        .and_then(|_| log.flush())
        .map_err(|e| format!("Cannot persist Kiro stream: {e}"))
}

fn emit_item(
    options: &KiroExecutionOptions<'_>,
    response: &KiroResponse,
    item: &KiroStreamItem,
    new_tool: bool,
) {
    let base =
        serde_json::json!({"session_id":options.jean_session_id,"worktree_id":options.worktree_id});
    match item {
        KiroStreamItem::Text(text) | KiroStreamItem::Thinking(text) => {
            let event = if matches!(item, KiroStreamItem::Text(_)) {
                "chat:chunk"
            } else {
                "chat:thinking"
            };
            let mut payload = base;
            payload["content"] = text.clone().into();
            emit(options.app, event, payload);
        }
        KiroStreamItem::ToolStart { id, status, .. }
        | KiroStreamItem::ToolUpdate { id, status, .. } => {
            let Some(tool) = response.tool_calls.iter().find(|tool| tool.id == *id) else {
                return;
            };
            let mut payload = base.clone();
            payload["id"] = id.clone().into();
            payload["name"] = tool.name.clone().into();
            payload["input"] = tool.input.clone();
            emit(options.app, "chat:tool_use", payload);
            if new_tool {
                let mut payload = base.clone();
                payload["tool_call_id"] = id.clone().into();
                emit(options.app, "chat:tool_block", payload);
            }
            if matches!(status.as_deref(), Some("completed" | "failed")) {
                let mut payload = base;
                payload["tool_use_id"] = id.clone().into();
                payload["output"] = tool.output.clone().unwrap_or_default().into();
                payload["is_error"] = tool.is_error.unwrap_or(false).into();
                emit(options.app, "chat:tool_result", payload);
            }
        }
    }
}

fn execute_kiro_child(
    child: &mut Child,
    options: &KiroExecutionOptions<'_>,
    cancelled: Arc<AtomicBool>,
    response: &mut KiroResponse,
) -> Result<(), String> {
    let stdout = child.stdout.take().ok_or("Cannot capture Kiro stdout")?;
    let mut stdin = child.stdin.take().ok_or("Cannot open Kiro stdin")?;
    if let Some(mut stderr) = child.stderr.take() {
        std::thread::spawn(move || {
            let _ = std::io::copy(&mut stderr, &mut std::io::sink());
        });
    }
    let reader = KiroAcpReader::new(stdout, cancelled.clone());
    reader
        .auto_approve
        .store(options.execution_mode == Some("yolo"), Ordering::Release);
    let mut next_id = 1;
    send_request(
        &mut stdin,
        next_id,
        "initialize",
        serde_json::json!({
            "protocolVersion":1,
            "clientCapabilities":{},
            "clientInfo":{"name":"Jean","version":env!("CARGO_PKG_VERSION")}
        }),
    )?;
    let init = read_response(&reader, &mut stdin, next_id, options)?;
    next_id += 1;

    let message = prepared_message(options.message, options.system_prompt);
    let image_paths = super::commands::extract_image_paths(options.message);
    let text_paths = super::commands::extract_text_file_paths(options.message);
    let mut prompt = kiro_protocol::prompt_blocks(&message, &image_paths, &init)?;
    kiro_protocol::embed_text_files(&mut prompt, &text_paths, &init)?;

    if let Some(auth_method) = init
        .pointer("/result/authMethods")
        .and_then(Value::as_array)
        .and_then(|methods| methods.first())
        .and_then(|method| method["id"].as_str())
    {
        send_request(
            &mut stdin,
            next_id,
            "authenticate",
            serde_json::json!({"methodId":auth_method,"_meta":{"headless":true}}),
        )?;
        read_response(&reader, &mut stdin, next_id, options).map_err(|error| {
            format!("Kiro authentication failed. Run `kiro-cli login`. {error}")
        })?;
        next_id += 1;
    }

    // V3 re-sends client-owned inputs on every session/new and session/load.
    let mcp_servers = kiro_protocol::acp_mcp_servers(options.mcp_config, &init)?;
    // `_meta.kiro.modeId` and the `mode` config selector applied by
    // configure_session must stay in sync: both derive from resolved_mode so a
    // selected agent is reflected in the session request too, not only in the
    // later set_config_option. Do not reintroduce a kiro_permission_mode-only
    // value here or the two mode signals can diverge when an agent is selected.
    let _meta = serde_json::json!({
        "kiro": {
            "modeId": resolved_mode(options.agent, options.execution_mode),
        }
    });
    let (method, params) = kiro_protocol::session_request(
        &init,
        options.existing_kiro_session_id,
        options.working_dir,
        mcp_servers,
        Some(&_meta),
    )?;
    send_request(&mut stdin, next_id, method, params)?;
    let session = read_response(&reader, &mut stdin, next_id, options)?;
    next_id += 1;
    response.session_id = session_id_from_response(&session)
        .or_else(|| options.existing_kiro_session_id.map(str::to_string))
        .ok_or("Kiro did not return a session ID")?;

    let mut log = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(options.output_file)
        .map_err(|e| format!("Cannot open Kiro run log: {e}"))?;
    write_log(
        &mut log,
        &serde_json::json!({"type":"system","subtype":"init","session_id":response.session_id}),
    )?;
    let run_id = options
        .output_file
        .file_stem()
        .and_then(|s| s.to_str())
        .ok_or("Invalid Kiro run log path")?;
    super::storage::with_existing_metadata_mut(options.app, options.jean_session_id, |metadata| {
        if let Some(run) = metadata.runs.iter_mut().find(|run| run.run_id == run_id) {
            run.kiro_session_id = Some(response.session_id.clone());
        }
        if !cancelled.load(Ordering::Acquire) {
            metadata.kiro_session_id = Some(response.session_id.clone());
        }
    })?;

    let config = configure_session(
        &reader,
        &mut stdin,
        &mut next_id,
        &response.session_id,
        &session,
        options,
    )?;
    super::storage::with_existing_metadata_mut(options.app, options.jean_session_id, |metadata| {
        if !cancelled.load(Ordering::Acquire) {
            if let Some(model) = config
                .as_array()
                .and_then(|items| items.iter().find(|item| item["category"] == "model"))
                .and_then(|item| item["currentValue"].as_str())
            {
                if let Some(run) = metadata.runs.iter_mut().find(|run| run.run_id == run_id) {
                    run.model = Some(format!("kiro/{model}"));
                }
            }
        }
    })?;
    emit(
        options.app,
        "cache:invalidate",
        serde_json::json!({"keys":["session","sessions"]}),
    );
    if cancelled.load(Ordering::Acquire) {
        return Err("Kiro request cancelled".into());
    }

    send_request(
        &mut stdin,
        next_id,
        "session/prompt",
        serde_json::json!({"sessionId":response.session_id,"prompt":prompt}),
    )?;
    let prompt_id = next_id;
    let mut deadline = Instant::now() + Duration::from_secs(1800);
    let mut cancel_sent = false;
    loop {
        if cancelled.load(Ordering::Acquire) && !cancel_sent {
            writeln!(stdin, "{}", cancel_notification(&response.session_id))
                .and_then(|_| stdin.flush())
                .map_err(|e| format!("Cannot cancel Kiro turn: {e}"))?;
            cancel_sent = true;
            deadline = Instant::now() + Duration::from_secs(5);
        }
        let Some(value) = reader.next(deadline)? else {
            continue;
        };
        if !cancel_sent {
            deadline = Instant::now() + Duration::from_secs(1800);
        }
        if handle_reverse_request(&mut stdin, &value, options, &reader)? {
            continue;
        }
        if value.get("method").and_then(Value::as_str) == Some("session/update") {
            write_log(&mut log, &value)?;
            if let Some(item) = parse_kiro_stream_item(&value) {
                let new_tool = matches!(&item, KiroStreamItem::ToolStart { id, .. }
                    if !response.tool_calls.iter().any(|tool| &tool.id == id));
                apply_stream_item(response, item.clone());
                if !cancelled.load(Ordering::Acquire) {
                    emit_item(options, response, &item, new_tool);
                }
            }
        }
        // Turn completion = the session/prompt response's stopReason, not TurnEnd.
        if value.get("id").and_then(Value::as_i64) == Some(prompt_id)
            && value.get("method").is_none()
        {
            if let Some(error) = value.get("error") {
                return Err(format!("Kiro prompt failed: {error}"));
            }
            response.usage = usage_from_result(&value);
            response.cancelled = prompt_was_cancelled(&value, cancelled.load(Ordering::Acquire));
            write_log(
                &mut log,
                &serde_json::json!({"type":"result","session_id":response.session_id,
                "cancelled":response.cancelled,"usage":response.usage}),
            )?;
            break;
        }
    }
    response.content = response.content.trim().to_string();
    Ok(())
}

pub fn execute_kiro(mut options: KiroExecutionOptions<'_>) -> Result<KiroResponse, String> {
    let cli_path = crate::kiro_cli::config::resolve_cli_binary(options.app);
    if !crate::kiro_cli::config::binary_exists(&cli_path) {
        return Err("Kiro CLI not installed".into());
    }
    let cancelled = Arc::new(AtomicBool::new(false));
    let mut response = empty_response(options.existing_kiro_session_id);
    if !super::registry::register_cancel_flag(
        options.jean_session_id.to_string(),
        cancelled.clone(),
    ) {
        response.cancelled = true;
        return Ok(response);
    }
    let result = (|| {
        let mut command =
            crate::platform::cli_command(&cli_path.to_string_lossy(), Some(options.working_dir));
        command
            .arg("acp")
            .arg("--agent-engine=v3")
            .arg("--auth-method=cli")
            .current_dir(options.working_dir)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        command
            .env("JEAN_SESSION_ID", options.jean_session_id)
            .env("JEAN_WORKTREE_ID", options.worktree_id);
        let (key, value) = super::jean_mcp::child_depth_env();
        command.env(key, value);
        super::extra_args::apply_extra_args(
            options.app,
            &super::types::Backend::Kiro,
            &mut command,
        )?;
        let mut child = command
            .spawn()
            .map_err(|e| format!("Cannot start Kiro ACP: {e}"))?;
        if let Some(callback) = options.pid_callback.take() {
            callback(child.id());
        }
        let result = execute_kiro_child(&mut child, &options, cancelled.clone(), &mut response);
        if result.is_err() || cancelled.load(Ordering::Acquire) {
            let _ = crate::platform::kill_process_tree(child.id());
        }
        let _ = child.kill();
        let _ = child.wait();
        result
    })();
    super::registry::cleanup_owned_session_registrations(
        options.jean_session_id,
        Some(0),
        Some(&cancelled),
    );
    if cancelled.load(Ordering::Acquire) {
        response.cancelled = true;
        return Ok(response);
    }
    result?;
    Ok(response)
}

pub(crate) fn parse_kiro_run_to_message(
    lines: &[String],
    run: &RunEntry,
) -> Result<ChatMessage, String> {
    if !lines.iter().any(|line| {
        serde_json::from_str::<Value>(line)
            .ok()
            .is_some_and(|v| v["method"] == "session/update")
    }) {
        return super::run_log::parse_run_to_message(lines, run);
    }
    let mut response = empty_response(None);
    for line in lines {
        let Ok(value) = serde_json::from_str::<Value>(line) else {
            continue;
        };
        if let Some(item) = parse_kiro_stream_item(&value) {
            apply_stream_item(&mut response, item);
        }
        if value["type"] == "result" {
            response.cancelled = value["cancelled"].as_bool().unwrap_or(false);
            response.usage = value
                .get("usage")
                .filter(|usage| !usage.is_null())
                .map(usage_from_value);
        }
    }
    Ok(ChatMessage {
        id: run
            .assistant_message_id
            .clone()
            .unwrap_or_else(|| format!("assistant-{}", run.run_id)),
        role: MessageRole::Assistant,
        content: response.content.trim().to_string(),
        timestamp: run.ended_at.unwrap_or(run.started_at),
        tool_calls: response.tool_calls,
        content_blocks: response.content_blocks,
        cancelled: run.cancelled || response.cancelled,
        model: run.model.clone(),
        backend: Some(super::types::Backend::Kiro),
        execution_mode: run.execution_mode.clone(),
        thinking_level: run.thinking_level.clone(),
        effort_level: run.effort_level.clone(),
        recovered: run.recovered,
        usage: response.usage.or_else(|| run.usage.clone()),
        ..ChatMessage::default()
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn parses_agent_message_chunk_from_acp_session_update() {
        let value = json!({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": [{"type": "text", "text": "hello"}]
                }
            }
        });
        assert_eq!(
            parse_kiro_stream_item(&value),
            Some(KiroStreamItem::Text("hello".to_string()))
        );
    }

    #[test]
    fn ignores_nonterminal_tool_updates_and_unrelated_messages() {
        let update = serde_json::json!({"method":"session/update","params":{"update":{
            "sessionUpdate":"tool_call_update","toolCallId":"t1","status":"in_progress"
        }}});
        assert_eq!(parse_kiro_stream_item(&update), None);
        let unrelated = serde_json::json!({"method":"other","params":{"update":{
            "sessionUpdate":"agent_message_chunk","content":{"text":"ignore"}
        }}});
        assert_eq!(parse_kiro_stream_item(&unrelated), None);
    }

    #[test]
    fn maps_jean_execution_modes_to_kiro_modes() {
        assert_eq!(kiro_permission_mode(Some("plan")), "plan");
        assert_eq!(kiro_permission_mode(Some("build")), "vibe");
        assert_eq!(kiro_permission_mode(Some("yolo")), "autonomous");
        // Unknown/supervised/auto fall back to the default general-coding mode.
        assert_eq!(kiro_permission_mode(Some("supervised")), "vibe");
        assert_eq!(kiro_permission_mode(None), "vibe");
    }

    #[test]
    fn kiro_model_strips_namespace_and_drops_sentinels() {
        // The toolbar stores `kiro/<id>` so ids like `auto` don't collide with
        // other backends; the engine must strip the prefix before passing it on.
        assert_eq!(kiro_model(Some("kiro/auto")), Some("auto"));
        assert_eq!(
            kiro_model(Some("kiro/claude-sonnet-4.6")),
            Some("claude-sonnet-4.6")
        );
        // Bare ids (no prefix) pass through unchanged.
        assert_eq!(kiro_model(Some("auto")), Some("auto"));
        // Sentinels that mean "use the CLI default" are dropped (flag omitted).
        assert_eq!(kiro_model(Some("default")), None);
        assert_eq!(kiro_model(Some("")), None);
        assert_eq!(kiro_model(None), None);
    }

    #[test]
    fn selected_agent_overrides_execution_mode_for_the_mode_selector() {
        // A selected agent wins over the execution-mode-derived value because
        // both occupy the single `mode` selector.
        assert_eq!(
            resolved_mode(Some("semantic_reviewer"), Some("build")),
            "semantic_reviewer"
        );
        assert_eq!(
            resolved_mode(Some("code-reviewer"), Some("plan")),
            "code-reviewer"
        );
        // Trimmed, but still a real agent name.
        assert_eq!(resolved_mode(Some("  bug-fix  "), Some("yolo")), "bug-fix");

        // No override -> fall back to the execution-mode-derived mode.
        assert_eq!(resolved_mode(None, Some("plan")), "plan");
        assert_eq!(resolved_mode(Some(""), Some("yolo")), "autonomous");
        assert_eq!(resolved_mode(Some("   "), Some("build")), "vibe");
        assert_eq!(resolved_mode(Some("default"), Some("plan")), "plan");
        assert_eq!(resolved_mode(None, None), "vibe");
    }
}

#[cfg(test)]
#[path = "kiro_tests.rs"]
mod kiro_tests;
