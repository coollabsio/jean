use super::*;
use serde_json::json;

/// One short turn recorded from kiro-cli 2.33.0 (`kiro-cli acp --agent-engine=v3`).
const RECORDED_TURN: &str = include_str!("fixtures/kiro-acp-turn.jsonl");

fn notification(update: Value) -> Value {
    json!({"jsonrpc":"2.0", "method":"session/update", "params":{"sessionId":"kiro-test", "update":update}})
}

fn apply_update(response: &mut KiroResponse, update: Value) {
    if let Some(item) = parse_kiro_stream_item(&notification(update)) {
        apply_stream_item(response, item);
    }
}

fn start_tool(response: &mut KiroResponse) {
    apply_update(
        response,
        json!({"sessionUpdate":"tool_call", "toolCallId":"tool-1", "title":"Read File", "rawInput":{"path":"a.txt"}}),
    );
}

fn recorded_lines() -> Vec<Value> {
    RECORDED_TURN
        .lines()
        .map(|line| serde_json::from_str(line).expect("fixture line is JSON"))
        .collect()
}

#[test]
fn replays_recorded_turn_into_text_thinking_tools_and_usage() {
    let lines = recorded_lines();
    let mut response = empty_response(Some("sess_kiro_fixture"));
    let mut prompt_result = None;
    for value in &lines {
        if let Some(item) = parse_kiro_stream_item(value) {
            apply_stream_item(&mut response, item);
        }
        if value.get("id").is_some() && value.get("method").is_none() {
            prompt_result = Some(value.clone());
        }
    }
    let prompt_result = prompt_result.expect("fixture ends with the session/prompt result");

    assert_eq!(
        response.content,
        "hello.txt was read successfully and contains \"hello from fixture\". missing.txt does not exist, so the read failed with an ENOENT error, as expected."
    );
    assert_eq!(response.content_blocks.len(), 4);
    assert!(matches!(
        &response.content_blocks[0],
        ContentBlock::Thinking { thinking } if thinking == "Read hello.txt first, then missing.txt."
    ));
    assert!(matches!(
        &response.content_blocks[1],
        ContentBlock::ToolUse { tool_call_id } if tool_call_id == "toolu_read_hello"
    ));
    assert!(matches!(
        &response.content_blocks[2],
        ContentBlock::ToolUse { tool_call_id } if tool_call_id == "toolu_read_missing"
    ));
    assert!(matches!(
        &response.content_blocks[3],
        ContentBlock::Text { text } if *text == response.content
    ));

    assert_eq!(response.tool_calls.len(), 2);
    let hello = &response.tool_calls[0];
    assert_eq!(hello.name, "Read File");
    assert_eq!(hello.input["path"], "/workspace/hello.txt");
    assert_eq!(hello.is_error, None);
    // The ACP `content` text wins over the structured `rawOutput` object.
    let hello_output = hello.output.as_deref().unwrap();
    assert!(hello_output.starts_with("<file name=\"/workspace/hello.txt\""));
    assert!(hello_output.contains("hello from fixture"));
    let missing = &response.tool_calls[1];
    assert_eq!(missing.is_error, Some(true));
    assert!(missing.output.as_deref().unwrap().contains("ENOENT"));

    let usage = usage_from_result(&prompt_result).expect("usage in prompt result");
    assert_eq!(usage.input_tokens, 1200);
    assert_eq!(usage.output_tokens, 48);
    assert_eq!(usage.cache_read_input_tokens, 900);
    assert_eq!(usage.cache_creation_input_tokens, 16);
    assert!(!prompt_was_cancelled(&prompt_result, false));
}

#[test]
fn ignores_session_info_and_kiro_extension_notifications() {
    for value in recorded_lines().iter().filter(|value| {
        value.pointer("/params/update/sessionUpdate") == Some(&json!("session_info_update"))
    }) {
        assert_eq!(parse_kiro_stream_item(value), None);
    }
    let extension =
        json!({"jsonrpc":"2.0", "method":"_kiro/sessions/changed", "params":{"upserted":[]}});
    assert_eq!(parse_kiro_stream_item(&extension), None);
}

#[test]
fn output_survives_status_only_updates_and_partial_metadata() {
    let mut response = empty_response(Some("kiro-test"));
    start_tool(&mut response);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "rawOutput":"file contents"}),
    );
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "title":"Read file", "rawInput":{"path":"b.txt"}}),
    );
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "status":"in_progress"}),
    );
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "status":"completed"}),
    );
    let tool = &response.tool_calls[0];
    assert_eq!(tool.output.as_deref(), Some("file contents"));
    assert_eq!(tool.name, "Read file");
    assert_eq!(tool.input, json!({"path":"b.txt"}));
    assert_eq!(tool.is_error, None);
}

#[test]
fn completed_tool_without_output_gets_empty_or_failure_placeholder() {
    let mut response = empty_response(None);
    start_tool(&mut response);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "status":"completed"}),
    );
    assert_eq!(response.tool_calls[0].output.as_deref(), Some(""));

    let mut response = empty_response(None);
    start_tool(&mut response);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "status":"failed"}),
    );
    assert_eq!(
        response.tool_calls[0].output.as_deref(),
        Some("Tool failed")
    );
    assert_eq!(response.tool_calls[0].is_error, Some(true));
}

#[test]
fn failed_tools_keep_their_error_and_output() {
    let mut response = empty_response(None);
    start_tool(&mut response);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "rawOutput":"Permission denied", "status":"failed"}),
    );
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"tool-1", "title":"Read denied file"}),
    );
    assert_eq!(response.tool_calls[0].is_error, Some(true));
    assert_eq!(
        response.tool_calls[0].output.as_deref(),
        Some("Permission denied")
    );
    assert_eq!(response.tool_calls[0].name, "Read denied file");
}

#[test]
fn terminal_tool_start_keeps_output_and_failed_status() {
    let mut response = empty_response(None);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call", "toolCallId":"tool-1", "title":"Read", "status":"failed", "rawOutput":"File not found"}),
    );
    assert_eq!(
        response.tool_calls[0].output.as_deref(),
        Some("File not found")
    );
    assert_eq!(response.tool_calls[0].is_error, Some(true));
}

#[test]
fn preserves_order_and_deduplicates_tool_blocks() {
    let mut response = empty_response(None);
    apply_stream_item(&mut response, KiroStreamItem::Text("Before ".into()));
    apply_stream_item(&mut response, KiroStreamItem::Text("tool".into()));
    start_tool(&mut response);
    start_tool(&mut response);
    apply_stream_item(
        &mut response,
        KiroStreamItem::Thinking("Check output".into()),
    );
    apply_stream_item(&mut response, KiroStreamItem::Text("After tool".into()));
    assert_eq!(response.content, "Before toolAfter tool");
    assert_eq!(response.tool_calls.len(), 1);
    assert_eq!(response.content_blocks.len(), 4);
    assert!(
        matches!(&response.content_blocks[0], ContentBlock::Text {text} if text == "Before tool")
    );
    assert!(
        matches!(&response.content_blocks[1], ContentBlock::ToolUse {tool_call_id} if tool_call_id == "tool-1")
    );
    assert!(
        matches!(&response.content_blocks[2], ContentBlock::Thinking {thinking} if thinking == "Check output")
    );
    assert!(
        matches!(&response.content_blocks[3], ContentBlock::Text {text} if text == "After tool")
    );
}

#[test]
fn updates_for_unknown_tools_are_dropped() {
    let mut response = empty_response(None);
    apply_update(
        &mut response,
        json!({"sessionUpdate":"tool_call_update", "toolCallId":"ghost", "rawOutput":"orphan", "status":"completed"}),
    );
    assert!(response.tool_calls.is_empty());
    assert!(response.content_blocks.is_empty());
}

#[test]
fn recovers_partial_cancelled_history_without_final_result() {
    let run: RunEntry = serde_json::from_value(json!({
        "run_id":"run-1", "user_message_id":"user-1", "user_message":"Read a file",
        "started_at":100, "status":"cancelled", "cancelled":true
    }))
    .unwrap();
    let lines = vec![
        json!({"type":"system","subtype":"init","session_id":"kiro-test"}).to_string(),
        notification(json!({"sessionUpdate":"agent_message_chunk", "content":{"type":"text","text":"Partial answer"}})).to_string(),
        notification(json!({"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read"})).to_string(),
        notification(json!({"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"partial output"})).to_string(),
        "{incomplete".into(),
    ];
    let message = parse_kiro_run_to_message(&lines, &run).unwrap();
    assert_eq!(message.content, "Partial answer");
    assert!(message.cancelled);
    assert_eq!(message.id, "assistant-run-1");
    assert_eq!(message.backend, Some(super::super::types::Backend::Kiro));
    assert_eq!(
        message.tool_calls[0].output.as_deref(),
        Some("partial output")
    );
    assert_eq!(message.content_blocks.len(), 2);
}

#[test]
fn history_result_line_sets_cancelled_and_usage() {
    let run: RunEntry = serde_json::from_value(json!({
        "run_id":"run-2", "user_message_id":"user-2", "user_message":"Hi",
        "started_at":100, "status":"completed"
    }))
    .unwrap();
    let lines = vec![
        notification(json!({"sessionUpdate":"agent_message_chunk", "content":{"type":"text","text":"  Hi there  "}})).to_string(),
        json!({"type":"result","session_id":"kiro-test","cancelled":true,
            "usage":{"input_tokens":7,"output_tokens":3,"cache_read_input_tokens":2,"cache_creation_input_tokens":1}})
        .to_string(),
    ];
    let message = parse_kiro_run_to_message(&lines, &run).unwrap();
    assert_eq!(message.content, "Hi there");
    assert!(message.cancelled);
    let usage = message.usage.expect("usage from result line");
    assert_eq!(
        (
            usage.input_tokens,
            usage.output_tokens,
            usage.cache_read_input_tokens,
            usage.cache_creation_input_tokens
        ),
        (7, 3, 2, 1)
    );
}

fn channel_reader() -> (mpsc::SyncSender<Result<String, String>>, KiroAcpReader) {
    // KiroAcpReader::new needs a real ChildStdout; tests feed the channel directly.
    let (sender, lines) = mpsc::sync_channel(128);
    (
        sender,
        KiroAcpReader {
            lines,
            cancelled: Arc::new(AtomicBool::new(false)),
            auto_approve: AtomicBool::new(false),
        },
    )
}

#[test]
fn reader_checks_deadline_before_waiting() {
    let (_sender, reader) = channel_reader();
    assert_eq!(
        reader.next(Instant::now()).unwrap_err(),
        "Kiro ACP response timed out"
    );
    // Nothing queued yet: a live deadline polls and yields no value.
    assert_eq!(
        reader
            .next(Instant::now() + Duration::from_secs(60))
            .unwrap(),
        None
    );
}

#[test]
fn reader_skips_non_json_and_reports_eof_and_read_errors() {
    let (sender, reader) = channel_reader();
    sender.send(Ok("not json".into())).unwrap();
    sender
        .send(Ok(
            json!({"id":5,"result":{"stopReason":"cancelled"}}).to_string()
        ))
        .unwrap();
    let deadline = Instant::now() + Duration::from_secs(5);
    assert_eq!(reader.next(deadline).unwrap(), None);
    assert_eq!(
        reader.next(deadline).unwrap().unwrap()["result"]["stopReason"],
        "cancelled"
    );
    sender.send(Err("pipe read error".into())).unwrap();
    assert_eq!(reader.next(deadline).unwrap_err(), "pipe read error");
    drop(sender);
    assert_eq!(
        reader.next(deadline).unwrap_err(),
        "Kiro ACP exited before responding"
    );
}

#[test]
fn reader_keeps_delivering_after_cancel_is_flagged() {
    // Cancellation is checked by the callers, not by next(): after session/cancel
    // the prompt loop must still drain the agent's cancelled stopReason reply.
    let (sender, reader) = channel_reader();
    reader.cancelled.store(true, Ordering::Release);
    sender
        .send(Ok(
            json!({"id":5,"result":{"stopReason":"cancelled"}}).to_string()
        ))
        .unwrap();
    let reply = reader
        .next(Instant::now() + Duration::from_secs(5))
        .unwrap()
        .unwrap();
    assert!(prompt_was_cancelled(&reply, false));
}

#[test]
fn cancel_is_a_session_notification_and_any_cancel_signal_wins() {
    assert_eq!(
        cancel_notification("sess-1"),
        json!({"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"sess-1"}})
    );
    assert!(cancel_notification("sess-1").get("id").is_none());

    let end_turn = json!({"id":5,"result":{"stopReason":"end_turn"}});
    let cancelled = json!({"id":5,"result":{"stopReason":"cancelled"}});
    assert!(!prompt_was_cancelled(&end_turn, false));
    assert!(prompt_was_cancelled(&end_turn, true));
    assert!(prompt_was_cancelled(&cancelled, false));
    assert!(!prompt_was_cancelled(&json!({"id":5,"result":{}}), false));
}

#[test]
fn session_load_resume_resends_client_inputs_with_selected_mode() {
    let init = json!({"result":{"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"http":true}}}});
    let mcp_servers = kiro_protocol::acp_mcp_servers(None, &init).unwrap();
    let meta = json!({"kiro":{"modeId": resolved_mode(Some("semantic_reviewer"), Some("plan"))}});
    let (method, params) = kiro_protocol::session_request(
        &init,
        Some("sess_saved"),
        Path::new("/repo"),
        mcp_servers.clone(),
        Some(&meta),
    )
    .unwrap();
    assert_eq!(method, "session/load");
    assert_eq!(
        params,
        json!({
            "sessionId":"sess_saved",
            "cwd":"/repo",
            "mcpServers": mcp_servers,
            "additionalDirectories":[],
            "_meta":{"kiro":{"modeId":"semantic_reviewer"}}
        })
    );
    // A session/load reply carries no sessionId; execute_kiro_child then keeps
    // the saved id, so the parser must report none rather than invent one.
    assert_eq!(
        session_id_from_response(&json!({"id":3,"result":{"configOptions":[]}})),
        None
    );
    assert_eq!(
        session_id_from_response(&json!({"id":3,"result":{"sessionId":"sess_new"}})).as_deref(),
        Some("sess_new")
    );

    let err = kiro_protocol::session_request(
        &json!({"result":{"agentCapabilities":{}}}),
        Some("sess_saved"),
        Path::new("/repo"),
        json!([]),
        None,
    )
    .unwrap_err();
    assert_eq!(
        err,
        "Kiro ACP cannot load the saved session. Start a new chat session."
    );
}

#[test]
fn usage_accepts_snake_and_camel_case_and_meta_location() {
    let meta = json!({"result":{"_meta":{"usage":{"input_tokens":4,"outputTokens":2}},"usage":{"inputTokens":99}}});
    let usage = usage_from_result(&meta).unwrap();
    assert_eq!((usage.input_tokens, usage.output_tokens), (4, 2));
    assert!(usage.cost_usd.is_none());
    assert!(usage_from_result(&json!({"result":{"stopReason":"end_turn"}})).is_none());
}
