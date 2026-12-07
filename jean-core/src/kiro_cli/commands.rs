//! Tauri commands for Kiro CLI management.

use serde::{Deserialize, Serialize};
use std::path::Path;
use std::time::Duration;
use tauri::AppHandle;

use super::config::{
    find_system_kiro_cli_binary, get_cli_binary_path, get_cli_dir, resolve_cli_binary,
};

const KIRO_INSTALL_URL: &str = "https://cli.kiro.dev/install";
const KIRO_MANIFEST_URL: &str = "https://prod.download.cli.kiro.dev/stable/latest/manifest.json";
const AUTH_TIMEOUT: Duration = Duration::from_secs(8);
const MODELS_TIMEOUT: Duration = Duration::from_secs(15);

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroCliStatus {
    pub installed: bool,
    pub version: Option<String>,
    pub path: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroAuthStatus {
    pub authenticated: bool,
    pub error: Option<String>,
    #[serde(default)]
    pub timed_out: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroPathDetection {
    pub found: bool,
    pub path: Option<String>,
    pub version: Option<String>,
    pub package_manager: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroReleaseInfo {
    pub version: String,
    pub tag_name: String,
    pub published_at: String,
    pub prerelease: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroModelInfo {
    pub id: String,
    pub label: String,
    #[serde(default)]
    pub is_default: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroAgentInfo {
    pub name: String,
    pub description: Option<String>,
    #[serde(default)]
    pub is_default: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct KiroInstallCommand {
    pub command: String,
    pub args: Vec<String>,
    pub description: String,
}

fn parse_version(output: &std::process::Output) -> Option<String> {
    let stdout = String::from_utf8_lossy(&output.stdout);
    stdout
        .split_whitespace()
        .find(|part| part.chars().any(|ch| ch.is_ascii_digit()))
        .map(|s| s.trim_start_matches('v').trim().to_string())
        .filter(|version| version.chars().any(|ch| ch.is_ascii_digit()))
}

fn parse_auth_status(stdout: &[u8]) -> KiroAuthStatus {
    let text = String::from_utf8_lossy(stdout);
    let trimmed = text.trim();
    let error: Option<String>;
    let authenticated: bool;
    if let Ok(value) = serde_json::from_str::<serde_json::Value>(trimmed) {
        let auth_bool = value
            .get("authenticated")
            .or_else(|| value.get("logged_in"))
            .or_else(|| value.get("session_status"))
            .and_then(|v| v.as_bool());
        authenticated = auth_bool.unwrap_or_else(|| {
            ["user", "email", "identity", "profile"].iter().any(|key| {
                value.get(key).is_some_and(|identity| {
                    identity.as_str().is_some_and(|val| !val.trim().is_empty())
                        || identity
                            .as_object()
                            .is_some_and(|object| !object.is_empty())
                })
            })
        });
        error = value
            .get("error")
            .or_else(|| value.get("message"))
            .and_then(|v| v.as_str())
            .filter(|message| !message.trim().is_empty() && !authenticated)
            .map(ToString::to_string);
    } else {
        let lower = trimmed.to_lowercase();
        authenticated = !lower.contains("not logged in")
            && !lower.contains("not signed in")
            && !lower.contains("login to")
            && (lower.contains("logged in")
                || lower.contains("signed in")
                || lower.contains("authenticated")
                || trimmed.contains("Email:"))
            || !trimmed.is_empty() && (lower.contains("email:") || lower.contains("profile:"));
        error = if authenticated || trimmed.is_empty() {
            None
        } else {
            Some(trimmed.to_string())
        };
    }
    KiroAuthStatus {
        authenticated,
        error,
        timed_out: false,
    }
}

fn parse_models_json(stdout: &[u8]) -> Vec<KiroModelInfo> {
    let text = String::from_utf8_lossy(stdout);
    let trimmed = text.trim();
    if let Ok(value) = serde_json::from_str::<serde_json::Value>(trimmed) {
        // Kiro marks the default via a top-level `default_model` id (its value
        // is usually "auto", the harness task-router). Fall back to a per-item
        // `is_default`/`default` flag for forward compatibility.
        let default_model = value
            .get("default_model")
            .or_else(|| value.get("defaultModel"))
            .and_then(|v| v.as_str())
            .map(str::to_string);
        let items = value
            .get("models")
            .or_else(|| value.get("modelList"))
            .and_then(|v| v.as_array())
            .or_else(|| value.as_array());
        if let Some(items) = items {
            let models = items
                .iter()
                .filter_map(|item| {
                    let id = item
                        .get("model_id")
                        .or_else(|| item.get("id"))
                        .or_else(|| item.get("modelId"))
                        .or_else(|| item.get("model_name"))
                        .or_else(|| item.get("name"))
                        .and_then(|v| v.as_str())?
                        .to_string();
                    let label = item
                        .get("label")
                        .or_else(|| item.get("displayName"))
                        .or_else(|| item.get("model_name"))
                        .or_else(|| item.get("name"))
                        .and_then(|v| v.as_str())
                        .unwrap_or(&id)
                        .to_string();
                    let is_default = default_model.as_deref() == Some(id.as_str())
                        || item
                            .get("is_default")
                            .or_else(|| item.get("default"))
                            .and_then(|v| v.as_bool())
                            .unwrap_or(false);
                    Some(KiroModelInfo {
                        id,
                        label,
                        is_default,
                    })
                })
                .collect::<Vec<_>>();
            return models;
        }
        if let Some(map) = value
            .get("models")
            .or_else(|| value.get("modelList"))
            .and_then(|v| v.as_object())
        {
            return map
                .iter()
                .map(|(id, item)| KiroModelInfo {
                    id: id.clone(),
                    label: item
                        .get("label")
                        .or_else(|| item.get("model_name"))
                        .or_else(|| item.get("name"))
                        .and_then(|v| v.as_str())
                        .unwrap_or(id)
                        .to_string(),
                    is_default: default_model.as_deref() == Some(id.as_str()),
                })
                .collect();
        }
    }
    // Fallback: treat each non-empty line as a model id.
    text.lines()
        .map(str::trim)
        .filter(|line| {
            !line.is_empty()
                && !line.starts_with('#')
                && !line.to_ascii_lowercase().starts_with("models")
        })
        .map(|line| KiroModelInfo {
            id: line.to_string(),
            label: line.to_string(),
            is_default: false,
        })
        .collect()
}

fn run_cli(path: &str, args: &[&str]) -> Result<Option<std::process::Output>, String> {
    let mut command = crate::platform::silent_command(path);
    command.args(args).stdin(std::process::Stdio::null());
    command
        .output()
        .map(Some)
        .map_err(|error| format!("Failed to run Kiro CLI: {error}"))
}

pub async fn check_kiro_cli_installed(app: AppHandle) -> Result<KiroCliStatus, String> {
    let path = resolve_cli_binary(&app);
    if !super::config::binary_exists(&path) {
        return Ok(KiroCliStatus {
            installed: false,
            version: None,
            path: None,
        });
    }
    let version = run_cli(path.to_string_lossy().as_ref(), &["--version"])
        .into_iter()
        .flatten()
        .find(|output| output.status.success())
        .and_then(|output| parse_version(&output));
    Ok(KiroCliStatus {
        installed: true,
        version,
        path: Some(path.to_string_lossy().to_string()),
    })
}

pub async fn detect_kiro_in_path(_app: AppHandle) -> Result<KiroPathDetection, String> {
    let Some(path) = find_system_kiro_cli_binary(&_app) else {
        return Ok(KiroPathDetection {
            found: false,
            path: None,
            version: None,
            package_manager: None,
        });
    };
    let version = run_cli(path.to_string_lossy().as_ref(), &["--version"])
        .into_iter()
        .flatten()
        .find(|output| output.status.success())
        .and_then(|output| parse_version(&output));
    Ok(KiroPathDetection {
        found: true,
        path: Some(path.to_string_lossy().to_string()),
        version,
        package_manager: None,
    })
}

pub async fn check_kiro_cli_auth(app: AppHandle) -> Result<KiroAuthStatus, String> {
    let path = resolve_cli_binary(&app);
    if !super::config::binary_exists(&path) {
        return Ok(KiroAuthStatus {
            authenticated: false,
            error: Some("Kiro CLI not installed".to_string()),
            timed_out: false,
        });
    }
    match run_cli(
        path.to_string_lossy().as_ref(),
        &["whoami", "--format", "json"],
    ) {
        Ok(Some(output)) => Ok(if output.status.success() {
            parse_auth_status(&output.stdout)
        } else {
            KiroAuthStatus {
                authenticated: false,
                error: Some("Not authenticated. Run `kiro-cli login`.".to_string()),
                timed_out: false,
            }
        }),
        Ok(None) => Ok(KiroAuthStatus {
            authenticated: false,
            error: Some("Kiro auth check timed out".to_string()),
            timed_out: true,
        }),
        Err(error) => Ok(KiroAuthStatus {
            authenticated: false,
            error: Some(error),
            timed_out: false,
        }),
    }
}

pub async fn list_kiro_models(app: AppHandle) -> Result<Vec<KiroModelInfo>, String> {
    let path = resolve_cli_binary(&app);
    if !super::config::binary_exists(&path) {
        return Ok(Vec::new());
    }
    let output = run_cli(
        path.to_string_lossy().as_ref(),
        &["chat", "--list-models", "--format", "json"],
    )
    .ok();
    let Some(Some(output)) = output else {
        return Ok(Vec::new());
    };
    if !output.status.success() {
        return Ok(Vec::new());
    }
    Ok(parse_models_json(&output.stdout))
}

pub async fn list_kiro_agents(app: AppHandle) -> Result<Vec<KiroAgentInfo>, String> {
    let path = resolve_cli_binary(&app);
    if !super::config::binary_exists(&path) {
        return Ok(Vec::new());
    }
    // `kiro-cli agent list` only emits human-readable text (no --format json).
    let output = run_cli(path.to_string_lossy().as_ref(), &["agent", "list"]).ok();
    let Some(Some(output)) = output else {
        return Ok(Vec::new());
    };
    if !output.status.success() {
        return Ok(Vec::new());
    }
    Ok(parse_agents_text(&output.stdout))
}

/// Remove ANSI escape sequences (e.g. `\x1b[38;5;244m`) so the agent list can
/// be parsed as plain text. The live CLI colorizes its output.
fn strip_ansi(input: &str) -> String {
    let mut out = String::with_capacity(input.len());
    let mut chars = input.chars();
    while let Some(ch) = chars.next() {
        if ch == '\x1b' {
            // Drop everything up to and including the final byte of the CSI
            // sequence (a letter such as `m`). Non-CSI escapes are rare here;
            // consume until a letter terminator to stay tolerant.
            for next in chars.by_ref() {
                if next.is_ascii_alphabetic() {
                    break;
                }
            }
        } else {
            out.push(ch);
        }
    }
    out
}

fn parse_agents_text(stdout: &[u8]) -> Vec<KiroAgentInfo> {
    let text = String::from_utf8_lossy(stdout);
    let clean = strip_ansi(&text);
    // Agent entries sit at a small indent (0 with a `* ` marker, or 2 spaces);
    // wrapped description text is indented far deeper. Anything indented beyond
    // this threshold is a continuation line, not a new agent.
    const CONTINUATION_INDENT: usize = 8;
    clean
        .lines()
        .filter_map(|raw| {
            let indent = raw.len() - raw.trim_start().len();
            if indent >= CONTINUATION_INDENT {
                return None;
            }
            let line = raw.trim();
            if line.is_empty() {
                return None;
            }
            // Skip the location header lines emitted before the agent list.
            if line.starts_with("Workspace:") || line.starts_with("Global:") {
                return None;
            }
            // A leading `* ` marks the current default agent.
            let (is_default, rest) = match line.strip_prefix("* ") {
                Some(rest) => (true, rest.trim_start()),
                None => (false, line),
            };
            let name = rest.split_whitespace().next()?.to_string();
            // Columns are [name] [scope] [description], separated by runs of
            // 2+ spaces. Descriptions contain single spaces, so split on 2+
            // spaces to isolate columns, then drop the scope column (first
            // field after the name) so it never leaks into the description.
            let after_name = rest[name.len()..].trim_start();
            let mut columns = after_name
                .split("  ")
                .map(str::trim)
                .filter(|c| !c.is_empty());
            let _scope = columns.next();
            let description = columns.collect::<Vec<_>>().join("  ");
            let description = description.trim();
            let description = if description.is_empty() {
                None
            } else {
                Some(description.to_string())
            };
            Some(KiroAgentInfo {
                name,
                description,
                is_default,
            })
        })
        .collect()
}

pub async fn get_kiro_cli_binary_path(app: AppHandle) -> Result<String, String> {
    Ok(get_cli_binary_path(&app)?.to_string_lossy().to_string())
}

pub async fn get_kiro_install_command(_app: AppHandle) -> Result<KiroInstallCommand, String> {
    Ok(KiroInstallCommand {
        command: "sh".to_string(),
        args: vec![
            "-c".to_string(),
            format!("curl -fsSL {KIRO_INSTALL_URL} | bash"),
        ],
        description: "Install Kiro CLI with the official installer".to_string(),
    })
}

pub async fn get_available_kiro_versions(_app: AppHandle) -> Result<Vec<KiroReleaseInfo>, String> {
    let client = reqwest::Client::builder()
        .timeout(Duration::from_secs(10))
        .build()
        .map_err(|e| format!("Failed to build Kiro HTTP client: {e}"))?;
    let response = client
        .get(KIRO_MANIFEST_URL)
        .send()
        .await
        .map_err(|e| format!("Failed to fetch Kiro manifest: {e}"))?;
    if !response.status().is_success() {
        return Ok(Vec::new());
    }
    let json: serde_json::Value = response
        .json()
        .await
        .map_err(|e| format!("Failed to parse Kiro manifest: {e}"))?;
    // The manifest carries the current release; expose it as a single entry.
    let version = json
        .get("version")
        .and_then(|v| v.as_str())
        .unwrap_or("latest")
        .trim_start_matches('v')
        .to_string();
    Ok(vec![KiroReleaseInfo {
        version: version.clone(),
        tag_name: version.clone(),
        published_at: String::new(),
        prerelease: version.contains('-'),
    }])
}

pub async fn check_kiro_cli_version_exists(
    _app: AppHandle,
    version: String,
) -> Result<bool, String> {
    let version = version.trim().trim_start_matches('v');
    Ok(version == "latest"
        || get_available_kiro_versions(_app)
            .await?
            .iter()
            .any(|release| release.version == version))
}

pub async fn install_kiro_cli(app: AppHandle, _version: Option<String>) -> Result<(), String> {
    let running_sessions = crate::chat::registry::get_running_sessions();
    if !running_sessions.is_empty() {
        let count = running_sessions.len();
        return Err(format!(
            "Cannot install Kiro CLI while {count} {} running. Please stop all active sessions first.",
            if count == 1 { "session is" } else { "sessions are" }
        ));
    }
    let install = get_kiro_install_command(app.clone()).await?;
    let status = crate::platform::silent_command(&install.command)
        .args(&install.args)
        .status()
        .map_err(|e| format!("Failed to run Kiro CLI installer: {e}"))?;
    if !status.success() {
        return Err("Kiro CLI installer failed. Run it manually to diagnose.".to_string());
    }
    Ok(())
}

pub async fn uninstall_kiro_cli(app: AppHandle) -> Result<(), String> {
    let running_sessions = crate::chat::registry::get_running_sessions();
    if !running_sessions.is_empty() {
        let count = running_sessions.len();
        return Err(format!(
            "Cannot uninstall Kiro CLI while {count} {} running. Please stop all active sessions first.",
            if count == 1 { "session is" } else { "sessions are" }
        ));
    }
    let dir = get_cli_dir(&app)?;
    if Path::new(&dir).exists() {
        std::fs::remove_dir_all(&dir)
            .map_err(|e| format!("Failed to remove Kiro CLI directory: {e}"))?;
    }
    Ok(())
}

pub async fn update_kiro_cli(app: AppHandle) -> Result<(), String> {
    install_kiro_cli(app, None).await
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    // ExitStatus::default() is a cross-platform success status. The parsers
    // under test read only stdout, so the exit code value is irrelevant here.
    fn output(_status: bool, stdout: &str) -> std::process::Output {
        std::process::Output {
            status: std::process::ExitStatus::default(),
            stdout: stdout.as_bytes().to_vec(),
            stderr: Vec::new(),
        }
    }

    #[test]
    fn parses_kiro_version_from_cli_output() {
        assert_eq!(
            parse_version(&output(true, "Kiro CLI v1.25.0\n")),
            Some("1.25.0".to_string())
        );
        assert_eq!(
            parse_version(&output(true, "kiro-cli 1.2.3\n")),
            Some("1.2.3".to_string())
        );
    }

    #[test]
    fn parses_auth_status_json_and_text() {
        assert!(
            parse_auth_status(r#"{"authenticated":true,"email":"dev@example.com"}"#.as_bytes())
                .authenticated
        );
        assert!(!parse_auth_status(r#"{"user":null,"email":null}"#.as_bytes()).authenticated);
        assert!(!parse_auth_status(b"Not logged in").authenticated);
        assert!(
            parse_auth_status(b"Logged in with Builder ID\nEmail: dev@example.com").authenticated
        );
    }

    #[test]
    fn parses_models_json_array_and_object() {
        let models = parse_models_json(
            json!({"models":[
                {"id":"claude-sonnet-4-6","label":"Claude Sonnet 4.6"},
                {"id":"gpt-5.6-sol","label":"GPT 5.6 Sol"}
            ]})
            .to_string()
            .as_bytes(),
        );
        assert_eq!(models.len(), 2);
        assert_eq!(models[0].id, "claude-sonnet-4-6");
        assert_eq!(models[1].label, "GPT 5.6 Sol");
    }

    #[test]
    fn parses_real_kiro_model_shape_with_default_model() {
        // Mirrors `kiro-cli chat --list-models --format json`: items carry
        // model_id/model_name/description and the default is a top-level
        // `default_model` id ("auto" = Kiro's task-router).
        let models = parse_models_json(
            json!({
                "models": [
                    {
                        "model_name": "auto",
                        "model_id": "auto",
                        "description": "Models chosen by task for optimal usage",
                        "context_window_tokens": 1_000_000
                    },
                    {
                        "model_name": "claude-sonnet-4.6",
                        "model_id": "claude-sonnet-4.6",
                        "description": "Claude Sonnet 4.6 model with 1M context window"
                    }
                ],
                "default_model": "auto"
            })
            .to_string()
            .as_bytes(),
        );
        assert_eq!(models.len(), 2);
        assert_eq!(models[0].id, "auto");
        assert_eq!(models[0].label, "auto");
        assert!(models[0].is_default);
        assert_eq!(models[1].id, "claude-sonnet-4.6");
        assert!(!models[1].is_default);
    }

    #[test]
    fn parses_agent_list_text_with_ansi_and_default_marker() {
        // Mirrors `kiro-cli agent list` with ANSI color codes, the location
        // header lines, a `* ` default marker, and (Built-in) scope tags.
        let sample = concat!(
            "Workspace: ~/jean/jean/kiro-acp-support/.kiro/agents\n",
            "Global:    ~/.kiro/agents\n",
            "\n",
            "* \x1b[1msenp-developer\x1b[0m       Global        Ericsson developer Kiro agent.\n",
            "  code-reviewer        Global        Professional code reviewer for SENP projects.\n",
            "  \x1b[38;5;244mkiro_default\x1b[0m         (Built-in)    Default agent\n"
        );
        let agents = parse_agents_text(sample.as_bytes());
        assert_eq!(agents.len(), 3);
        assert_eq!(agents[0].name, "senp-developer");
        assert!(agents[0].is_default);
        // The scope column (`Global`) is stripped; only the description remains.
        assert_eq!(
            agents[0].description.as_deref(),
            Some("Ericsson developer Kiro agent.")
        );
        assert_eq!(agents[1].name, "code-reviewer");
        assert!(!agents[1].is_default);
        assert_eq!(
            agents[1].description.as_deref(),
            Some("Professional code reviewer for SENP projects.")
        );
        // A `(Built-in)` scope is stripped the same way.
        assert_eq!(agents[2].name, "kiro_default");
        assert_eq!(agents[2].description.as_deref(), Some("Default agent"));
    }
}
