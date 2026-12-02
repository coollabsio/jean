//! Tauri commands for Claude CLI management

use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::OnceLock;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use tauri::AppHandle;
use tokio::sync::Mutex as AsyncMutex;

use super::config::{
    ensure_cli_dir, get_cli_binary_path, get_cli_dir, get_wsl_cli_binary_path, get_wsl_cli_dir,
    resolve_cli_binary,
};
use crate::http_server::EmitExt;
#[cfg(target_os = "macos")]
use crate::platform::silent_command;

/// Extract semver version number from a version string
/// Handles formats like: "1.0.28", "v1.0.28", "Claude CLI 1.0.28"
fn extract_version_number(version_str: &str) -> String {
    // Try to find a semver-like pattern (digits.digits.digits)
    for word in version_str.split_whitespace() {
        let trimmed = word.trim_start_matches('v');
        // Check if it looks like a version number (starts with digit, contains dots)
        if trimmed
            .chars()
            .next()
            .map(|c| c.is_ascii_digit())
            .unwrap_or(false)
            && trimmed.contains('.')
        {
            return trimmed.to_string();
        }
    }
    // Fallback: return original string
    version_str.to_string()
}

/// Base URL for Claude CLI binary distribution
const CLAUDE_DIST_BUCKET: &str =
    "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases";
const CLAUDE_CREDENTIALS_FILE: &str = ".claude/.credentials.json";
const CLAUDE_KEYCHAIN_SERVICE: &str = "Claude Code-credentials";
const CLAUDE_USAGE_URL: &str = "https://api.anthropic.com/api/oauth/usage";
const CLAUDE_REFRESH_URL: &str = "https://platform.claude.com/v1/oauth/token";
const CLAUDE_OAUTH_CLIENT_ID: &str = "9d1c250a-e61b-44d9-88ed-5944d1962f5e";
/// Matches Claude Code / OpenUsage refresh scopes (includes file_upload).
const CLAUDE_OAUTH_SCOPES: &str =
    "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload";
const CLAUDE_USAGE_CACHE_TTL_SECS: u64 = 5 * 60;
/// Max age of the last OAuth API fetch while `rate_limit_event`s from Claude runs
/// keep session/weekly fresh (sonnet weekly + extra usage only come from the API).
const CLAUDE_USAGE_API_TTL_SECS: u64 = 30 * 60;
/// Stale cache is still served on 429 / transient API failures (OpenUsage pattern).
const CLAUDE_USAGE_STALE_CACHE_MAX_SECS: u64 = 24 * 60 * 60;
/// Cooldown after a 429 without a usable `Retry-After` header.
const CLAUDE_USAGE_DEFAULT_COOLDOWN_SECS: u64 = 5 * 60;
const CLAUDE_USAGE_USER_AGENT: &str = "claude-code/2.1.69";
static CLAUDE_USAGE_FETCH_LOCK: OnceLock<AsyncMutex<()>> = OnceLock::new();
/// Epoch seconds until which the usage API must not be called (after a 429).
static CLAUDE_USAGE_COOLDOWN_UNTIL: AtomicU64 = AtomicU64::new(0);

fn claude_usage_fetch_lock() -> &'static AsyncMutex<()> {
    CLAUDE_USAGE_FETCH_LOCK.get_or_init(|| AsyncMutex::new(()))
}

/// Status of the Claude CLI installation
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ClaudeCliStatus {
    /// Whether Claude CLI is installed
    pub installed: bool,
    /// Installed version (if any)
    pub version: Option<String>,
    /// Path to the CLI binary (if installed)
    pub path: Option<String>,
    /// Whether the CLI supports the `auth` subcommand (older CLIs lack it)
    #[serde(default)]
    pub supports_auth_command: bool,
}

/// Information about a Claude CLI release from GitHub
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ReleaseInfo {
    /// Version string (e.g., "1.0.0")
    pub version: String,
    /// Git tag name (e.g., "v1.0.0")
    pub tag_name: String,
    /// Publication date in ISO format
    pub published_at: String,
    /// Whether this is a prerelease
    pub prerelease: bool,
}

/// Progress event for CLI installation
#[derive(Debug, Clone, Serialize)]
pub struct InstallProgress {
    /// Current stage of installation
    pub stage: String,
    /// Progress message
    pub message: String,
    /// Percentage complete (0-100)
    pub percent: u8,
}

/// Check if Claude CLI is installed and get its status
pub async fn check_claude_cli_installed(app: AppHandle) -> Result<ClaudeCliStatus, String> {
    log::trace!("Checking Claude CLI installation status");

    let wsl = crate::platform::get_wsl_config();
    let binary_path = resolve_cli_binary(&app);

    // In WSL mode, `binary_path` is either an absolute Unix path (Jean-managed
    // install inside the distro) or a bare tool name ("claude" for system
    // PATH). Neither form satisfies `.exists()` on the Windows filesystem —
    // verify inside WSL. Absolute paths use `test -x` (Jean install location
    // is not on $PATH); bare names use `which`.
    if wsl.enabled {
        let tool = binary_path.to_string_lossy().to_string();
        let installed = if tool.starts_with('/') {
            crate::platform::wsl_file_executable(&wsl.distro, &tool)
        } else {
            crate::platform::check_wsl_tool(&wsl.distro, &tool)
        };
        if !installed {
            log::trace!("Claude CLI not found inside WSL distro {}", wsl.distro);
            return Ok(ClaudeCliStatus {
                installed: false,
                version: None,
                path: None,
                supports_auth_command: false,
            });
        }
        let raw_ver = crate::platform::wsl_tool_version(&wsl.distro, &tool);
        let version = raw_ver.map(|v| extract_version_number(&v));
        let supports_auth_command = version
            .as_ref()
            .map(|v| {
                v.split('.')
                    .next()
                    .and_then(|major| major.parse::<u32>().ok())
                    .unwrap_or(0)
                    >= 1
            })
            .unwrap_or(false);
        return Ok(ClaudeCliStatus {
            installed: true,
            version,
            path: Some(tool),
            supports_auth_command,
        });
    }

    if !binary_path.exists() {
        log::trace!("Claude CLI not found at {:?}", binary_path);
        return Ok(ClaudeCliStatus {
            installed: false,
            version: None,
            path: None,
            supports_auth_command: false,
        });
    }

    // Try to get the version by running claude --version
    // Use the binary directly - shell wrapper causes PowerShell parsing issues on Windows
    let version = match crate::platform::cli_command(&binary_path.to_string_lossy(), None)
        .arg("--version")
        .output()
    {
        Ok(output) => {
            if output.status.success() {
                let version_str = String::from_utf8_lossy(&output.stdout).trim().to_string();
                log::trace!("Claude CLI raw version output: {}", version_str);
                // claude --version returns just the version number like "1.0.28"
                // but handle any prefix like "v1.0.28" or "Claude CLI 1.0.28"
                let version = extract_version_number(&version_str);
                log::trace!("Claude CLI parsed version: {}", version);
                Some(version)
            } else {
                log::warn!("Failed to get Claude CLI version");
                None
            }
        }
        Err(e) => {
            log::warn!("Failed to execute Claude CLI: {}", e);
            None
        }
    };

    // Infer auth support from version instead of spawning another process.
    // The `auth` subcommand was added in Claude CLI ~1.0.16; all 1.x+ versions have it.
    let supports_auth_command = version
        .as_ref()
        .map(|v| {
            v.split('.')
                .next()
                .and_then(|major| major.parse::<u32>().ok())
                .unwrap_or(0)
                >= 1
        })
        .unwrap_or(false);
    log::trace!(
        "Claude CLI supports auth command: {supports_auth_command} (inferred from version)"
    );

    Ok(ClaudeCliStatus {
        installed: true,
        version,
        path: Some(binary_path.to_string_lossy().to_string()),
        supports_auth_command,
    })
}

/// npm package metadata for version listing
#[derive(Debug, Deserialize)]
struct NpmPackageInfo {
    versions: std::collections::HashMap<String, serde_json::Value>,
    time: std::collections::HashMap<String, String>,
    #[serde(rename = "dist-tags")]
    dist_tags: std::collections::HashMap<String, String>,
}

/// Platform-specific release information from manifest
#[derive(Debug, Deserialize)]
struct PlatformInfo {
    checksum: String,
}

/// Release manifest containing checksums for all platforms
#[derive(Debug, Deserialize)]
struct Manifest {
    platforms: std::collections::HashMap<String, PlatformInfo>,
}

/// Parse version string into comparable parts
fn parse_version(version: &str) -> Vec<u32> {
    version.split('.').filter_map(|s| s.parse().ok()).collect()
}

/// Get available Claude CLI versions from npm registry
pub async fn get_available_cli_versions() -> Result<Vec<ReleaseInfo>, String> {
    log::trace!("Fetching available Claude CLI versions from npm registry");

    let client = reqwest::Client::new();
    let response = client
        .get("https://registry.npmjs.org/@anthropic-ai/claude-code")
        .send()
        .await
        .map_err(|e| format!("Failed to fetch versions: {e}"))?;

    if !response.status().is_success() {
        return Err(format!(
            "npm registry returned status: {}",
            response.status()
        ));
    }

    let package_info: NpmPackageInfo = response
        .json()
        .await
        .map_err(|e| format!("Failed to parse npm response: {e}"))?;

    // Get the latest stable version from dist-tags
    // Versions > latest (e.g., "next" tag) don't have manifests in the bucket
    let latest_version = package_info
        .dist_tags
        .get("latest")
        .ok_or("No 'latest' tag found in npm dist-tags")?;
    let latest_parts = parse_version(latest_version);

    // Filter versions to only include those <= latest (excludes prereleases like "next")
    let mut versions: Vec<ReleaseInfo> = package_info
        .versions
        .keys()
        .filter(|version| {
            // Exclude prerelease versions (e.g., 1.0.0-beta)
            if version.contains('-') {
                return false;
            }
            // Exclude versions > latest
            let parts = parse_version(version);
            parts <= latest_parts
        })
        .map(|version| {
            let published_at = package_info.time.get(version).cloned().unwrap_or_default();
            ReleaseInfo {
                version: version.clone(),
                tag_name: format!("v{version}"),
                published_at,
                prerelease: false,
            }
        })
        .collect();

    // Sort by version descending (newest first)
    versions.sort_by(|a, b| {
        let a_parts = parse_version(&a.version);
        let b_parts = parse_version(&b.version);
        b_parts.cmp(&a_parts)
    });

    // Take only the 5 most recent versions
    versions.truncate(5);

    log::trace!("Found {} Claude CLI versions", versions.len());
    Ok(versions)
}

/// Fetch the latest version string from the distribution bucket
async fn fetch_latest_version() -> Result<String, String> {
    let url = format!("{CLAUDE_DIST_BUCKET}/latest");
    log::trace!("Fetching latest version from {url}");

    let client = reqwest::Client::new();
    let response = client
        .get(&url)
        .send()
        .await
        .map_err(|e| format!("Failed to fetch stable version: {e}"))?;

    if !response.status().is_success() {
        return Err(format!(
            "Failed to fetch stable version: HTTP {}",
            response.status()
        ));
    }

    let version = response
        .text()
        .await
        .map_err(|e| format!("Failed to read latest version: {e}"))?
        .trim()
        .to_string();

    log::trace!("Latest version: {version}");
    Ok(version)
}

/// Get the platform string for the current system
fn get_platform() -> Result<&'static str, String> {
    #[cfg(all(target_os = "macos", target_arch = "aarch64"))]
    {
        return Ok("darwin-arm64");
    }

    #[cfg(all(target_os = "macos", target_arch = "x86_64"))]
    {
        return Ok("darwin-x64");
    }

    #[cfg(all(target_os = "linux", target_arch = "x86_64"))]
    {
        return Ok("linux-x64");
    }

    #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
    {
        return Ok("linux-arm64");
    }

    #[cfg(all(target_os = "windows", target_arch = "x86_64"))]
    {
        return Ok("win32-x64");
    }

    #[allow(unreachable_code)]
    Err("Unsupported platform".to_string())
}

/// Fetch the release manifest containing checksums for all platforms
async fn fetch_manifest(version: &str) -> Result<Manifest, String> {
    let url = format!("{CLAUDE_DIST_BUCKET}/{version}/manifest.json");
    log::trace!("Fetching manifest from {url}");

    let client = reqwest::Client::new();
    let response = client
        .get(&url)
        .send()
        .await
        .map_err(|e| format!("Failed to fetch manifest: {e}"))?;

    if !response.status().is_success() {
        return Err(format!(
            "Failed to fetch manifest: HTTP {}",
            response.status()
        ));
    }

    response
        .json()
        .await
        .map_err(|e| format!("Failed to parse manifest: {e}"))
}

pub async fn check_claude_cli_version_exists(version: String) -> Result<bool, String> {
    let version = version.trim().trim_start_matches('v');
    if version.is_empty() {
        return Ok(false);
    }

    match fetch_manifest(version).await {
        Ok(_) => Ok(true),
        Err(error) if error.contains("HTTP 404") => Ok(false),
        Err(error) => Err(error),
    }
}

/// Verify SHA256 checksum of downloaded data
fn verify_checksum(data: &[u8], expected: &str) -> Result<(), String> {
    let mut hasher = Sha256::new();
    hasher.update(data);
    let computed = format!("{:x}", hasher.finalize());

    if computed != expected.to_lowercase() {
        return Err(format!(
            "Checksum mismatch: expected {expected}, got {computed}"
        ));
    }
    Ok(())
}

/// Install Claude CLI by downloading the binary directly from Anthropic's distribution bucket
pub async fn install_claude_cli(app: AppHandle, version: Option<String>) -> Result<(), String> {
    log::trace!("Installing Claude CLI, version: {:?}", version);

    // Check if any Claude processes are running - cannot replace binary while in use
    let running_sessions = crate::chat::registry::get_running_sessions();
    if !running_sessions.is_empty() {
        let count = running_sessions.len();
        return Err(format!(
            "Cannot install Claude CLI while {} Claude {} running. Please stop all active sessions first.",
            count,
            if count == 1 { "session is" } else { "sessions are" }
        ));
    }

    let wsl = crate::platform::get_wsl_config();

    emit_progress(&app, "starting", "Preparing installation...", 0);

    // Determine version (use provided or fetch stable)
    let version = match version {
        Some(v) => v,
        None => fetch_latest_version().await?,
    };

    // Detect platform. In WSL mode the target is the distro's architecture,
    // not the Windows host's.
    let platform: &str = if wsl.enabled {
        crate::platform::wsl_detect_arch(&wsl.distro).ok_or_else(|| {
            "Unsupported WSL architecture (expected x86_64 or aarch64)".to_string()
        })?
    } else {
        get_platform()?
    };
    log::trace!("Installing version {version} for platform {platform}");

    // Fetch manifest and get expected checksum
    emit_progress(
        &app,
        "fetching_manifest",
        "Fetching release manifest...",
        10,
    );
    let manifest = fetch_manifest(&version).await?;
    let expected_checksum = manifest
        .platforms
        .get(platform)
        .ok_or_else(|| format!("No checksum found for platform {platform}"))?
        .checksum
        .clone();
    log::trace!("Expected checksum for {platform}: {expected_checksum}");

    // Build download URL. Target binary name comes from the platform string,
    // NOT the host OS — a Windows host installing into WSL downloads the
    // Linux `claude`, not `claude.exe`.
    let binary_name = if platform.starts_with("win32") {
        "claude.exe"
    } else {
        "claude"
    };
    let download_url = format!("{CLAUDE_DIST_BUCKET}/{version}/{platform}/{binary_name}");
    log::trace!("Downloading from: {download_url}");

    // Emit progress: downloading
    emit_progress(&app, "downloading", "Downloading Claude CLI...", 25);

    // Download the binary
    let client = reqwest::Client::new();
    let response = client
        .get(&download_url)
        .send()
        .await
        .map_err(|e| format!("Failed to download Claude CLI: {e}"))?;

    if !response.status().is_success() {
        return Err(format!(
            "Failed to download Claude CLI: HTTP {}",
            response.status()
        ));
    }

    let binary_content = response
        .bytes()
        .await
        .map_err(|e| format!("Failed to read binary content: {e}"))?;

    log::trace!("Downloaded {} bytes", binary_content.len());

    // Verify checksum before writing to disk
    emit_progress(&app, "verifying_checksum", "Verifying checksum...", 55);
    verify_checksum(&binary_content, &expected_checksum)?;
    log::trace!("Checksum verified successfully");

    if wsl.enabled {
        // WSL branch: stream the bytes into the distro at
        // $HOME/.local/share/jean/claude-cli/claude and make it executable.
        let unix_path = get_wsl_cli_binary_path(&wsl.distro)?;
        emit_progress(&app, "installing", "Installing Claude CLI into WSL...", 65);
        log::trace!("Writing Claude CLI to WSL at {unix_path}");
        crate::platform::wsl_write_bytes(&wsl.distro, &unix_path, &binary_content)
            .map_err(|e| format!("Failed to write binary into WSL: {e}"))?;
        crate::platform::wsl_chmod_exec(&wsl.distro, &unix_path)?;
        #[cfg(windows)]
        crate::expose_managed_cli_in_wsl(&wsl.distro, "claude", &unix_path);
        emit_progress(&app, "complete", "Installation complete!", 100);
        log::trace!("Claude CLI installed successfully at WSL:{unix_path}");
        return Ok(());
    }

    // Native branch: write to %AppData%/jean/claude-cli/claude(.exe).
    let _cli_dir = ensure_cli_dir(&app)?;
    let binary_path = get_cli_binary_path(&app)?;

    emit_progress(&app, "installing", "Installing Claude CLI...", 65);

    // Uses platform::write_binary_file which writes to a temp file then atomically renames.
    // This handles Windows file-locking (OS error 32) and macOS code-signing inode taint
    // (SIGKILL) when the existing binary is in use by another process.
    log::trace!("Creating binary file at {:?}", binary_path);
    crate::platform::write_binary_file(&binary_path, &binary_content)
        .map_err(|e| format!("Failed to create binary file: {e}"))?;
    log::trace!("Binary file written successfully");

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        log::trace!(
            "Setting executable permissions (0o755) on {:?}",
            binary_path
        );
        let mut perms = std::fs::metadata(&binary_path)
            .map_err(|e| format!("Failed to get binary metadata: {e}"))?
            .permissions();
        perms.set_mode(0o755);
        std::fs::set_permissions(&binary_path, perms)
            .map_err(|e| format!("Failed to set binary permissions: {e}"))?;
        log::trace!("Executable permissions set successfully");
    }

    #[cfg(target_os = "macos")]
    {
        log::trace!("Removing quarantine attribute from {:?}", binary_path);
        let _ = silent_command("xattr")
            .args(["-d", "com.apple.quarantine"])
            .arg(&binary_path)
            .output();
        // Ignore errors - attribute might not exist
    }

    emit_progress(&app, "complete", "Installation complete!", 100);

    log::trace!("Claude CLI installed successfully at {:?}", binary_path);
    crate::expose_managed_cli("claude", &binary_path);
    Ok(())
}

/// Uninstall the Jean-managed Claude CLI by deleting its directory.
///
/// Refuses to run while any Claude sessions are active. Idempotent: returns
/// `Ok(())` if the directory does not exist.
pub async fn uninstall_claude_cli(app: AppHandle) -> Result<(), String> {
    let running_sessions = crate::chat::registry::get_running_sessions();
    if !running_sessions.is_empty() {
        let count = running_sessions.len();
        return Err(format!(
            "Cannot uninstall Claude CLI while {} Claude {} running. Please stop all active sessions first.",
            count,
            if count == 1 { "session is" } else { "sessions are" }
        ));
    }

    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        let cli_dir = get_wsl_cli_dir(&wsl.distro)?;
        crate::platform::wsl_remove_path(&wsl.distro, &cli_dir)
            .map_err(|e| format!("Failed to remove Claude CLI directory inside WSL: {e}"))?;
        log::info!(
            "Removed Jean-managed Claude CLI inside WSL distro {} at {}",
            wsl.distro,
            cli_dir
        );
        return Ok(());
    }

    let cli_dir = get_cli_dir(&app)?;
    if cli_dir.exists() {
        std::fs::remove_dir_all(&cli_dir)
            .map_err(|e| format!("Failed to remove Claude CLI directory: {e}"))?;
        log::info!("Removed Jean-managed Claude CLI at {:?}", cli_dir);
    }
    Ok(())
}

/// Result of checking Claude CLI authentication status
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ClaudeAuthStatus {
    /// Whether the CLI is authenticated (can execute queries)
    pub authenticated: bool,
    /// Error message if authentication check failed
    pub error: Option<String>,
    /// Email of the claude.ai login, when `claude auth status` reports one
    #[serde(default)]
    pub email: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ClaudeUsageWindowSnapshot {
    pub used_percent: f64,
    pub resets_at: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ClaudeUsageSnapshot {
    pub plan_type: Option<String>,
    /// Raw OAuth `rateLimitTier` (e.g. `default_claude_max_20x`) for plan labels.
    #[serde(default)]
    pub plan_tier: Option<String>,
    pub session: Option<ClaudeUsageWindowSnapshot>,
    pub weekly: Option<ClaudeUsageWindowSnapshot>,
    pub sonnet_weekly: Option<ClaudeUsageWindowSnapshot>,
    pub extra_usage_spent: Option<f64>,
    pub extra_usage_limit: Option<f64>,
    pub fetched_at: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ClaudeUsageCacheEntry {
    /// Last update from any source (OAuth API or a `rate_limit_event`).
    cached_at: u64,
    /// Last successful OAuth API fetch (0 = never, e.g. seeded from a run).
    #[serde(default)]
    api_fetched_at: u64,
    snapshot: ClaudeUsageSnapshot,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
struct ClaudeOauthCredentials {
    #[serde(default)]
    access_token: Option<String>,
    #[serde(default)]
    refresh_token: Option<String>,
    #[serde(default, deserialize_with = "de_opt_u64")]
    expires_at: Option<u64>,
    #[serde(default)]
    subscription_type: Option<String>,
    #[serde(default)]
    rate_limit_tier: Option<String>,
    /// Granted OAuth scopes. Usage endpoint needs `user:profile`.
    #[serde(default)]
    scopes: Option<Vec<String>>,
    /// Preserve unknown Claude CLI fields so token rotation never strips them.
    /// OpenUsage-style safety: writing back a partial oauth object can log the user out.
    #[serde(flatten)]
    extra: HashMap<String, Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
struct ClaudeCredentialsFile {
    #[serde(rename = "claudeAiOauth", default)]
    claude_ai_oauth: Option<ClaudeOauthCredentials>,
    #[serde(flatten)]
    extra: HashMap<String, Value>,
}

#[derive(Debug, Clone)]
enum ClaudeCredentialSource {
    File(PathBuf),
    WslFile {
        distro: String,
        path: String,
    },
    #[cfg(target_os = "macos")]
    Keychain,
}

#[derive(Debug, Deserialize)]
struct ClaudeRefreshResponse {
    access_token: String,
    #[serde(default)]
    refresh_token: Option<String>,
    #[serde(default)]
    expires_in: Option<u64>,
}

#[derive(Debug, Deserialize)]
struct ClaudeUsageWindow {
    #[serde(default, deserialize_with = "de_opt_f64")]
    utilization: Option<f64>,
    /// API sends an RFC 3339 timestamp; epoch numbers are accepted too.
    #[serde(default, deserialize_with = "de_opt_epoch_secs")]
    resets_at: Option<u64>,
}

#[derive(Debug, Deserialize)]
struct ClaudeExtraUsage {
    #[serde(default)]
    is_enabled: Option<bool>,
    #[serde(default, deserialize_with = "de_opt_f64")]
    used_credits: Option<f64>,
    #[serde(default, deserialize_with = "de_opt_f64")]
    monthly_limit: Option<f64>,
}

#[derive(Debug, Deserialize)]
struct ClaudeUsageApiResponse {
    #[serde(default)]
    five_hour: Option<ClaudeUsageWindow>,
    #[serde(default)]
    seven_day: Option<ClaudeUsageWindow>,
    #[serde(default)]
    seven_day_sonnet: Option<ClaudeUsageWindow>,
    #[serde(default)]
    extra_usage: Option<ClaudeExtraUsage>,
}

fn de_opt_f64<'de, D>(deserializer: D) -> Result<Option<f64>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    let value = Option::<Value>::deserialize(deserializer)?;
    let Some(value) = value else {
        return Ok(None);
    };
    Ok(match value {
        Value::Number(num) => num.as_f64(),
        Value::String(s) => s.parse::<f64>().ok(),
        _ => None,
    })
}

fn de_opt_u64<'de, D>(deserializer: D) -> Result<Option<u64>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    let value = Option::<Value>::deserialize(deserializer)?;
    let Some(value) = value else {
        return Ok(None);
    };
    Ok(match value {
        Value::Number(num) => num.as_u64(),
        Value::String(s) => s.parse::<u64>().ok(),
        _ => None,
    })
}

fn de_opt_epoch_secs<'de, D>(deserializer: D) -> Result<Option<u64>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    let value = Option::<Value>::deserialize(deserializer)?;
    Ok(match value {
        Some(Value::Number(num)) => num.as_u64(),
        Some(Value::String(s)) => s.parse::<u64>().ok().or_else(|| {
            chrono::DateTime::parse_from_rfc3339(&s)
                .ok()
                .and_then(|dt| u64::try_from(dt.timestamp()).ok())
        }),
        _ => None,
    })
}

fn build_usage_client() -> Result<reqwest::Client, String> {
    reqwest::Client::builder()
        .timeout(Duration::from_secs(15))
        .build()
        .map_err(|e| format!("Failed to create usage HTTP client: {e}"))
}

#[cfg(target_os = "macos")]
fn decode_hex_utf8(hex: &str) -> Option<String> {
    if hex.is_empty() || hex.len() % 2 != 0 {
        return None;
    }
    if !hex.chars().all(|c| c.is_ascii_hexdigit()) {
        return None;
    }

    let mut bytes = Vec::with_capacity(hex.len() / 2);
    for idx in (0..hex.len()).step_by(2) {
        let byte = u8::from_str_radix(&hex[idx..idx + 2], 16).ok()?;
        bytes.push(byte);
    }
    String::from_utf8(bytes).ok()
}

#[cfg(target_os = "macos")]
fn parse_credentials_json(raw: &str) -> Option<ClaudeCredentialsFile> {
    if let Ok(creds) = serde_json::from_str::<ClaudeCredentialsFile>(raw) {
        return Some(creds);
    }
    let trimmed = raw.trim().trim_start_matches("0x").trim_start_matches("0X");
    let decoded = decode_hex_utf8(trimmed)?;
    serde_json::from_str::<ClaudeCredentialsFile>(&decoded).ok()
}

fn get_claude_credentials_path() -> Result<PathBuf, String> {
    let home = dirs::home_dir().ok_or_else(|| "No home directory found".to_string())?;
    Ok(home.join(CLAUDE_CREDENTIALS_FILE))
}

fn wsl_claude_credentials_path(home: &str) -> String {
    format!("{}/{}", home.trim_end_matches('/'), CLAUDE_CREDENTIALS_FILE)
}

fn credentials_have_access_token(credentials: &ClaudeCredentialsFile) -> bool {
    credentials
        .claude_ai_oauth
        .as_ref()
        .and_then(|o| o.access_token.as_ref())
        .is_some()
}

fn parse_claude_credentials(raw: &str) -> Result<ClaudeCredentialsFile, String> {
    serde_json::from_str::<ClaudeCredentialsFile>(raw)
        .map_err(|e| format!("Failed to parse Claude credentials JSON: {e}"))
}

fn read_wsl_claude_credentials(distro: &str, path: &str) -> Result<ClaudeCredentialsFile, String> {
    let output = crate::platform::wsl_aware_command("cat", None)
        .arg(path)
        .output()
        .map_err(|e| format!("Failed to read Claude credentials inside WSL: {e}"))?;

    if !output.status.success() {
        return Err(format!(
            "Claude credentials not found inside WSL distro {distro}. Run `claude` inside WSL to authenticate."
        ));
    }

    let raw = String::from_utf8_lossy(&output.stdout);
    parse_claude_credentials(&raw)
}

#[cfg(target_os = "macos")]
fn load_credentials_from_keychain() -> Option<ClaudeCredentialsFile> {
    let output = silent_command("security")
        .args(["find-generic-password", "-s", CLAUDE_KEYCHAIN_SERVICE, "-w"])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let payload = String::from_utf8_lossy(&output.stdout).trim().to_string();
    parse_credentials_json(&payload)
}

fn load_claude_credentials() -> Result<(ClaudeCredentialSource, ClaudeCredentialsFile), String> {
    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        let home = crate::platform::get_wsl_home_dir(&wsl.distro)?;
        let cred_path = wsl_claude_credentials_path(&home);
        let parsed = read_wsl_claude_credentials(&wsl.distro, &cred_path)?;
        if credentials_have_access_token(&parsed) {
            return Ok((
                ClaudeCredentialSource::WslFile {
                    distro: wsl.distro,
                    path: cred_path,
                },
                parsed,
            ));
        }
        return Err(format!(
            "Claude credentials not found inside WSL distro {}. Run `claude` inside WSL to authenticate.",
            wsl.distro
        ));
    }

    // OpenUsage order: macOS keychain is Claude Code's source of truth and must win
    // over a potentially stale ~/.claude/.credentials.json.
    #[cfg(target_os = "macos")]
    {
        if let Some(parsed) = load_credentials_from_keychain() {
            if credentials_have_access_token(&parsed) {
                return Ok((ClaudeCredentialSource::Keychain, parsed));
            }
        }
    }

    let cred_path = get_claude_credentials_path()?;
    if cred_path.exists() {
        let raw = std::fs::read_to_string(&cred_path)
            .map_err(|e| format!("Failed to read Claude credentials file: {e}"))?;
        let parsed = parse_claude_credentials(&raw)?;
        if credentials_have_access_token(&parsed) {
            return Ok((ClaudeCredentialSource::File(cred_path), parsed));
        }
    }

    Err("Claude credentials not found. Run `claude` to authenticate.".to_string())
}

fn oauth_access_token(creds: &ClaudeCredentialsFile) -> Option<&str> {
    creds
        .claude_ai_oauth
        .as_ref()
        .and_then(|o| o.access_token.as_deref())
        .map(str::trim)
        .filter(|s| !s.is_empty())
}

fn oauth_refresh_token(creds: &ClaudeCredentialsFile) -> Option<&str> {
    creds
        .claude_ai_oauth
        .as_ref()
        .and_then(|o| o.refresh_token.as_deref())
        .map(str::trim)
        .filter(|s| !s.is_empty())
}

/// Best-effort compare-and-swap write (OpenUsage `save(ifUnchanged:)` pattern).
/// Re-reads the live credential source and only persists if the access+refresh pair we
/// started with is still current — avoids clobbering a concurrent `claude` re-login.
fn persist_claude_credentials_if_unchanged(
    source: &ClaudeCredentialSource,
    expected_access: Option<&str>,
    expected_refresh: Option<&str>,
    full_data: &ClaudeCredentialsFile,
) -> Result<bool, String> {
    let current = match reload_claude_credentials_from_source(source) {
        Ok(creds) => creds,
        Err(e) => {
            log::warn!("Claude credential re-read before persist failed: {e}");
            // Fall through to write — better than losing a rotated refresh token on disk.
            return persist_claude_credentials(source, full_data).map(|()| true);
        }
    };

    let current_access = oauth_access_token(&current);
    let current_refresh = oauth_refresh_token(&current);
    if current_access != expected_access.map(str::trim).filter(|s| !s.is_empty())
        || current_refresh != expected_refresh.map(str::trim).filter(|s| !s.is_empty())
    {
        log::info!(
            "Claude credentials changed during refresh; skipping write to avoid clobbering login"
        );
        return Ok(false);
    }

    persist_claude_credentials(source, full_data)?;
    Ok(true)
}

fn reload_claude_credentials_from_source(
    source: &ClaudeCredentialSource,
) -> Result<ClaudeCredentialsFile, String> {
    match source {
        ClaudeCredentialSource::File(path) => {
            let raw = std::fs::read_to_string(path)
                .map_err(|e| format!("Failed to re-read Claude credentials file: {e}"))?;
            parse_claude_credentials(&raw)
        }
        ClaudeCredentialSource::WslFile { distro, path } => {
            read_wsl_claude_credentials(distro, path)
        }
        #[cfg(target_os = "macos")]
        ClaudeCredentialSource::Keychain => load_credentials_from_keychain()
            .ok_or_else(|| "Claude keychain credentials unavailable on re-read".to_string()),
    }
}

fn persist_claude_credentials(
    source: &ClaudeCredentialSource,
    full_data: &ClaudeCredentialsFile,
) -> Result<(), String> {
    // Keep this minified. Claude can break on keychain values with embedded newlines.
    let payload = serde_json::to_string(full_data)
        .map_err(|e| format!("Failed to serialize Claude credentials: {e}"))?;

    match source {
        ClaudeCredentialSource::File(path) => {
            if let Some(parent) = path.parent() {
                std::fs::create_dir_all(parent).map_err(|e| {
                    format!(
                        "Failed to create Claude credentials directory {}: {e}",
                        parent.display()
                    )
                })?;
            }
            std::fs::write(path, payload)
                .map_err(|e| format!("Failed to write Claude credentials file: {e}"))
        }
        ClaudeCredentialSource::WslFile { distro, path } => {
            crate::platform::wsl_write_bytes(distro, path, payload.as_bytes())
                .map_err(|e| format!("Failed to write Claude credentials inside WSL: {e}"))
        }
        #[cfg(target_os = "macos")]
        ClaudeCredentialSource::Keychain => {
            let output = silent_command("security")
                .args([
                    "add-generic-password",
                    "-U",
                    "-s",
                    CLAUDE_KEYCHAIN_SERVICE,
                    "-a",
                    "claude",
                    "-w",
                    &payload,
                ])
                .output()
                .map_err(|e| format!("Failed to update Claude credentials keychain: {e}"))?;
            if output.status.success() {
                Ok(())
            } else {
                let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
                Err(if stderr.is_empty() {
                    "Failed to update Claude credentials keychain.".to_string()
                } else {
                    format!("Failed to update Claude credentials keychain: {stderr}")
                })
            }
        }
    }
}

/// OpenUsage: missing expires_at means "do not force-refresh" (token may still work).
/// Jean previously returned true here, which rotated tokens too aggressively and contributed
/// to the logout loop.
fn token_needs_refresh(oauth: &ClaudeOauthCredentials, now_ms: u64) -> bool {
    let Some(expires_at) = oauth.expires_at else {
        return false;
    };
    // Claude stores expires_at as epoch milliseconds.
    let expires_ms = if expires_at > 1_000_000_000_000 {
        expires_at
    } else {
        expires_at.saturating_mul(1000)
    };
    let refresh_buffer_ms = 5 * 60 * 1000;
    now_ms.saturating_add(refresh_buffer_ms) >= expires_ms
}

fn oauth_has_usage_scope(oauth: &ClaudeOauthCredentials) -> bool {
    match &oauth.scopes {
        Some(scopes) if !scopes.is_empty() => scopes.iter().any(|s| s == "user:profile"),
        // Older credentials predate scopes field — allow and let the API reject if needed.
        _ => true,
    }
}

fn get_usage_cache_dir() -> Option<PathBuf> {
    let base = dirs::cache_dir().or_else(|| dirs::home_dir().map(|h| h.join(".cache")))?;
    Some(base.join("jean").join("usage-cache"))
}

fn get_claude_usage_cache_path() -> Option<PathBuf> {
    Some(get_usage_cache_dir()?.join("claude.json"))
}

fn read_claude_usage_cache_entry() -> Option<ClaudeUsageCacheEntry> {
    let content = std::fs::read_to_string(get_claude_usage_cache_path()?).ok()?;
    serde_json::from_str(&content).ok()
}

fn write_claude_usage_cache_entry(entry: &ClaudeUsageCacheEntry) {
    let Some(path) = get_claude_usage_cache_path() else {
        return;
    };
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    let Ok(serialized) = serde_json::to_string_pretty(entry) else {
        return;
    };
    // Write to a unique temp file, then rename. Run streams update this cache on
    // every `rate_limit_event` while the UI reads it; a plain truncate+write lets
    // a reader see an empty file and report "rate-limited" with no stale data.
    static WRITE_SEQ: AtomicU64 = AtomicU64::new(0);
    let seq = WRITE_SEQ.fetch_add(1, Ordering::Relaxed);
    let tmp = path.with_extension(format!("json.{}.{seq}.tmp", std::process::id()));
    if std::fs::write(&tmp, serialized)
        .and_then(|()| std::fs::rename(&tmp, &path))
        .is_err()
    {
        let _ = std::fs::remove_file(&tmp);
    }
}

/// Fresh when recently updated (API or run event) AND the API data is not too old.
fn is_claude_usage_cache_fresh(entry: &ClaudeUsageCacheEntry, now_secs: u64) -> bool {
    now_secs.saturating_sub(entry.cached_at) <= CLAUDE_USAGE_CACHE_TTL_SECS
        && now_secs.saturating_sub(entry.api_fetched_at) <= CLAUDE_USAGE_API_TTL_SECS
}

fn load_cached_claude_usage(now_secs: u64) -> Option<ClaudeUsageSnapshot> {
    let entry = read_claude_usage_cache_entry()?;
    is_claude_usage_cache_fresh(&entry, now_secs).then_some(entry.snapshot)
}

/// Serve last-good usage during 429 / transient failures (OpenUsage cooldown pattern).
fn load_stale_cached_claude_usage(now_secs: u64) -> Option<ClaudeUsageSnapshot> {
    let entry = read_claude_usage_cache_entry()?;
    (now_secs.saturating_sub(entry.cached_at) <= CLAUDE_USAGE_STALE_CACHE_MAX_SECS)
        .then_some(entry.snapshot)
}

fn save_cached_claude_usage(snapshot: &ClaudeUsageSnapshot, now_secs: u64) {
    write_claude_usage_cache_entry(&ClaudeUsageCacheEntry {
        cached_at: now_secs,
        api_fetched_at: now_secs,
        snapshot: snapshot.clone(),
    });
}

/// Parse one `unifiedWindows.<name>` entry of a Claude `rate_limit_event`.
/// `utilization` is a 0..1 fraction there (the OAuth API reports 0..100).
fn rate_limit_window(windows: &Value, name: &str) -> Option<ClaudeUsageWindowSnapshot> {
    let window = windows.get(name)?;
    Some(ClaudeUsageWindowSnapshot {
        used_percent: window.get("utilization")?.as_f64()? * 100.0,
        resets_at: window.get("resetsAt").and_then(Value::as_u64),
    })
}

/// Merge a window from a run event into the cached one. Within the same reset
/// window utilization only grows, so replayed (older) events never lower it.
fn merge_usage_window(
    cached: Option<ClaudeUsageWindowSnapshot>,
    incoming: Option<ClaudeUsageWindowSnapshot>,
) -> Option<ClaudeUsageWindowSnapshot> {
    match (cached, incoming) {
        (Some(cached), Some(incoming)) => match (cached.resets_at, incoming.resets_at) {
            (Some(old), Some(new))
                if new < old || (new == old && cached.used_percent > incoming.used_percent) =>
            {
                Some(cached)
            }
            _ => Some(incoming),
        },
        (cached, incoming) => incoming.or(cached),
    }
}

/// Apply a Claude CLI stream-json `rate_limit_event` to the usage cache, so the
/// Usage UI updates without calling the rate-limited OAuth usage API.
/// Returns true when the cached snapshot changed.
pub fn record_claude_rate_limit_event(msg: &Value) -> bool {
    let Some(windows) = msg
        .get("rate_limit_info")
        .and_then(|info| info.get("unifiedWindows"))
    else {
        return false;
    };
    let session = rate_limit_window(windows, "five_hour");
    let weekly = rate_limit_window(windows, "seven_day");
    if session.is_none() && weekly.is_none() {
        return false;
    }

    let now_secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    let mut entry = read_claude_usage_cache_entry().unwrap_or(ClaudeUsageCacheEntry {
        cached_at: 0,
        api_fetched_at: 0,
        snapshot: ClaudeUsageSnapshot {
            plan_type: None,
            plan_tier: None,
            session: None,
            weekly: None,
            sonnet_weekly: None,
            extra_usage_spent: None,
            extra_usage_limit: None,
            fetched_at: 0,
        },
    });

    let merged_session = merge_usage_window(entry.snapshot.session.clone(), session);
    let merged_weekly = merge_usage_window(entry.snapshot.weekly.clone(), weekly);
    let changed =
        merged_session != entry.snapshot.session || merged_weekly != entry.snapshot.weekly;

    entry.snapshot.session = merged_session;
    entry.snapshot.weekly = merged_weekly;
    entry.snapshot.fetched_at = now_secs;
    entry.cached_at = now_secs;
    write_claude_usage_cache_entry(&entry);
    changed
}

async fn refresh_claude_access_token(
    client: &reqwest::Client,
    source: &ClaudeCredentialSource,
    full_data: &mut ClaudeCredentialsFile,
) -> Result<Option<String>, String> {
    log::trace!("Claude token refresh: starting");
    let now_secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    if now_secs < CLAUDE_USAGE_COOLDOWN_UNTIL.load(Ordering::Relaxed) {
        log::trace!("Claude token refresh: skipped during rate-limit cooldown");
        return Ok(None);
    }
    let oauth = full_data.claude_ai_oauth.clone().ok_or_else(|| {
        "Claude OAuth credentials missing. Run `claude` to authenticate.".to_string()
    })?;
    let expected_access = oauth.access_token.clone();
    let expected_refresh = oauth.refresh_token.clone();
    let refresh_token = expected_refresh
        .clone()
        .ok_or_else(|| "Claude refresh token missing. Run `claude` to authenticate.".to_string())?;

    let response = client
        .post(CLAUDE_REFRESH_URL)
        .header(reqwest::header::CONTENT_TYPE, "application/json")
        .header(reqwest::header::USER_AGENT, CLAUDE_USAGE_USER_AGENT)
        .json(&serde_json::json!({
            "grant_type": "refresh_token",
            "refresh_token": refresh_token,
            "client_id": CLAUDE_OAUTH_CLIENT_ID,
            "scope": CLAUDE_OAUTH_SCOPES
        }))
        .send()
        .await
        .map_err(|e| format!("Failed to refresh Claude token: {e}"))?;

    // The refresh endpoint rate-limits aggressively. Back off instead of retrying on
    // every usage fetch, and never report this as an expired login.
    if response.status() == reqwest::StatusCode::TOO_MANY_REQUESTS {
        let cooldown_secs =
            retry_after_secs(&response).unwrap_or(CLAUDE_USAGE_DEFAULT_COOLDOWN_SECS);
        CLAUDE_USAGE_COOLDOWN_UNTIL.store(now_secs + cooldown_secs, Ordering::Relaxed);
        log::info!("Claude token refresh rate-limited (429, cooldown {cooldown_secs}s)");
        return Ok(None);
    }

    if response.status() == reqwest::StatusCode::UNAUTHORIZED
        || response.status() == reqwest::StatusCode::BAD_REQUEST
    {
        let body = response.json::<Value>().await.unwrap_or(Value::Null);
        // OAuth bodies use `{"error": "invalid_grant"}`; Anthropic API bodies nest it
        // as `{"error": {"type": "invalid_grant"}}`.
        let error_code = body
            .get("error")
            .and_then(|v| v.as_str().or_else(|| v.get("type").and_then(Value::as_str)))
            .unwrap_or("token_expired");
        if error_code == "invalid_grant" {
            log::trace!("Claude token refresh: invalid_grant");
            return Err("Claude session expired. Run `claude` to log in again.".to_string());
        }
        // OpenUsage: non-invalid_grant 400/401 may be WAF/proxy — don't force re-login.
        log::trace!("Claude token refresh: unauthorized/bad request without invalid_grant");
        return Ok(None);
    }

    if !response.status().is_success() {
        log::trace!(
            "Claude token refresh: non-success status {}, proceeding with existing token",
            response.status()
        );
        return Ok(None);
    }

    let refreshed = response
        .json::<ClaudeRefreshResponse>()
        .await
        .map_err(|e| format!("Failed to parse Claude refresh response JSON: {e}"))?;

    // Mutate in place so flatten `extra` / scopes / rate_limit_tier are preserved.
    let mut next_oauth = oauth;
    next_oauth.access_token = Some(refreshed.access_token.clone());
    if let Some(new_refresh) = refreshed.refresh_token {
        next_oauth.refresh_token = Some(new_refresh);
    }
    if let Some(expires_in) = refreshed.expires_in {
        let now_ms = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis() as u64)
            .unwrap_or(0);
        next_oauth.expires_at = Some(now_ms.saturating_add(expires_in.saturating_mul(1000)));
    }

    full_data.claude_ai_oauth = Some(next_oauth.clone());
    match persist_claude_credentials_if_unchanged(
        source,
        expected_access.as_deref(),
        expected_refresh.as_deref(),
        full_data,
    ) {
        Ok(true) => log::trace!("Claude token refresh: persisted rotated credentials"),
        Ok(false) => log::info!(
            "Claude token refresh: using rotated token in-memory only (disk login changed)"
        ),
        Err(e) => {
            log::warn!("Claude token refresh succeeded but failed to persist credentials: {e}")
        }
    }

    log::trace!("Claude token refresh: success");
    Ok(next_oauth.access_token)
}

/// Env vars that let Claude run without an Anthropic OAuth login: direct API
/// key / bearer token, or a third-party provider (Bedrock, Vertex, Foundry).
const CLAUDE_NON_OAUTH_AUTH_ENV_KEYS: &[&str] = &[
    "ANTHROPIC_API_KEY",
    "ANTHROPIC_AUTH_TOKEN",
    "CLAUDE_CODE_USE_BEDROCK",
    "CLAUDE_CODE_USE_VERTEX",
    "CLAUDE_CODE_USE_FOUNDRY",
];

fn auth_env_value_enabled(value: &str) -> bool {
    !matches!(
        value.trim().to_ascii_lowercase().as_str(),
        "" | "0" | "false" | "no" | "off"
    )
}

/// True when the Jean process env provides non-OAuth Claude auth.
fn claude_process_env_provides_auth() -> bool {
    CLAUDE_NON_OAUTH_AUTH_ENV_KEYS.iter().any(|key| {
        std::env::var(key)
            .map(|v| auth_env_value_enabled(&v))
            .unwrap_or(false)
    })
}

/// True when Claude `settings.json` content configures non-OAuth auth via
/// `apiKeyHelper` or provider/API-key entries in its `env` block.
fn claude_settings_provide_auth(raw: &str) -> bool {
    let Ok(settings) = serde_json::from_str::<serde_json::Value>(raw) else {
        return false;
    };
    let has_api_key_helper = settings
        .get("apiKeyHelper")
        .and_then(|v| v.as_str())
        .is_some_and(|v| !v.trim().is_empty());
    let env_provides_auth = settings
        .get("env")
        .and_then(|v| v.as_object())
        .is_some_and(|env| {
            CLAUDE_NON_OAUTH_AUTH_ENV_KEYS.iter().any(|key| {
                env.get(*key)
                    .and_then(|v| v.as_str())
                    .is_some_and(auth_env_value_enabled)
            })
        });
    has_api_key_helper || env_provides_auth
}

/// Read `~/.claude/settings.json` (inside the WSL distro when WSL mode is on,
/// since the GUI app does not inherit shell env on macOS either).
fn read_claude_user_settings() -> Option<String> {
    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        let home = crate::platform::get_wsl_home_dir(&wsl.distro).ok()?;
        let path = format!("{}/.claude/settings.json", home.trim_end_matches('/'));
        let output = crate::platform::wsl_aware_command("cat", None)
            .arg(path)
            .output()
            .ok()?;
        return output
            .status
            .success()
            .then(|| String::from_utf8_lossy(&output.stdout).to_string());
    }
    let path = dirs::home_dir()?.join(".claude").join("settings.json");
    std::fs::read_to_string(path).ok()
}

/// Fallback auth signals when `claude auth status` is false or unavailable.
/// Covers keychain/credentials.json OAuth tokens, API keys, auth tokens,
/// third-party providers (Bedrock/Vertex/Foundry) and `apiKeyHelper`, from
/// either the process env or `~/.claude/settings.json`.
fn claude_credentials_or_env_authenticated() -> bool {
    if claude_process_env_provides_auth() {
        return true;
    }
    if read_claude_user_settings().is_some_and(|raw| claude_settings_provide_auth(&raw)) {
        return true;
    }
    match load_claude_credentials() {
        Ok((_, creds)) => credentials_have_access_token(&creds),
        Err(_) => false,
    }
}

/// Check if Claude CLI is authenticated by running a simple query
pub async fn check_claude_cli_auth(app: AppHandle) -> Result<ClaudeAuthStatus, String> {
    log::trace!("Checking Claude CLI authentication status");

    let wsl = crate::platform::get_wsl_config();
    let binary_path = resolve_cli_binary(&app);

    if !wsl.enabled && !binary_path.exists() {
        return Ok(ClaudeAuthStatus {
            authenticated: false,
            email: None,
            error: Some("Claude CLI not installed".to_string()),
        });
    }
    if wsl.enabled {
        let tool = binary_path.to_string_lossy().to_string();
        let installed = if tool.starts_with('/') {
            crate::platform::wsl_file_executable(&wsl.distro, &tool)
        } else {
            crate::platform::check_wsl_tool(&wsl.distro, &tool)
        };
        if !installed {
            return Ok(ClaudeAuthStatus {
                authenticated: false,
                email: None,
                error: Some("Claude CLI not installed inside WSL".to_string()),
            });
        }
    }

    log::trace!("Running auth check: {:?}", binary_path);

    let binary_str = binary_path.to_string_lossy().to_string();
    let output = crate::platform::wsl_aware_command(&binary_str, None)
        .args(["auth", "status"])
        .output()
        .map_err(|e| format!("Failed to execute Claude CLI: {e}"))?;

    if output.status.success() {
        let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
        log::trace!("Claude CLI auth check output: {stdout}");
        // Parse JSON response: {"loggedIn": true, ...}
        let status = serde_json::from_str::<serde_json::Value>(&stdout).ok();
        let logged_in = status
            .as_ref()
            .and_then(|v| v.get("loggedIn")?.as_bool())
            .unwrap_or(false);
        if logged_in {
            return Ok(ClaudeAuthStatus {
                authenticated: true,
                email: status
                    .as_ref()
                    .and_then(|v| v.get("email")?.as_str())
                    .map(str::to_string),
                error: None,
            });
        }
        // `auth status` can false-negative while credentials/API key still work
        // (custom providers, credential store vs CLI status desync). Fall back.
        if claude_credentials_or_env_authenticated() {
            log::trace!(
                "Claude auth status reported loggedOut; treating as authenticated via credentials/env"
            );
            return Ok(ClaudeAuthStatus {
                authenticated: true,
                email: None,
                error: None,
            });
        }
        Ok(ClaudeAuthStatus {
            authenticated: false,
            email: None,
            error: Some(if stdout.is_empty() {
                "Not authenticated".to_string()
            } else {
                stdout
            }),
        })
    } else {
        let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
        log::warn!("Claude CLI auth check failed: {stderr}");
        if claude_credentials_or_env_authenticated() {
            log::trace!(
                "Claude auth status command failed; treating as authenticated via credentials/env"
            );
            return Ok(ClaudeAuthStatus {
                authenticated: true,
                email: None,
                error: None,
            });
        }
        Ok(ClaudeAuthStatus {
            authenticated: false,
            email: None,
            error: Some(if stderr.is_empty() {
                "Not authenticated".to_string()
            } else {
                stderr
            }),
        })
    }
}

/// Get current Claude usage for authenticated users.
pub async fn get_claude_usage() -> Result<ClaudeUsageSnapshot, String> {
    get_claude_usage_with_source("ui").await
}

fn claude_usage_rate_limited_error() -> String {
    "Claude usage API is rate-limiting requests. Usage updates after your next Claude message, or try again in a few minutes.".to_string()
}

fn retry_after_secs(response: &reqwest::Response) -> Option<u64> {
    response
        .headers()
        .get(reqwest::header::RETRY_AFTER)
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.trim().parse::<u64>().ok())
}

fn claude_usage_request(client: &reqwest::Client, access_token: &str) -> reqwest::RequestBuilder {
    client
        .get(CLAUDE_USAGE_URL)
        .bearer_auth(access_token.trim())
        .header(reqwest::header::ACCEPT, "application/json")
        .header(reqwest::header::CONTENT_TYPE, "application/json")
        .header(reqwest::header::USER_AGENT, CLAUDE_USAGE_USER_AGENT)
        .header("anthropic-beta", "oauth-2025-04-20")
}

/// A window whose reset time has passed has an unknown usage. Claude also stops
/// sending a window it no longer enforces (e.g. `five_hour`), so a cached copy
/// would otherwise stay visible with "resets now".
fn drop_expired_windows(mut snapshot: ClaudeUsageSnapshot, now_secs: u64) -> ClaudeUsageSnapshot {
    for window in [
        &mut snapshot.session,
        &mut snapshot.weekly,
        &mut snapshot.sonnet_weekly,
    ] {
        if window
            .as_ref()
            .and_then(|w| w.resets_at)
            .is_some_and(|resets_at| resets_at <= now_secs)
        {
            *window = None;
        }
    }
    snapshot
}

pub(crate) async fn get_claude_usage_with_source(
    request_source: &'static str,
) -> Result<ClaudeUsageSnapshot, String> {
    let snapshot = fetch_claude_usage_snapshot(request_source).await?;
    let now_secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    Ok(drop_expired_windows(snapshot, now_secs))
}

async fn fetch_claude_usage_snapshot(
    request_source: &'static str,
) -> Result<ClaudeUsageSnapshot, String> {
    // Serialize usage fetches so token refresh cannot run concurrently from UI + background.
    let _usage_lock = claude_usage_fetch_lock().lock().await;
    log::trace!("Claude usage fetch start (source={request_source})");

    let now_secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    if let Some(cached) = load_cached_claude_usage(now_secs) {
        log::trace!("Claude usage fetch hit cache (source={request_source})");
        return Ok(cached);
    }

    if now_secs < CLAUDE_USAGE_COOLDOWN_UNTIL.load(Ordering::Relaxed) {
        log::trace!("Claude usage API in 429 cooldown (source={request_source})");
        return load_stale_cached_claude_usage(now_secs)
            .ok_or_else(claude_usage_rate_limited_error);
    }

    // Claude turns keep session/weekly fresh via `rate_limit_event`, so any API or
    // token-refresh failure falls back to that cached data instead of an error.
    match fetch_claude_usage_from_api(request_source, now_secs).await {
        Ok(snapshot) => Ok(snapshot),
        Err(e) => match load_stale_cached_claude_usage(now_secs) {
            Some(stale) => {
                log::warn!(
                    "Claude usage fetch failed ({e}); serving cache (source={request_source})"
                );
                Ok(stale)
            }
            None => Err(e),
        },
    }
}

async fn fetch_claude_usage_from_api(
    request_source: &'static str,
    now_secs: u64,
) -> Result<ClaudeUsageSnapshot, String> {
    let (source, mut credentials) = load_claude_credentials()?;
    let usage_client = build_usage_client()?;

    let oauth = credentials.claude_ai_oauth.clone().ok_or_else(|| {
        "Claude OAuth credentials missing. Run `claude` to authenticate.".to_string()
    })?;

    if !oauth_has_usage_scope(&oauth) {
        return Err(
            "Claude login can run models but lacks usage access (missing user:profile scope). Run `claude` and sign in again."
                .to_string(),
        );
    }

    let mut access_token = oauth
        .access_token
        .clone()
        .ok_or_else(|| "Claude access token missing. Run `claude` to authenticate.".to_string())?;

    let now_ms = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0);
    if token_needs_refresh(&oauth, now_ms) {
        log::trace!("Claude usage fetch requires token refresh (source={request_source})");
        if let Some(refreshed_token) =
            refresh_claude_access_token(&usage_client, &source, &mut credentials).await?
        {
            access_token = refreshed_token;
        }
    }

    let mut response = claude_usage_request(&usage_client, &access_token)
        .send()
        .await
        .map_err(|e| format!("Failed to fetch Claude usage: {e}"))?;

    if response.status() == reqwest::StatusCode::UNAUTHORIZED {
        // The Claude CLI rotates tokens on its own; a newer token on disk makes our
        // own refresh (and its refresh-token rotation) unnecessary.
        let disk_token = reload_claude_credentials_from_source(&source)
            .ok()
            .and_then(|c| oauth_access_token(&c).map(str::to_string))
            .filter(|t| t != access_token.trim());
        let retry_token = match disk_token {
            Some(token) => {
                log::trace!(
                    "Claude usage fetch received 401, retrying with rotated token from disk (source={request_source})"
                );
                Some(token)
            }
            None => {
                log::trace!(
                    "Claude usage fetch received 401, retrying after refresh (source={request_source})"
                );
                refresh_claude_access_token(&usage_client, &source, &mut credentials).await?
            }
        };
        if let Some(token) = retry_token {
            response = claude_usage_request(&usage_client, &token)
                .send()
                .await
                .map_err(|e| format!("Failed to fetch Claude usage: {e}"))?;
        }
    }

    // OpenUsage: 429 is common — serve stale cache instead of failing hard / re-login.
    if response.status() == reqwest::StatusCode::TOO_MANY_REQUESTS {
        let cooldown_secs =
            retry_after_secs(&response).unwrap_or(CLAUDE_USAGE_DEFAULT_COOLDOWN_SECS);
        CLAUDE_USAGE_COOLDOWN_UNTIL.store(now_secs + cooldown_secs, Ordering::Relaxed);
        log::info!(
            "Claude usage rate-limited (429, cooldown {cooldown_secs}s) (source={request_source})"
        );
        return Err(claude_usage_rate_limited_error());
    }

    if response.status() == reqwest::StatusCode::UNAUTHORIZED
        || response.status() == reqwest::StatusCode::FORBIDDEN
    {
        // The refresh was rate-limited, so the login may still be valid.
        if now_secs < CLAUDE_USAGE_COOLDOWN_UNTIL.load(Ordering::Relaxed) {
            return Err(claude_usage_rate_limited_error());
        }
        return Err("Claude token expired. Run `claude` to log in again.".to_string());
    }
    if !response.status().is_success() {
        return Err(format!(
            "Claude usage request failed (HTTP {}).",
            response.status()
        ));
    }

    let body = response
        .text()
        .await
        .map_err(|e| format!("Failed to read Claude usage response body: {e}"))?;
    let fetched_at = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    let oauth = credentials.claude_ai_oauth.as_ref();
    let snapshot = claude_usage_snapshot_from_body(
        &body,
        oauth.and_then(|o| o.subscription_type.clone()),
        oauth.and_then(|o| o.rate_limit_tier.clone()),
        fetched_at,
    )?;

    save_cached_claude_usage(&snapshot, fetched_at);
    log::trace!("Claude usage fetch success (source={request_source})");
    Ok(snapshot)
}

/// Parse an `api/oauth/usage` response body into a snapshot.
pub(crate) fn claude_usage_snapshot_from_body(
    body: &str,
    plan_type: Option<String>,
    plan_tier: Option<String>,
    fetched_at: u64,
) -> Result<ClaudeUsageSnapshot, String> {
    let usage = serde_json::from_str::<ClaudeUsageApiResponse>(body).map_err(|e| {
        let snippet = body.chars().take(200).collect::<String>();
        format!("Failed to parse Claude usage response JSON: {e}. Body starts with: {snippet}")
    })?;

    let map_window = |window: Option<ClaudeUsageWindow>| -> Option<ClaudeUsageWindowSnapshot> {
        let w = window?;
        Some(ClaudeUsageWindowSnapshot {
            used_percent: w.utilization?,
            resets_at: w.resets_at,
        })
    };

    let (extra_usage_spent, extra_usage_limit) = usage
        .extra_usage
        .and_then(|e| {
            if e.is_enabled.unwrap_or(false) {
                Some((e.used_credits, e.monthly_limit))
            } else {
                None
            }
        })
        .unwrap_or((None, None));

    let snapshot = ClaudeUsageSnapshot {
        plan_type,
        plan_tier,
        session: map_window(usage.five_hour),
        weekly: map_window(usage.seven_day),
        sonnet_weekly: map_window(usage.seven_day_sonnet),
        extra_usage_spent,
        extra_usage_limit,
        fetched_at,
    };

    Ok(snapshot)
}

/// Result of detecting Claude CLI in system PATH
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ClaudePathDetection {
    pub found: bool,
    pub path: Option<String>,
    pub version: Option<String>,
    pub package_manager: Option<String>,
}

/// Detect Claude CLI in system PATH (excluding Jean-managed binary)
pub async fn detect_claude_in_path(app: AppHandle) -> Result<ClaudePathDetection, String> {
    log::trace!("Detecting Claude CLI in system PATH");

    let jean_managed_path = get_cli_binary_path(&app)
        .ok()
        .and_then(|p| std::fs::canonicalize(&p).ok());
    let wsl = crate::platform::get_wsl_config();
    let jean_managed_wsl = if wsl.enabled {
        get_wsl_cli_binary_path(&wsl.distro).ok()
    } else {
        None
    };

    let detection = crate::platform::detect_cli_in_path(
        "claude",
        jean_managed_path.as_deref(),
        jean_managed_wsl.as_deref(),
    );

    if !detection.found {
        log::trace!("Claude CLI not found in PATH");
        return Ok(ClaudePathDetection {
            found: false,
            path: None,
            version: None,
            package_manager: None,
        });
    }

    let version = detection.version.map(|v| extract_version_number(&v));

    log::trace!(
        "Found Claude CLI in PATH: {:?} (version: {:?}, pkg_mgr: {:?})",
        detection.path,
        version,
        detection.package_manager
    );

    Ok(ClaudePathDetection {
        found: true,
        path: detection.path,
        version,
        package_manager: detection.package_manager,
    })
}

/// Helper function to emit installation progress events
fn emit_progress(app: &AppHandle, stage: &str, message: &str, percent: u8) {
    let progress = InstallProgress {
        stage: stage.to_string(),
        message: message.to_string(),
        percent,
    };

    if let Err(e) = app.emit_all("claude-cli:install-progress", &progress) {
        log::warn!("Failed to emit install progress: {}", e);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn wsl_credentials_path_uses_wsl_home() {
        assert_eq!(
            wsl_claude_credentials_path("/home/alice"),
            "/home/alice/.claude/.credentials.json"
        );
        assert_eq!(
            wsl_claude_credentials_path("/home/alice/"),
            "/home/alice/.claude/.credentials.json"
        );
    }

    #[test]
    fn credentials_have_access_token_only_when_oauth_token_exists() {
        let mut credentials = ClaudeCredentialsFile::default();
        assert!(!credentials_have_access_token(&credentials));

        credentials.claude_ai_oauth = Some(ClaudeOauthCredentials {
            access_token: Some("token".to_string()),
            ..Default::default()
        });
        assert!(credentials_have_access_token(&credentials));
    }

    #[test]
    fn claude_process_env_detects_third_party_provider() {
        // SAFETY: test-only env mutation; no other test touches this var.
        unsafe {
            std::env::set_var("CLAUDE_CODE_USE_FOUNDRY", "1");
        }
        assert!(claude_process_env_provides_auth());
        unsafe {
            std::env::remove_var("CLAUDE_CODE_USE_FOUNDRY");
        }
    }

    #[test]
    fn auth_env_value_enabled_rejects_falsey_values() {
        assert!(auth_env_value_enabled("1"));
        assert!(auth_env_value_enabled("true"));
        assert!(auth_env_value_enabled("sk-ant-123"));
        for value in ["", " ", "0", "false", "FALSE", "no", "off"] {
            assert!(!auth_env_value_enabled(value), "{value:?}");
        }
    }

    #[test]
    fn claude_settings_auth_detects_providers_and_helpers() {
        assert!(claude_settings_provide_auth(
            r#"{"env":{"CLAUDE_CODE_USE_BEDROCK":"1","AWS_REGION":"us-east-1"}}"#
        ));
        assert!(claude_settings_provide_auth(
            r#"{"env":{"CLAUDE_CODE_USE_VERTEX":"true"}}"#
        ));
        assert!(claude_settings_provide_auth(
            r#"{"env":{"CLAUDE_CODE_USE_FOUNDRY":"1"}}"#
        ));
        assert!(claude_settings_provide_auth(
            r#"{"env":{"ANTHROPIC_AUTH_TOKEN":"tok"}}"#
        ));
        assert!(claude_settings_provide_auth(
            r#"{"env":{"ANTHROPIC_API_KEY":"sk-ant"}}"#
        ));
        assert!(claude_settings_provide_auth(
            r#"{"apiKeyHelper":"~/bin/get-key.sh"}"#
        ));
    }

    #[test]
    fn claude_settings_auth_ignores_disabled_or_missing_entries() {
        assert!(!claude_settings_provide_auth("{}"));
        assert!(!claude_settings_provide_auth("not json"));
        assert!(!claude_settings_provide_auth(r#"{"apiKeyHelper":"  "}"#));
        assert!(!claude_settings_provide_auth(
            r#"{"env":{"CLAUDE_CODE_USE_BEDROCK":"0","ANTHROPIC_API_KEY":""}}"#
        ));
        assert!(!claude_settings_provide_auth(
            r#"{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}"#
        ));
    }

    #[test]
    fn token_needs_refresh_does_not_force_when_expires_missing() {
        // OpenUsage alignment: missing expires_at must not force rotation.
        let oauth = ClaudeOauthCredentials {
            access_token: Some("token".into()),
            refresh_token: Some("refresh".into()),
            expires_at: None,
            ..Default::default()
        };
        assert!(!token_needs_refresh(&oauth, 1_700_000_000_000));
    }

    #[test]
    fn token_needs_refresh_respects_buffer_for_ms_and_secs() {
        let now_ms = 1_700_000_000_000u64;
        let near = ClaudeOauthCredentials {
            expires_at: Some(now_ms + 60_000), // 1 minute left
            ..Default::default()
        };
        assert!(token_needs_refresh(&near, now_ms));

        let far = ClaudeOauthCredentials {
            expires_at: Some(now_ms + 30 * 60 * 1000), // 30 minutes
            ..Default::default()
        };
        assert!(!token_needs_refresh(&far, now_ms));

        // Seconds form (legacy) still works
        let secs = ClaudeOauthCredentials {
            expires_at: Some(now_ms / 1000 + 60),
            ..Default::default()
        };
        assert!(token_needs_refresh(&secs, now_ms));
    }

    #[test]
    fn usage_window_parses_rfc3339_and_epoch_resets_at() {
        let iso: ClaudeUsageWindow = serde_json::from_str(
            r#"{"utilization":27.0,"resets_at":"2026-09-25T20:00:00.396935+00:00"}"#,
        )
        .expect("parse iso");
        assert_eq!(iso.resets_at, Some(1790366400));

        let epoch: ClaudeUsageWindow =
            serde_json::from_str(r#"{"utilization":1,"resets_at":1790366400}"#)
                .expect("parse epoch");
        assert_eq!(epoch.resets_at, Some(1790366400));
    }

    #[test]
    fn rate_limit_window_converts_fraction_to_percent() {
        let msg: Value = serde_json::from_str(
            r#"{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{
                "five_hour":{"utilization":0.33,"resetsAt":1790348400},
                "seven_day":{"utilization":0.18,"resetsAt":1790510400}}}}"#,
        )
        .expect("parse");
        let windows = &msg["rate_limit_info"]["unifiedWindows"];
        let session = rate_limit_window(windows, "five_hour").expect("five_hour");
        assert!((session.used_percent - 33.0).abs() < 1e-9);
        assert_eq!(session.resets_at, Some(1790348400));
        assert!(rate_limit_window(windows, "seven_day_sonnet").is_none());
    }

    #[test]
    fn drop_expired_windows_hides_windows_past_their_reset() {
        let window = |resets_at| {
            Some(ClaudeUsageWindowSnapshot {
                used_percent: 36.0,
                resets_at,
            })
        };
        let snapshot = ClaudeUsageSnapshot {
            plan_type: None,
            plan_tier: None,
            session: window(Some(1_000)),
            weekly: window(Some(2_000)),
            sonnet_weekly: window(None),
            extra_usage_spent: None,
            extra_usage_limit: None,
            fetched_at: 0,
        };
        let result = drop_expired_windows(snapshot, 1_000);
        assert!(result.session.is_none());
        assert_eq!(result.weekly, window(Some(2_000)));
        assert_eq!(result.sonnet_weekly, window(None));
    }

    #[test]
    fn merge_usage_window_never_regresses_within_same_window() {
        let w = |pct: f64, reset: u64| {
            Some(ClaudeUsageWindowSnapshot {
                used_percent: pct,
                resets_at: Some(reset),
            })
        };
        // Replayed older event in the same window keeps the higher value.
        assert_eq!(merge_usage_window(w(30.0, 100), w(20.0, 100)), w(30.0, 100));
        // Newer data in the same window wins.
        assert_eq!(merge_usage_window(w(30.0, 100), w(35.0, 100)), w(35.0, 100));
        // A new window (later reset) wins even with lower usage.
        assert_eq!(merge_usage_window(w(90.0, 100), w(1.0, 200)), w(1.0, 200));
        // An event from an older window is ignored.
        assert_eq!(merge_usage_window(w(1.0, 200), w(90.0, 100)), w(1.0, 200));
        assert_eq!(merge_usage_window(None, w(5.0, 100)), w(5.0, 100));
        assert_eq!(merge_usage_window(w(5.0, 100), None), w(5.0, 100));
    }

    #[test]
    fn usage_cache_freshness_requires_recent_api_fetch() {
        let entry = |cached_at: u64, api_fetched_at: u64| {
            ClaudeUsageCacheEntry {
            cached_at,
            api_fetched_at,
            snapshot: serde_json::from_str(r#"{"planType":null,"session":null,"weekly":null,"sonnetWeekly":null,"extraUsageSpent":null,"extraUsageLimit":null,"fetchedAt":0}"#).expect("snapshot"),
        }
        };
        let now = 10_000;
        assert!(is_claude_usage_cache_fresh(&entry(now - 60, now - 60), now));
        // Run events keep it fresh while the API fetch is < 30 min old.
        assert!(is_claude_usage_cache_fresh(
            &entry(now - 60, now - 20 * 60),
            now
        ));
        assert!(!is_claude_usage_cache_fresh(
            &entry(now - 60, now - 31 * 60),
            now
        ));
        assert!(!is_claude_usage_cache_fresh(
            &entry(now - 6 * 60, now - 6 * 60),
            now
        ));
        // Seeded only from runs (never fetched from API) → still fetch the API.
        assert!(!is_claude_usage_cache_fresh(&entry(now, 0), now));
    }

    #[test]
    fn usage_snapshot_without_plan_tier_still_parses() {
        let raw = r#"{
            "planType": "max",
            "session": null,
            "weekly": null,
            "sonnetWeekly": null,
            "extraUsageSpent": null,
            "extraUsageLimit": null,
            "fetchedAt": 1
        }"#;
        let snapshot: ClaudeUsageSnapshot = serde_json::from_str(raw).expect("parse");
        assert_eq!(snapshot.plan_type.as_deref(), Some("max"));
        assert_eq!(snapshot.plan_tier, None);
    }

    #[test]
    fn oauth_credentials_roundtrip_preserves_unknown_fields() {
        let raw = r#"{
            "claudeAiOauth": {
                "accessToken": "a",
                "refreshToken": "r",
                "expiresAt": 1700000000000,
                "subscriptionType": "pro",
                "scopes": ["user:profile", "user:inference"],
                "rateLimitTier": "default_claude_ai",
                "customFutureField": {"nested": true}
            },
            "otherTopLevel": 1
        }"#;
        let parsed = parse_claude_credentials(raw).expect("parse");
        let oauth = parsed.claude_ai_oauth.as_ref().expect("oauth");
        assert_eq!(oauth.access_token.as_deref(), Some("a"));
        assert_eq!(oauth.subscription_type.as_deref(), Some("pro"));
        assert!(oauth_has_usage_scope(oauth));
        assert!(oauth.extra.contains_key("customFutureField"));

        let serialized = serde_json::to_value(&parsed).expect("serialize");
        assert_eq!(
            serialized["claudeAiOauth"]["customFutureField"]["nested"],
            true
        );
        assert_eq!(serialized["otherTopLevel"], 1);
    }

    #[test]
    fn oauth_has_usage_scope_detects_missing_profile() {
        let missing = ClaudeOauthCredentials {
            scopes: Some(vec!["user:inference".into()]),
            ..Default::default()
        };
        assert!(!oauth_has_usage_scope(&missing));

        let ok = ClaudeOauthCredentials {
            scopes: Some(vec!["user:profile".into(), "user:inference".into()]),
            ..Default::default()
        };
        assert!(oauth_has_usage_scope(&ok));
    }
}
