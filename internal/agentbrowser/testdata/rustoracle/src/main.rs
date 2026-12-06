// Runs the TOML edits of jean-core/src/agent_browser/mod.rs (install_toml_server,
// remove_toml_server) on every testdata/toml/<case>.toml and writes
// <case>.{install,grok,remove}.rust.out. The bodies below are copied from
// mod.rs with file IO removed; keep them in sync when that file changes.
use std::path::Path;

const MCP_SERVER_NAME: &str = "agent-browser";
const RESTORE_ENV: &str = "AGENT_BROWSER_RESTORE";
const RESTORE_KEY: &str = "jean";
const COMMAND: &str = "/usr/bin/agent-browser";
const ENV: [(&str, &str); 3] = [
    ("AGENT_BROWSER_RESTORE", "jean"),
    ("AGENT_BROWSER_IDLE_TIMEOUT_MS", "900000"),
    ("AGENT_BROWSER_SCREENSHOT_DIR", r"C:\Users\me\com.jean.desktop\browser-screenshots"),
];

fn codex_table_item() -> toml_edit::Item {
    let mut table = toml_edit::Table::new();
    table["command"] = toml_edit::value(COMMAND.to_string());
    table["args"] = toml_edit::value(toml_edit::Array::from_iter(["mcp"]));
    let mut env = toml_edit::InlineTable::new();
    for (key, value) in ENV {
        env.insert(key, value.into());
    }
    table["env"] = toml_edit::value(env);
    table["enabled"] = toml_edit::value(true);
    toml_edit::Item::Table(table)
}

fn install(content: &str, clear_disabled_list: bool) -> Result<String, String> {
    let mut doc = if content.trim().is_empty() {
        toml_edit::DocumentMut::new()
    } else {
        content
            .parse::<toml_edit::DocumentMut>()
            .map_err(|e| format!("parse: {e}"))?
    };
    if !doc.as_table().contains_key("mcp_servers") {
        doc["mcp_servers"] = toml_edit::Item::Table(toml_edit::Table::new());
    }
    doc["mcp_servers"][MCP_SERVER_NAME] = codex_table_item();
    if clear_disabled_list {
        if let Some(item) = doc.get_mut("disabled_mcp_servers") {
            if let Some(arr) = item.as_array_mut() {
                let mut i = 0;
                while i < arr.len() {
                    let is_match = arr
                        .get(i)
                        .and_then(|v| v.as_str())
                        .is_some_and(|s| s == MCP_SERVER_NAME);
                    if is_match {
                        arr.remove(i);
                    } else {
                        i += 1;
                    }
                }
            }
        }
    }
    let updated = doc.to_string();
    updated
        .parse::<toml_edit::DocumentMut>()
        .map_err(|e| format!("Generated invalid TOML: {e}"))?;
    Ok(updated)
}

fn remove(content: &str) -> Result<Option<String>, String> {
    let mut doc = content
        .parse::<toml_edit::DocumentMut>()
        .map_err(|e| format!("parse: {e}"))?;
    let is_jean = doc
        .get("mcp_servers")
        .and_then(|servers| servers.get(MCP_SERVER_NAME))
        .and_then(|server| server.get("env"))
        .and_then(|env| env.get(RESTORE_ENV))
        .and_then(|value| value.as_str())
        == Some(RESTORE_KEY);
    if !is_jean {
        return Ok(None);
    }
    if let Some(servers) = doc
        .get_mut("mcp_servers")
        .and_then(|item| item.as_table_like_mut())
    {
        servers.remove(MCP_SERVER_NAME);
    }
    Ok(Some(doc.to_string()))
}

fn render<T>(result: std::thread::Result<Result<T, String>>, show: impl Fn(T) -> String) -> String {
    match result {
        Ok(Ok(v)) => show(v),
        Ok(Err(e)) => format!("ERROR: {e}\n"),
        Err(_) => "PANIC\n".to_string(),
    }
}

fn main() {
    let dir = std::env::args().nth(1).expect("testdata/toml dir");
    std::panic::set_hook(Box::new(|_| {}));
    let mut paths: Vec<_> = std::fs::read_dir(&dir)
        .unwrap()
        .map(|e| e.unwrap().path())
        .filter(|p| p.extension().is_some_and(|e| e == "toml"))
        .collect();
    paths.sort();
    for path in paths {
        let content = std::fs::read_to_string(&path).unwrap();
        let stem = path.file_stem().unwrap().to_string_lossy().to_string();
        let out = |kind: &str, text: String| {
            std::fs::write(Path::new(&dir).join(format!("{stem}.{kind}.rust.out")), text).unwrap()
        };
        out("install", render(std::panic::catch_unwind(|| install(&content, false)), |s| s));
        out("grok", render(std::panic::catch_unwind(|| install(&content, true)), |s| s));
        out(
            "remove",
            render(std::panic::catch_unwind(|| remove(&content)), |s| {
                s.unwrap_or_else(|| "UNCHANGED\n".to_string())
            }),
        );
    }
}
