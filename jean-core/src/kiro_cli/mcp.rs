//! MCP server discovery for Kiro CLI.

use crate::chat::mcp_external::{self, ExternalServer};
use tauri::AppHandle;

/// Run `kiro-cli mcp list` and return its stdout.
pub fn run_mcp_list(app: &AppHandle) -> Result<String, String> {
    let cli_path = super::config::resolve_cli_binary(app);
    if !crate::kiro_cli::config::binary_exists(&cli_path) {
        return Err("Kiro CLI not installed".to_string());
    }
    let cli_str = cli_path.to_string_lossy().into_owned();
    let output = crate::platform::silent_command(&cli_str)
        .args(["mcp", "list"])
        .output()
        .map_err(|e| format!("Failed to run kiro-cli mcp list: {e}"))?;
    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        return Err(format!("kiro-cli mcp list failed: {stderr}"));
    }
    Ok(String::from_utf8_lossy(&output.stdout).to_string())
}

/// Parse `kiro-cli mcp list` output into external servers. Kiro's output is a
/// simple table with a name and a transport/command per server.
pub fn parse_mcp_list_output(output: &str) -> Vec<ExternalServer> {
    let mut servers: Vec<ExternalServer> = Vec::new();
    for line in crate::cursor_cli::mcp::strip_ansi(output).lines() {
        let text = line.trim();
        if text.is_empty() || text.starts_with(['┌', '└', '│']) {
            continue;
        }
        let (name, rest) = text.split_once(char::is_whitespace).unwrap_or((text, ""));
        if name.is_empty() || name == "Name" || name == "MCP" || name == "Server" {
            continue;
        }
        let mut server = ExternalServer::new(name.trim_matches(['●', '└', '│']).trim(), "", "cli");
        server.target = rest.trim().to_string();
        servers.push(server);
    }
    servers
}

/// Discover Kiro MCP servers. Uses the CLI's own list output; Jean-managed
/// workspace/project MCP config is appended separately via the shared discovery.
pub fn get_mcp_servers(
    app: &AppHandle,
    worktree_path: Option<&str>,
) -> Vec<crate::chat::McpServerInfo> {
    let mut servers = Vec::new();
    if let Ok(output) = run_mcp_list(app) {
        if !output.trim().is_empty() {
            mcp_external::append("kiro", worktree_path, &mut servers);
        }
    }
    servers
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_kiro_mcp_list_output() {
        let output = "\u{1b}[0m\nName        Transport\nfilesystem  stdio\nnotion      http\n";
        let servers = parse_mcp_list_output(output);
        assert_eq!(servers.len(), 2);
        assert_eq!(servers[0].name, "filesystem");
        assert_eq!(servers[0].target, "stdio");
        assert_eq!(servers[1].name, "notion");
    }
}
