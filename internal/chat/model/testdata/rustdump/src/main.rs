// Golden dumper for internal/chat/model. It compiles the real
// jean-core/src/chat/types.rs (copied in by regen.sh) and the real
// AcpPermissionRequest struct, so every output below comes from Rust code.
#![allow(dead_code)]

mod chat {
    pub mod acp_permissions;
    pub mod types;
}

use chat::acp_permissions::AcpPermissionRequest;
use chat::types::*;
use serde_json::{json, Value};

fn pretty<T: serde::Serialize>(v: &T) -> String {
    serde_json::to_string_pretty(v).unwrap()
}

macro_rules! decode_as {
    ($name:expr, $text:expr, $($t:ident),* $(,)?) => {
        match $name {
            $(stringify!($t) => match serde_json::from_str::<$t>($text) {
                Ok(v) => pretty(&v),
                Err(e) => format!("ERROR: {e}"),
            },)*
            "Value" => match serde_json::from_str::<Value>($text) {
                Ok(v) => pretty(&v),
                Err(e) => format!("ERROR: {e}"),
            },
            "F64" => match serde_json::from_str::<f64>($text) {
                Ok(v) => pretty(&v),
                Err(e) => format!("ERROR: {e}"),
            },
            other => panic!("unknown type {other}"),
        }
    };
}

fn decode(name: &str, text: &str) -> String {
    decode_as!(
        name, text,
        LabelData, CompactMetadata, UsageData, SessionUsageTotals, DevinLocation, Backend,
        MessageRole, ThinkingLevel, EffortLevel, ToolCall, SubagentUsage, PermissionDenial,
        CodexPermissionRequest, CodexCommandAction, CodexNetworkApprovalContext,
        CodexNetworkPolicyAmendment, CodexCommandApprovalRequest, CodexUserInputRequest,
        CodexMcpElicitationRequest, CodexDynamicToolCallRequest, OpenCodePermissionRequest,
        PinnedTable, DeniedMessageContext, ContentBlock, ChatMessage, ClaudeContext,
        SaveImageResponse, SaveTextResponse, ReadTextResponse, Session, SessionDelegation,
        DelegationStatus, DelegationOutcome, SessionDelegatedBy, ScheduledWakeup,
        LoadedMessages, SessionUnreadSummary, SessionIndexEntry, WorktreeIndex,
        WorktreeSessions, SavedContext, SavedContextsMetadata, SavedContextsResponse,
        SaveContextResponse, AllSessionsEntry, AllSessionsResponse, RunStatus,
        UserTurnOutcome, OpenCodeTurnRef, RunEntry, SessionMetadata, RunStateStatus,
        RunState, RunLogFileInfo, SessionDebugInfo, AcpPermissionRequest,
    )
}

fn defaults() -> Vec<(String, String)> {
    let mut session = Session::new("Named".to_string(), 3, Backend::Codex);
    session.id = "fixed-id".to_string();
    session.created_at = 1;
    session.updated_at = 2;
    let mut default_session = Session::default_session();
    default_session.id = "fixed-id".to_string();
    default_session.created_at = 1;
    default_session.updated_at = 2;
    let mut metadata = SessionMetadata::new("s".into(), "w".into(), "n".into(), 4);
    metadata.created_at = 5;
    let mut index = WorktreeIndex::default();
    index.active_session_id = Some("fixed".into());
    index.sessions[0].id = "fixed".into();
    let mut index_new = WorktreeIndex::new("w".into());
    index_new.active_session_id = Some("fixed".into());
    index_new.sessions[0].id = "fixed".into();
    let mut sessions = WorktreeSessions::default();
    sessions.sessions[0].id = "fixed".into();
    sessions.sessions[0].created_at = 1;
    sessions.sessions[0].updated_at = 2;
    sessions.active_session_id = Some("fixed".into());
    let request = || CodexPermissionRequest {
        rpc_id: 1,
        item_id: "i".into(),
        permissions: json!({"b": 1, "a": [true, null]}),
        cwd: None,
        reason: Some("r".into()),
    };
    let denial = PermissionDenial {
        tool_name: "Bash".into(),
        tool_use_id: "t".into(),
        tool_input: json!({"command": "ls"}),
        rpc_id: None,
    };
    let mut out: Vec<(String, String)> = vec![];
    out.push(("UsageData".into(), pretty(&UsageData::default())));
    out.push(("SessionUsageTotals".into(), pretty(&SessionUsageTotals::default())));
    out.push(("ChatMessage".into(), pretty(&ChatMessage::default())));
    out.push(("SessionUnreadSummary".into(), pretty(&SessionUnreadSummary::default())));
    out.push(("SavedContextsMetadata".into(), pretty(&SavedContextsMetadata::default())));
    out.push(("ThinkingLevel".into(), pretty(&ThinkingLevel::default())));
    out.push(("EffortLevel".into(), pretty(&EffortLevel::default())));
    out.push(("Backend".into(), pretty(&Backend::default())));
    out.push(("DevinLocation".into(), pretty(&DevinLocation::default())));
    out.push(("Session::new".into(), pretty(&session)));
    out.push(("Session::default_session".into(), pretty(&default_session)));
    out.push(("SessionMetadata::new".into(), pretty(&metadata)));
    out.push(("WorktreeIndex::default".into(), pretty(&index)));
    out.push(("WorktreeIndex::new".into(), pretty(&index_new)));
    out.push(("WorktreeIndex::new_empty".into(), pretty(&WorktreeIndex::new_empty("w".into()))));
    out.push(("WorktreeSessions::default".into(), pretty(&sessions)));
    out.push(("ClaudeContext::new".into(), pretty(&ClaudeContext::new("/p".into()))));
    out.push(("PermissionDeniedEvent".into(), pretty(&PermissionDeniedEvent { session_id: "s".into(), worktree_id: "w".into(), denials: vec![denial] })));
    out.push(("CodexPermissionRequestEvent".into(), pretty(&CodexPermissionRequestEvent { session_id: "s".into(), worktree_id: "w".into(), request: request() })));
    out.push(("OpenCodePermissionRequestEvent".into(), pretty(&OpenCodePermissionRequestEvent {
            session_id: "s".into(), worktree_id: "w".into(),
            request: serde_json::from_value(json!({"request_id": "r", "opencode_session_id": "o", "permission": "p"})).unwrap(),
        })));
    out.push(("CodexCommandApprovalRequestEvent".into(), pretty(&CodexCommandApprovalRequestEvent {
            session_id: "s".into(), worktree_id: "w".into(),
            request: serde_json::from_value(json!({"rpc_id": 2, "item_id": "i", "thread_id": "t", "turn_id": "u"})).unwrap(),
        })));
    out.push(("CodexUserInputRequestEvent".into(), pretty(&CodexUserInputRequestEvent {
            session_id: "s".into(), worktree_id: "w".into(),
            request: serde_json::from_value(json!({"rpc_id": 3, "item_id": "i", "questions": []})).unwrap(),
        })));
    out.push(("CodexMcpElicitationRequestEvent".into(), pretty(&CodexMcpElicitationRequestEvent {
            session_id: "s".into(), worktree_id: "w".into(),
            request: serde_json::from_value(json!({"rpc_id": 4, "server_name": "n", "message": "m", "mode": "form"})).unwrap(),
        })));
    out.push(("CodexDynamicToolCallRequestEvent".into(), pretty(&CodexDynamicToolCallRequestEvent {
            session_id: "s".into(), worktree_id: "w".into(),
            request: serde_json::from_value(json!({"rpc_id": 5, "call_id": "c", "tool": "t", "arguments": {"z": 1, "y": 2}})).unwrap(),
        })));
    out
}

fn run_facts(run: &RunEntry) -> Value {
    json!({
        "run_id": run.run_id,
        "is_renderable_in_chat_history": run.is_renderable_in_chat_history(),
        "rendered_message_count": run.rendered_message_count(),
        "user_turn_outcome": run.user_turn_outcome(),
        "user_turn_failed": run.user_turn_failed(),
        "renders_assistant_message": run.renders_assistant_message(),
    })
}

fn persisted(p: &PersistedRunState) -> Value {
    json!({
        "session_id": p.session_id,
        "worktree_id": p.worktree_id,
        "status_version": p.status_version,
        "latest_run": p.latest_run.as_ref().map(|r| json!({
            "run_id": r.run_id, "status": r.status, "started_at": r.started_at, "execution_mode": r.execution_mode,
        })),
        "has_unfinished_run": p.has_unfinished_run,
        "waiting_for_input": p.waiting_for_input,
        "waiting_for_input_type": p.waiting_for_input_type,
    })
}

fn methods(m: &SessionMetadata) -> Vec<(String, String)> {
    let session = m.to_session();
    let mut updated = m.clone();
    updated.update_from_session(&session);
    let stamp = m.run_state_stamp();
    let changed = RunStateStamp { version: stamp.version, signature: stamp.signature.wrapping_add(1) };
    let higher = RunStateStamp { version: stamp.version + 5, signature: stamp.signature };
    let facts = json!({
        "has_pending_approval": m.has_pending_approval(),
        "has_pending_acp_approval": m.has_pending_acp_approval(),
        "has_pending_plan_waiting": m.has_pending_plan_waiting(),
        "updated_at": m.updated_at(),
        "latest_claude_session_id": m.latest_claude_session_id(),
        "next_status_version_none": m.next_status_version(None),
        "next_status_version_same": m.next_status_version(Some(stamp)),
        "next_status_version_changed": m.next_status_version(Some(changed)),
        "next_status_version_higher_prior": m.next_status_version(Some(higher)),
        "runs": m.runs.iter().map(run_facts).collect::<Vec<_>>(),
        "session_activity_at": session.activity_at(),
        "session_unread_summary_is_unread": SessionUnreadSummary::from_session(&session).is_unread(),
        "metadata_unread_is_unread": m.to_unread_summary().is_unread(),
        "devin_cloud_model": session.devin_cloud_model(),
        "persisted_run_state": persisted(&m.persisted_run_state()),
    });
    vec![
        ("facts".into(), pretty(&facts)),
        ("to_session".into(), pretty(&session)),
        ("to_index_entry".into(), pretty(&m.to_index_entry())),
        ("to_unread_summary".into(), pretty(&m.to_unread_summary())),
        ("run_state_managed".into(), pretty(&m.run_state(true))),
        ("run_state_unmanaged".into(), pretty(&m.run_state(false))),
        ("session_unread_summary".into(), pretty(&SessionUnreadSummary::from_session(&session))),
        ("session_index_entry".into(), pretty(&SessionIndexEntry::from_session(&session))),
        ("update_from_session".into(), pretty(&updated)),
    ]
}

fn print_sections(sections: Vec<(String, String)>) {
    for (name, body) in sections {
        println!("=== {name}\n{body}");
    }
}

fn session_ops(s: &Session) -> Value {
    let mut out = vec![];
    let mut policy = s.clone();
    for mode in [Some("plan"), Some("build"), Some("plan"), None, Some("yolo")] {
        policy.set_execution_policy(mode.map(str::to_string));
        out.push(json!({
            "op": format!("set_execution_policy {mode:?}"),
            "selected_execution_mode": policy.selected_execution_mode,
            "selected_permission_mode": policy.selected_permission_mode,
        }));
    }
    for (id, value) in [("model", "claude"), ("model", "nope"), ("mode", "fast"), ("effort", "high"), ("missing", "x")] {
        let mut c = s.clone();
        let result = c.set_devin_config(id.into(), value.into());
        out.push(json!({
            "op": format!("set_devin_config {id} {value}"),
            "result": result.map(|_| "ok".to_string()).unwrap_or_else(|e| format!("err: {e}")),
            "devin_config_overrides": c.devin_config_overrides,
            "devin_cloud_model": c.devin_cloud_model(),
        }));
    }
    for location in [DevinLocation::Local, DevinLocation::Cloud] {
        let mut c = s.clone();
        let result = c.set_devin_location(location);
        out.push(json!({
            "op": format!("set_devin_location {location:?}"),
            "result": result.map(|_| "ok".to_string()).unwrap_or_else(|e| format!("err: {e}")),
            "devin_location": c.devin_location,
            "devin_config_options": c.devin_config_options,
            "devin_config_overrides": c.devin_config_overrides,
        }));
    }
    json!({"activity_at": s.activity_at(), "devin_cloud_model": s.devin_cloud_model(), "ops": out})
}

fn enums() -> Value {
    let words = [
        "off", "adaptive", "think", "megathink", "ultrathink", "minimal", "low", "med", "medium",
        "high", "xhigh", "max", "ultracode", "", "4000", " MED ", "Max", "weird",
    ];
    let thinking: Vec<Value> = words
        .iter()
        .map(|w| {
            let t: ThinkingLevel = serde_json::from_value(json!(w)).unwrap();
            json!({
                "in": w, "json": t, "thinking_value": t.thinking_value(), "is_enabled": t.is_enabled(),
                "omits_thinking_settings": t.omits_thinking_settings(), "thinking_tokens": t.thinking_tokens(),
            })
        })
        .collect();
    let effort: Vec<Value> = words
        .iter()
        .map(|w| {
            let e: EffortLevel = serde_json::from_value(json!(w)).unwrap();
            json!({
                "in": w, "json": e, "as_str": e.as_str(), "effort_value": e.effort_value(),
                "claude_effort_flag": e.claude_effort_flag(), "is_claude_ultracode": e.is_claude_ultracode(),
            })
        })
        .collect();
    let delegation: Vec<Value> = ["done", "failed", "cancelled", "waiting_plan", "question"]
        .iter()
        .map(|w| {
            let d: DelegationStatus = serde_json::from_value(json!(w)).unwrap();
            json!({"in": w, "label": d.label(), "needs_user": d.needs_user()})
        })
        .collect();
    let live: Vec<Value> = ["running", "resumable", "cancelled", "error", "idle"]
        .iter()
        .map(|w| {
            let s: RunStateStatus = serde_json::from_value(json!(w)).unwrap();
            json!({"in": w, "is_live": s.is_live()})
        })
        .collect();
    let outcome: Vec<Value> = ["not_accepted", "withdrawn", "persisted"]
        .iter()
        .map(|w| {
            let o: UserTurnOutcome = serde_json::from_value(json!(w)).unwrap();
            json!({"in": w, "restore_draft": o.restore_draft()})
        })
        .collect();
    let compaction: Vec<Value> = [
        CLAUDE_COMPACTION_SUMMARY_PREFIX.to_string(),
        format!("  \n{CLAUDE_COMPACTION_SUMMARY_PREFIX} more"),
        "This session is being continued".to_string(),
        String::new(),
    ]
    .iter()
    .map(|t| json!({"in": t, "is_summary": is_claude_compaction_summary_text(t)}))
    .collect();
    json!({
        "thinking": thinking, "effort": effort, "delegation": delegation, "run_state_status": live,
        "user_turn_outcome": outcome, "compaction": compaction,
        "compaction_prefix": CLAUDE_COMPACTION_SUMMARY_PREFIX,
    })
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let read = |i: usize| std::fs::read_to_string(&args[i]).unwrap();
    match args.get(1).map(String::as_str) {
        Some("decode") => println!("{}", decode(&args[2], &read(3))),
        Some("defaults") => print_sections(defaults()),
        Some("methods") => {
            let m: SessionMetadata = serde_json::from_str(&read(2)).unwrap();
            print_sections(methods(&m))
        }
        Some("session-ops") => {
            let s: Session = serde_json::from_str(&read(2)).unwrap();
            println!("{}", pretty(&session_ops(&s)))
        }
        Some("enums") => println!("{}", pretty(&enums())),
        _ => {
            eprintln!("usage: decode <Type> <file> | defaults | methods <file> | session-ops <file> | enums");
            std::process::exit(2)
        }
    }
}
