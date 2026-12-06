// Prints one line per chat event payload: <case>\t<serde_json::to_string>.
// The payload structs are the real ones, cut out of jean-core by regen.sh;
// the json! payloads are copied from commands.rs and claude.rs.
mod chat;

use chat::events::*;
use chat::types::UserTurnOutcome;
use serde::Serialize;
use serde_json::json;

const TRICKY: &str = "a<b>&c\u{2028}d\u{2029}\"e\\f\n\t\u{7} é 🎉";

fn line<T: Serialize>(case: &str, value: &T) {
    println!("{case}\t{}", serde_json::to_string(value).unwrap());
}

fn main() {
    let s = || "sess-1".to_string();
    let w = || "wt-1".to_string();
    line("chunk", &ChunkEvent { session_id: s(), worktree_id: w(), content: TRICKY.to_string(), run_id: Some("run-1".to_string()) });
    line("chunk_no_run", &ChunkEvent { session_id: s(), worktree_id: w(), content: "hi".to_string(), run_id: None });
    let input: serde_json::Value = serde_json::from_str(r#"{"b":1,"a":[true,null,"x<y>"],"c":{"z":1.5,"y":-2}}"#).unwrap();
    line("tool_use", &ToolUseEvent { session_id: s(), worktree_id: w(), id: "toolu_1".to_string(), name: "Bash".to_string(), input: input.clone(), parent_tool_use_id: Some("toolu_0".to_string()) });
    line("tool_use_no_parent", &ToolUseEvent { session_id: s(), worktree_id: w(), id: "toolu_2".to_string(), name: "Read".to_string(), input: serde_json::Value::Null, parent_tool_use_id: None });
    line("tool_block", &ToolBlockEvent { session_id: s(), worktree_id: w(), tool_call_id: "toolu_1".to_string() });
    line("thinking", &ThinkingEvent { session_id: s(), worktree_id: w(), content: TRICKY.to_string() });
    line("tool_result_error", &ToolResultEvent { session_id: s(), worktree_id: w(), tool_use_id: "toolu_1".to_string(), output: TRICKY.to_string(), is_error: Some(true) });
    line("tool_result", &ToolResultEvent { session_id: s(), worktree_id: w(), tool_use_id: "toolu_1".to_string(), output: "ok".to_string(), is_error: None });
    line("error", &ErrorEvent { session_id: s(), worktree_id: w(), error: TRICKY.to_string() });
    line("done", &DoneEvent { session_id: s(), worktree_id: w(), waiting_for_plan: true });
    line("cancelled", &CancelledEvent { session_id: s(), worktree_id: w(), emitted_at_ms: 1733500000123, run_id: Some("run-1".to_string()), status_version: Some(42) });
    line("cancelled_bare", &CancelledEvent { session_id: s(), worktree_id: w(), emitted_at_ms: 0, run_id: None, status_version: None });
    line("user_turn", &UserTurnEvent { session_id: s(), worktree_id: w(), run_id: "run-1".to_string(), user_message_id: "msg-1".to_string(), user_turn: UserTurnOutcome::Persisted, restore_draft: false, failed: true, emitted_at_ms: 1733500000123, status_version: u64::MAX });
    line("codex_goal", &CodexGoalEvent { session_id: s(), worktree_id: w(), goal: Some(TRICKY.to_string()) });
    line("codex_goal_cleared", &CodexGoalEvent { session_id: s(), worktree_id: w(), goal: None });

    // commands.rs send_chat_message, the final chat:done.
    let (session_id, worktree_id, run_id) = (s(), w(), "run-1".to_string());
    for (case, status_version) in [("run_done", Some(9u64)), ("run_done_no_version", None)] {
        let is_plan_mode_with_content = case == "run_done";
        line(case, &json!({
            "session_id": session_id,
            "worktree_id": worktree_id,
            "waiting_for_plan": is_plan_mode_with_content,
            "run_id": run_id,
            "status_version": status_version,
        }));
    }
    // claude.rs and the steer_* commands, chat:steered.
    let text = TRICKY;
    line("steered", &json!({
        "session_id": session_id,
        "worktree_id": worktree_id,
        "text": text,
    }));
}
