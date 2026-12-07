//! ACP v1 session and prompt helpers for Kiro CLI.
//! Kiro's ACP server follows the canonical ACP v1 wire shape with CLI V3.
//! See https://agentclientprotocol.com/protocol/v1/session-setup and
//! https://kiro.dev/docs/cli/v3/acp-migration/.
use serde_json::{json, Value};
use std::path::Path;

/// Kiro V3 uses `session/load` and requires the `loadSession` capability.
/// V3 does not persist cwd/mcpServers/additionalDirectories, so the client must
/// re-send them on every load. Register the session/update handler before load.
pub(crate) fn session_request(
    init: &Value,
    existing_id: Option<&str>,
    cwd: &Path,
    mcp_servers: Value,
    meta: Option<&Value>,
) -> Result<(&'static str, Value), String> {
    let mut params = json!({
        "cwd": cwd.to_string_lossy(),
        "mcpServers": mcp_servers,
        "additionalDirectories": [],
    });
    if let Some(meta) = meta {
        params["_meta"] = meta.clone();
    }
    if let Some(id) = existing_id.filter(|id| !id.is_empty()) {
        if init
            .pointer("/result/agentCapabilities/loadSession")
            .and_then(Value::as_bool)
            != Some(true)
        {
            return Err("Kiro ACP cannot load the saved session. Start a new chat session.".into());
        }
        params["sessionId"] = json!(id);
        Ok(("session/load", params))
    } else {
        Ok(("session/new", params))
    }
}

/// Resolve the advertised selector ID, including grouped select values.
/// See https://agentclientprotocol.com/protocol/v1/session-config-options.
pub(crate) fn config_selection(
    config_options: &Value,
    category_or_id: &str,
    requested: &str,
) -> Result<Option<(String, String)>, String> {
    super::devin_protocol::config_selection_for("Kiro", config_options, category_or_id, requested)
}

/// Text block first, then base64-encoded images when Kiro advertises image support.
pub(crate) fn prompt_blocks(
    message: &str,
    image_paths: &[String],
    init: &Value,
) -> Result<Value, String> {
    super::devin_protocol::prompt_blocks_for("Kiro", message, image_paths, init)
}

/// Translate Jean's MCP map to ACP v1 server entries.
pub(crate) fn acp_mcp_servers(config: Option<&str>, init: &Value) -> Result<Value, String> {
    super::devin_protocol::acp_mcp_servers_for("Kiro", config, init)
}

/// Include actual text contents even when the agent has no local file access.
pub(crate) fn embed_text_files(
    blocks: &mut Value,
    paths: &[String],
    init: &Value,
) -> Result<(), String> {
    super::devin_protocol::embed_text_files_for("Kiro", blocks, paths, init)
}

/// Advertised model selector ids (canonical ACP keeps a `model`/`effortLevel`
/// category). V3 removes `session/set_model` in favor of `session/set_config_option`.
pub(crate) fn config_id_for_model() -> &'static str {
    "model"
}
pub(crate) fn config_id_for_effort() -> &'static str {
    "effortLevel"
}

/// Kiro's agent axis IS the `mode` selector: ACP V3 folds the old `/agent`
/// command into "Change the advertised mode" and rejects the `--agent` launch
/// flag (see https://kiro.dev/docs/cli/v3/acp-migration/). The session only
/// advertises mode/memoryReflection/autopilot/contentCollection, so a selected
/// agent rides the `mode` selector rather than a dedicated category.
pub(crate) fn config_id_for_agent() -> &'static str {
    "mode"
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn loads_existing_sessions_only_when_supported_and_resends_client_inputs() {
        let init = json!({"result":{"agentCapabilities":{"loadSession":true}}});
        let (method, params) = session_request(
            &init,
            Some("old-session"),
            Path::new("/project"),
            json!([]),
            Some(&json!({"kiro":{"modeId":"build"}})),
        )
        .unwrap();
        assert_eq!(method, "session/load");
        assert_eq!(params["sessionId"], "old-session");
        assert_eq!(params["cwd"], "/project");
        assert_eq!(params["additionalDirectories"], json!([]));
        assert_eq!(params["_meta"]["kiro"]["modeId"], "build");
        assert_eq!(params["mcpServers"], json!([]));
        assert_eq!(
            session_request(
                &json!({}),
                Some("old-session"),
                Path::new("/project"),
                json!([]),
                None
            )
            .unwrap_err(),
            "Kiro ACP cannot load the saved session. Start a new chat session."
        );
        let (method, params) = session_request(
            &json!({}),
            None,
            Path::new("/project"),
            json!([{"name":"jean"}]),
            None,
        )
        .unwrap();
        assert_eq!(method, "session/new");
        assert_eq!(
            params,
            json!({"cwd":"/project","mcpServers":[{"name":"jean"}],"additionalDirectories":[]})
        );
        // An empty saved id starts a new session even without loadSession.
        assert_eq!(
            session_request(&json!({}), Some(""), Path::new("/p"), json!([]), None)
                .unwrap()
                .0,
            "session/new"
        );
    }

    #[test]
    fn config_selection_matches_grouped_values_and_category_fallback() {
        let options = json!([
            {"id":"model_picker", "category":"model", "type":"select", "options":[
                {"group":"anthropic", "name":"Anthropic", "options":[{"value":"claude-opus-4.6"}]},
                {"value":"auto"}
            ]}
        ]);
        assert_eq!(
            config_selection(&options, "model", "claude-opus-4.6").unwrap(),
            Some(("model_picker".into(), "claude-opus-4.6".into()))
        );
        assert_eq!(
            config_selection(&options, "model", "auto").unwrap(),
            Some(("model_picker".into(), "auto".into()))
        );
        assert_eq!(
            config_selection(&json!(null), "model", "auto").unwrap(),
            None
        );
    }

    #[test]
    fn config_selection_errors_keep_kiro_wording() {
        let options = json!([
            {"id":"model", "category":"model", "type":"select", "options":[{"value":"auto"}]},
            {"id":"autopilot", "category":"autopilot", "type":"boolean"},
            {"category":"effortLevel", "type":"select", "options":[{"value":"high"}]}
        ]);
        assert_eq!(
            config_selection(&options, "model", "missing").unwrap_err(),
            "Kiro ACP does not offer 'missing' for 'model'."
        );
        assert_eq!(
            config_selection(&options, "autopilot", "true").unwrap_err(),
            "Kiro ACP does not offer 'true' for 'autopilot'."
        );
        assert_eq!(
            config_selection(&options, "effortLevel", "high").unwrap_err(),
            "Kiro ACP returned a configuration option without an ID"
        );
    }

    #[test]
    fn prompt_blocks_send_text_and_gate_images_with_kiro_wording() {
        let no_images = json!({"result":{"agentCapabilities":{}}});
        assert_eq!(
            prompt_blocks("hello", &[], &no_images).unwrap(),
            json!([{"type":"text","text":"hello"}])
        );
        assert_eq!(
            prompt_blocks("hello", &["/x.png".to_string()], &no_images).unwrap_err(),
            "This Kiro ACP server does not support images."
        );

        let images = json!({"result":{"agentCapabilities":{"promptCapabilities":{"image":true}}}});
        let dir = tempfile::tempdir().unwrap();
        let png = dir.path().join("a.png");
        std::fs::write(&png, b"\x89PNG\r\n\x1a\nrest").unwrap();
        let png = png.to_string_lossy().to_string();
        let blocks = prompt_blocks("look", std::slice::from_ref(&png), &images).unwrap();
        assert_eq!(blocks[0], json!({"type":"text","text":"look"}));
        assert_eq!(blocks[1]["type"], "image");
        assert_eq!(blocks[1]["mimeType"], "image/png");

        let txt = dir.path().join("a.txt");
        std::fs::write(&txt, b"plain").unwrap();
        let txt = txt.to_string_lossy().to_string();
        assert_eq!(
            prompt_blocks("look", std::slice::from_ref(&txt), &images).unwrap_err(),
            format!("Unsupported image format for '{txt}'. Use PNG, JPEG, GIF, or WebP.")
        );
        let dir_path = dir.path().to_string_lossy().to_string();
        assert_eq!(
            prompt_blocks("look", std::slice::from_ref(&dir_path), &images).unwrap_err(),
            format!("Image '{dir_path}' is not a regular file.")
        );
        let missing = dir.path().join("missing.png").to_string_lossy().to_string();
        assert!(
            prompt_blocks("look", std::slice::from_ref(&missing), &images)
                .unwrap_err()
                .starts_with(&format!("Cannot open image '{missing}'"))
        );
    }

    #[test]
    fn mcp_servers_convert_and_error_with_kiro_wording() {
        assert_eq!(acp_mcp_servers(None, &json!({})).unwrap(), json!([]));
        let config = r#"{"mcpServers":{"local":{"command":"srv","args":["-v"]}}}"#;
        assert_eq!(
            acp_mcp_servers(Some(config), &json!({})).unwrap(),
            json!([{"name":"local","command":"srv","args":["-v"],"env":[]}])
        );
        assert!(acp_mcp_servers(Some("{"), &json!({}))
            .unwrap_err()
            .starts_with("Invalid Kiro MCP configuration: "));
        assert_eq!(
            acp_mcp_servers(Some("{}"), &json!({})).unwrap_err(),
            "Kiro MCP configuration must contain an mcpServers object"
        );
        let remote = r#"{"mcpServers":{"remote":{"url":"https://example.com/mcp"}}}"#;
        assert_eq!(
            acp_mcp_servers(Some(remote), &json!({})).unwrap_err(),
            "Kiro ACP does not support 'http' MCP server 'remote'."
        );
    }

    #[test]
    fn text_attachments_embed_and_error_with_kiro_wording() {
        let dir = tempfile::tempdir().unwrap();
        let small = dir.path().join("notes.txt");
        std::fs::write(&small, "hi").unwrap();
        let small = small.to_string_lossy().to_string();
        let mut blocks = json!([{"type":"text","text":"look"}]);
        embed_text_files(&mut blocks, std::slice::from_ref(&small), &json!({})).unwrap();
        assert_eq!(
            blocks[1],
            json!({"type":"text","text":format!("Text attachment: {small}\n\nhi")})
        );

        let large = dir.path().join("large.txt");
        std::fs::write(&large, vec![b'a'; 2 * 1024 * 1024 + 1]).unwrap();
        let large = large.to_string_lossy().to_string();
        let mut blocks = json!([]);
        assert_eq!(
            embed_text_files(&mut blocks, &[large], &json!({})).unwrap_err(),
            "Kiro text attachments exceed the 2 MiB limit."
        );
        assert_eq!(
            embed_text_files(&mut json!({}), &[], &json!({})).unwrap_err(),
            "Kiro prompt blocks must be an array"
        );
    }

    #[test]
    fn config_selection_resolves_model_and_effort() {
        let options = json!([
            {"id":"model", "category":"model", "type":"select", "options":[{"value":"claude-sonnet-4-6"}]},
            {"id":"effortLevel", "category":"effortLevel", "type":"select", "options":[{"value":"high"}]}
        ]);
        assert_eq!(
            config_selection(&options, "model", "claude-sonnet-4-6").unwrap(),
            Some(("model".into(), "claude-sonnet-4-6".into()))
        );
        assert_eq!(
            config_selection(&options, "effortLevel", "high").unwrap(),
            Some(("effortLevel".into(), "high".into()))
        );
        assert!(config_selection(&options, "model", "missing").is_err());
        assert_eq!(config_selection(&options, "nope", "value").unwrap(), None);
    }

    #[test]
    fn config_selection_resolves_agent_as_mode() {
        // The agent axis rides the `mode` selector (config_id_for_agent()).
        let options = json!([
            {"id":"mode", "category":"mode", "type":"select", "options":[
                {"value":"vibe"},
                {"value":"plan"},
                {"value":"semantic_reviewer"}
            ]}
        ]);
        assert_eq!(config_id_for_agent(), "mode");
        // An advertised agent resolves to a (mode, agent) selection.
        assert_eq!(
            config_selection(&options, config_id_for_agent(), "semantic_reviewer").unwrap(),
            Some(("mode".into(), "semantic_reviewer".into()))
        );
        // A custom/un-advertised agent is an error so configure_session skips it
        // and lets Kiro keep its default.
        assert!(config_selection(&options, config_id_for_agent(), "code-reviewer").is_err());
    }
}
