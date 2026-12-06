use jeanmcp_ref::*;
use serde_json::json;

fn codex_item(command: &str, mode: &str, label: &str) -> toml_edit::Item {
    let mut table = toml_edit::Table::new();
    table["command"] = toml_edit::value(command);
    table["args"] = toml_edit::value(toml_edit::Array::from_iter(["--jean-mcp-stdio"]));
    let mut env = toml_edit::InlineTable::new();
    env.insert("JEAN_MCP_SOCKET", "/tmp/jean.sock".into());
    env.insert("JEAN_MCP_TOKEN", "tok".into());
    env.insert("JEAN_MCP_SESSION", label.into());
    env.insert("JEAN_MCP_DEPTH", "0".into());
    env.insert("JEAN_MCP_MODE", mode.into());
    table["env"] = toml_edit::value(env);
    table["enabled"] = toml_edit::value(true);
    toml_edit::Item::Table(table)
}

fn main() {
    let mut out: Vec<serde_json::Value> = Vec::new();
    let v = json!({"type":"stdio","command":"/c","args":["--jean-mcp-stdio"],"env":{"A":"1","B":"<&>"}});
    let patch_cases: Vec<(&str, &str, &str, &str)> = vec![
        ("patch/empty-object", "{}", "mcpServers", "jean"),
        ("patch/comments", "{\n  // keep this\n  \"mcp\": {\n    \"existing\": { \"url\": \"x\" } // existing comment\n  }\n}", "mcp", "jean-dev"),
        ("patch/nested-missing", "{\n// Keep me\n\"mcp\": {\"legacy\": {\"type\":\"remote\"}}\n}", "mcp.servers", "orbit"),
        ("patch/replace-tabs", "{\n\t\"mcpServers\": {\n\t\t\"jean\": {\"old\": 1},\n\t\t\"b\": 2\n\t}\n}\n", "mcpServers", "jean"),
        ("patch/trailing-comma", "{\"a\": 1,}", "mcpServers", "jean"),
        ("patch/missing-two", "{\"theme\":\"x\"}", "mcp.servers", "jean"),
        ("patch/block-comment", "/* head */ {\n    \"x\": [1, 2], /* tail */\n    \"mcpServers\": {}\n}", "mcpServers", "jean"),
        ("patch/escaped-key", "{\"mcp\\u0053ervers\": {\"a\\\"b\": 1}}", "mcpServers", "jean"),
    ];
    for (label, input, container, key) in patch_cases {
        out.push(json!({"name": label, "op": "patch", "input": input, "container": container, "key": key, "want": patch_jsonc_object_property(input, container, key, &v).unwrap()}));
    }
    let remove_cases: Vec<(&str, &str, &str, &str)> = vec![
        ("remove/first", "{\n  // keep\n  \"mcpServers\": {\n    \"a\": {\"url\": \"x\"},\n    \"b\": {\"url\": \"y\"}\n  }\n}\n", "mcpServers", "a"),
        ("remove/comment-after", "{\"mcpServers\": {\"a\": 1 /* c */, \"b\": 2}}", "mcpServers", "a"),
        ("remove/nested", "{\"mcp\": {\"servers\": {\"x\": {}, \"y\": {}}, \"x\": 1}}", "mcp.servers", "y"),
    ];
    for (label, input, container, key) in remove_cases {
        out.push(json!({"name": label, "op": "remove", "input": input, "container": container, "key": key, "want": remove_jsonc_object_property(input, container, key).unwrap().unwrap()}));
    }
    let toml_cases: Vec<(&str, &str, bool, &str)> = vec![
        ("toml/empty", "", false, "/tmp/Jean Dev.app/Contents/MacOS/jean"),
        ("toml/grok-clear", "# keep me\ndisabled_mcp_servers = [\"jean\", \"other\"]\n\n[cli]\ninstaller = \"npm\"\n", true, "/usr/bin/jean"),
        ("toml/grok-clear-trailing", "disabled_mcp_servers = [\n  \"other\", # why\n  \"jean\",\n]\nmodel = \"x\"\n", true, "/usr/bin/jean"),
        ("toml/replace-in-place", "model = \"x\"\n\n[mcp_servers.jean]\ncommand = \"old\"\nenv = { A = \"1\" }\n\n# next\n[mcp_servers.fs]\ncommand = \"npx\"\n", false, "/usr/bin/jean"),
        ("toml/append-after-servers", "# global comment\nmodel = \"gpt-5.5\"\n\n# existing server\n[mcp_servers.filesystem]\ncommand = \"npx\"\n", false, "/usr/bin/jean"),
        ("toml/no-trailing-newline", "model = \"gpt-5\"", false, "/usr/bin/jean"),
        ("toml/windows-path", "", false, "C:\\Program Files\\Jean\\jean.exe"),
    ];
    for (label, input, clear, command) in toml_cases {
        let mut doc: toml_edit::DocumentMut = input.parse().unwrap();
        if !doc.as_table().contains_key("mcp_servers") { doc["mcp_servers"] = toml_edit::Item::Table(toml_edit::Table::new()); }
        doc["mcp_servers"]["jean"] = codex_item(command, "prod", "manual-prod");
        if clear { remove_name_from_disabled_mcp_servers(&mut doc, "jean"); }
        out.push(json!({"name": label, "op": "toml-install", "input": input, "clear": clear, "command": command, "want": doc.to_string()}));
    }
    for (label, input, backend, headers) in [
        ("remote-toml/codex-headers", "# Keep me\nother = true\n", "codex", true),
        ("remote-toml/grok-headers", "[mcp_servers.a]\nurl = \"x\"\n", "grok", true),
        ("remote-toml/codex-plain", "# Keep me\nother = true\n", "codex", false),
    ] {
        let mut doc: toml_edit::DocumentMut = input.parse().unwrap();
        let mut table = toml_edit::Table::new();
        table["url"] = toml_edit::value("https://orbit.test/mcp");
        if headers {
            let mut values = toml_edit::Table::new();
            values["Authorization"] = toml_edit::value("Bearer t");
            table[if backend == "grok" { "headers" } else { "http_headers" }] = toml_edit::Item::Table(values);
        }
        if doc.get("mcp_servers").is_none() { doc["mcp_servers"] = toml_edit::Item::Table(toml_edit::Table::new()); }
        doc["mcp_servers"]["orbit"] = toml_edit::Item::Table(table);
        out.push(json!({"name": label, "op": "toml-remote", "input": input, "backend": backend, "headers": headers, "want": doc.to_string()}));
    }
    for (label, input) in [
        ("remove-toml/middle", "# Keep me\nother = true\n\n[mcp_servers.orbit]\nurl = \"a\"\n\n[mcp_servers.orbit.http_headers]\nA = \"b\"\n\n[mcp_servers.second]\nurl = \"b\"\n"),
        ("remove-toml/disabled", "disabled_mcp_servers = [\"orbit\"]\n[mcp_servers.second]\nurl = \"b\"\n[mcp_servers.orbit]\nurl = \"a\"\n"),
    ] {
        let mut doc: toml_edit::DocumentMut = input.parse().unwrap();
        doc.get_mut("mcp_servers").and_then(|i| i.as_table_like_mut()).and_then(|s| s.remove("orbit")).unwrap();
        remove_name_from_disabled_mcp_servers(&mut doc, "orbit");
        out.push(json!({"name": label, "op": "toml-remove", "input": input, "want": doc.to_string()}));
    }
    println!("{}", serde_json::to_string_pretty(&out).unwrap());
}
