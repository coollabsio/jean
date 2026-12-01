use crate::platform::silent_command;
use serde::Serialize;
use sha2::{Digest, Sha256};
use std::ffi::{OsStr, OsString};
use std::io::Read;
use std::path::{Path, PathBuf};
use tauri::AppHandle;

#[derive(Debug, Serialize)]
pub struct PluginStatus {
    pub installed: bool,
    pub version: Option<String>,
    pub install_supported: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub unsupported_reason: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub backends: Option<Vec<BackendPluginStatus>>,
    /// Newest upstream release, when Jean can check it (RTK, pstack, Caveman).
    #[serde(skip_serializing_if = "Option::is_none")]
    pub latest_version: Option<String>,
    /// Installed release of a versioned skill pack (pstack, Caveman). For
    /// these packs `version` lists the covered backends instead.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub installed_version: Option<String>,
}

#[derive(Debug, Serialize, Clone, PartialEq)]
pub struct BackendPluginStatus {
    pub id: String,
    pub label: String,
    pub installed: bool,
}

const SUPERPOWERS_GIT_WORKTREE_SKILL: &str = "using-git-worktrees";
const SUPERPOWERS_REPO_URL: &str = "https://github.com/obra/superpowers";
const SUPERPOWERS_ARCHIVE_URL: &str =
    "https://github.com/obra/superpowers/archive/refs/heads/main.zip";
// Claude Code/Codex/Pi port of cursor/plugins pstack. The upstream skills use
// Cursor-only tool names and paths, so Jean installs the port instead.
const PSTACK_REPO_URL: &str = "https://github.com/michael-denyer/pstack-claude";
const PSTACK_MARKETPLACE: &str = "michael-denyer/pstack-claude";
// Claude and Codex both name the plugin `pstack` in the `pstack-claude` marketplace.
const PSTACK_PLUGIN: &str = "pstack@pstack-claude";
const PSTACK_MARKETPLACE_NAME: &str = "pstack-claude";
const PSTACK_LATEST_MANIFEST_URL: &str =
    "https://raw.githubusercontent.com/michael-denyer/pstack-claude/main/.claude-plugin/marketplace.json";
const CAVEMAN_PLUGIN: &str = "caveman@caveman";
const CAVEMAN_MARKETPLACE_NAME: &str = "caveman";
const CAVEMAN_LATEST_MANIFEST_URL: &str =
    "https://raw.githubusercontent.com/JuliusBrussee/caveman/main/.claude-plugin/plugin.json";
// Theo's everyday skill pack (MIT). Skills are copied as-is; there is no
// Claude/Codex marketplace plugin. Skill folders are named full-send, council,
// and so on — not "tstack" — so status uses a marker skill, not a name match.
const TSTACK_REPO_URL: &str = "https://github.com/t3dotgg/tstack";
const TSTACK_MARKER_SKILL: &str = "full-send";
const TSTACK_KNOWN_SKILLS: &[&str] = &[
    "babysit-pr",
    "council",
    "file-pr",
    "full-send",
    "full-stop",
    "leaving-pr-comments",
    "modernize",
    "sol-loop",
    "takeover",
];
// Cloudflare security-audit skill (MIT). One skill directory under skills/.
// https://github.com/cloudflare/security-audit-skill
const SECURITY_AUDIT_REPO_URL: &str = "https://github.com/cloudflare/security-audit-skill";
const SECURITY_AUDIT_MARKER_SKILL: &str = "security-audit";
const SECURITY_AUDIT_KNOWN_SKILLS: &[&str] = &[SECURITY_AUDIT_MARKER_SKILL];
const RTK_RELEASE_LATEST_API: &str = "https://api.github.com/repos/rtk-ai/rtk/releases/latest";
const RTK_CLI_DIR_NAME: &str = "rtk-cli";
const RTK_BINARY_NAME: &str = if cfg!(windows) { "rtk.exe" } else { "rtk" };
const RTK_ARM64_MIN_GLIBC: (u32, u32) = (2, 39);
const CAVEMAN_UNIX_INSTALL_URL: &str =
    "https://raw.githubusercontent.com/JuliusBrussee/caveman/main/install.sh";
const RTK_UNIX_INSTALL_URL: &str =
    "https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh";

fn superpowers_claude_plugin_target() -> &'static str {
    "superpowers@claude-plugins-official"
}

fn is_blocked_superpowers_skill_dir(name: &str) -> bool {
    name == SUPERPOWERS_GIT_WORKTREE_SKILL
        || name == format!("superpowers-{SUPERPOWERS_GIT_WORKTREE_SKILL}")
}

fn caveman_unix_install_command(backends: &[&str]) -> String {
    let only_args = backends
        .iter()
        .map(|backend| format!(" --only {backend}"))
        .collect::<String>();
    format!("curl -fsSL {CAVEMAN_UNIX_INSTALL_URL} | bash -s -- --non-interactive{only_args}")
}

fn rtk_unix_install_command() -> String {
    format!("curl -fsSL {RTK_UNIX_INSTALL_URL} | sh")
}

pub async fn check_opinionated_plugin_status(
    app: AppHandle,
    plugin_name: String,
) -> Result<PluginStatus, String> {
    match plugin_name.as_str() {
        "rtk" => check_rtk_status(&app).await,
        "caveman" => check_caveman_status(&app).await,
        "superpowers" => check_superpowers_status(&app).await,
        "pstack" => check_pstack_status(&app).await,
        "tstack" => check_tstack_status(&app).await,
        "security-audit" => check_security_audit_status(&app).await,
        _ => Err(format!("Unknown plugin: {plugin_name}")),
    }
}

pub async fn install_opinionated_plugin(
    app: AppHandle,
    plugin_name: String,
) -> Result<String, String> {
    match plugin_name.as_str() {
        "rtk" => install_rtk(&app).await,
        "caveman" => install_caveman(&app).await,
        "superpowers" => install_superpowers(&app).await,
        "pstack" => install_pstack(&app).await,
        "tstack" => install_tstack(&app).await,
        "security-audit" => install_security_audit(&app).await,
        _ => Err(format!("Unknown plugin: {plugin_name}")),
    }
}

pub async fn uninstall_opinionated_plugin(
    app: AppHandle,
    plugin_name: String,
) -> Result<String, String> {
    match plugin_name.as_str() {
        "caveman" => uninstall_caveman(&app).await,
        "superpowers" => uninstall_superpowers(&app).await,
        "pstack" => uninstall_pstack(&app).await,
        "tstack" => uninstall_tstack(&app).await,
        "security-audit" => uninstall_security_audit(&app).await,
        "rtk" => {
            Err("RTK is a system-wide CLI; uninstall it with your package manager".to_string())
        }
        _ => Err(format!("Unknown plugin: {plugin_name}")),
    }
}

async fn check_rtk_status(app: &AppHandle) -> Result<PluginStatus, String> {
    let unsupported_reason = current_rtk_install_unsupported_reason();
    let install_supported = unsupported_reason.is_none();
    let managed_binary = rtk_binary_path(app).ok();
    let unix_binary = dirs::home_dir().map(|home| home.join(".local/bin").join(RTK_BINARY_NAME));
    if let Some(parent) = unix_binary
        .as_ref()
        .filter(|binary| binary.exists())
        .and_then(|binary| binary.parent())
    {
        add_dir_to_process_path(parent)?;
    }
    let result = tokio::task::spawn_blocking(move || {
        let path_result = silent_command("rtk").arg("--version").output();
        if matches!(&path_result, Ok(output) if output.status.success()) {
            return path_result;
        }

        if let Some(binary) = managed_binary {
            if binary.exists() {
                return silent_command(binary).arg("--version").output();
            }
        }

        if let Some(binary) = unix_binary {
            if binary.exists() {
                return silent_command(binary).arg("--version").output();
            }
        }

        path_result
    })
    .await
    .map_err(|e| e.to_string())?;

    match result {
        Ok(output) if output.status.success() => {
            let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
            let version = extract_version(&stdout);
            let latest_version = fetch_rtk_latest_version().await;
            Ok(PluginStatus {
                installed: true,
                version,
                install_supported,
                unsupported_reason,
                backends: None,
                latest_version,
                installed_version: None,
            })
        }
        _ => Ok(PluginStatus {
            installed: false,
            version: None,
            install_supported,
            unsupported_reason,
            backends: None,
            latest_version: None,
            installed_version: None,
        }),
    }
}

async fn check_caveman_status(app: &AppHandle) -> Result<PluginStatus, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let statuses = opinionated_backend_statuses(&home, "caveman");
    let covered_backends = statuses
        .iter()
        .filter(|backend| backend.installed)
        .map(|backend| backend.id.as_str())
        .collect::<Vec<_>>();

    let installed = caveman_status_installed(&covered_backends, &detected_jean_backends(app));

    let version = if covered_backends.is_empty() {
        None
    } else {
        Some(covered_backends.join(", "))
    };

    let (installed_version, latest_version) =
        plugin_versions(&home, "caveman", !covered_backends.is_empty()).await;

    Ok(PluginStatus {
        installed,
        version,
        install_supported: true,
        unsupported_reason: None,
        backends: Some(statuses),
        latest_version,
        installed_version,
    })
}

async fn install_rtk(_app: &AppHandle) -> Result<String, String> {
    #[cfg(unix)]
    {
        install_rtk_unix().await
    }
    #[cfg(not(unix))]
    {
        install_rtk_direct(_app).await
    }
}

#[cfg(unix)]
async fn install_rtk_unix() -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let install_dir = home.join(".local").join("bin");
    let command = rtk_unix_install_command();
    let output =
        tokio::task::spawn_blocking(move || silent_command("sh").args(["-c", &command]).output())
            .await
            .map_err(|e| e.to_string())?
            .map_err(|e| format!("Failed to run RTK curl installer: {e}"))?;

    if !output.status.success() {
        return Err(command_failure_message(
            "RTK curl installer failed",
            &output,
        ));
    }

    add_dir_to_process_path(&install_dir)?;
    let binary_path = install_dir.join(RTK_BINARY_NAME);
    let init_output = silent_command(&binary_path)
        .args(["init", "-g"])
        .output()
        .map_err(|e| format!("Failed to initialize RTK: {e}"))?;
    if !init_output.status.success() {
        return Ok(format!(
            "RTK installed to {} but init had warnings: {}",
            binary_path.display(),
            command_output_detail(&init_output)
        ));
    }

    Ok(format!(
        "RTK installed and initialized successfully at {}",
        binary_path.display()
    ))
}

#[cfg(not(unix))]
async fn install_rtk_direct(app: &AppHandle) -> Result<String, String> {
    if let Some(reason) = current_rtk_install_unsupported_reason() {
        return Err(reason);
    }

    let asset = current_rtk_asset()?;
    let binary_path = rtk_binary_path(app)?;

    let (archive, checksums) = download_rtk_release(&asset).await?;
    verify_rtk_checksum(&archive, &checksums, asset.name)?;

    let binary = match asset.format {
        RtkArchiveFormat::Zip => extract_rtk_zip_binary(&archive, asset.binary_name)?,
        RtkArchiveFormat::TarGz => extract_rtk_tar_gz_binary(&archive, asset.binary_name)?,
    };

    if let Some(parent) = binary_path.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("Failed to create RTK install directory: {e}"))?;
    }
    crate::platform::write_binary_file(&binary_path, &binary)
        .map_err(|e| format!("Failed to install RTK binary: {e}"))?;
    if let Some(parent) = binary_path.parent() {
        add_dir_to_process_path(parent)?;
        persist_rtk_dir_to_user_path(parent);
    }

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mut perms = std::fs::metadata(&binary_path)
            .map_err(|e| format!("Failed to get RTK binary metadata: {e}"))?
            .permissions();
        perms.set_mode(0o755);
        std::fs::set_permissions(&binary_path, perms)
            .map_err(|e| format!("Failed to set RTK binary permissions: {e}"))?;
    }

    let verify_output = silent_command(&binary_path)
        .arg("--version")
        .output()
        .map_err(|e| format!("Failed to verify RTK installation: {e}"))?;
    if !verify_output.status.success() {
        return Err(command_failure_message(
            "RTK verification failed",
            &verify_output,
        ));
    }

    let init_result = silent_command(&binary_path).args(["init", "-g"]).output();
    match init_result {
        Ok(output) if output.status.success() => Ok(format!(
            "RTK installed and initialized successfully at {}",
            binary_path.display()
        )),
        Ok(output) => Ok(format!(
            "RTK installed to {} but init had warnings: {}",
            binary_path.display(),
            command_output_detail(&output)
        )),
        Err(e) => Ok(format!(
            "RTK installed to {} but init failed: {e}",
            binary_path.display()
        )),
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum RtkArchiveFormat {
    Zip,
    TarGz,
}

#[derive(Debug, Clone, Copy)]
struct RtkAsset {
    name: &'static str,
    binary_name: &'static str,
    format: RtkArchiveFormat,
}

#[derive(Debug, serde::Deserialize)]
struct RtkGitHubRelease {
    assets: Vec<RtkGitHubAsset>,
}

#[derive(Debug, serde::Deserialize)]
struct RtkGitHubReleaseTag {
    tag_name: String,
}

/// Best effort: a network or rate-limit failure only hides the update hint.
async fn fetch_rtk_latest_version() -> Option<String> {
    let client = reqwest::Client::builder()
        .user_agent("Jean-App/1.0")
        .timeout(std::time::Duration::from_secs(5))
        .build()
        .ok()?;
    let release: RtkGitHubReleaseTag = client
        .get(RTK_RELEASE_LATEST_API)
        .header("Accept", "application/vnd.github+json")
        .send()
        .await
        .ok()?
        .error_for_status()
        .ok()?
        .json()
        .await
        .ok()?;
    extract_version(&release.tag_name)
}

/// Installed and newest upstream release of a versioned skill pack.
/// Skips the network check when no backend has the pack.
async fn plugin_versions(
    home: &Path,
    plugin_id: &str,
    any_installed: bool,
) -> (Option<String>, Option<String>) {
    if !any_installed {
        return (None, None);
    }
    let installed = installed_plugin_version(home, plugin_id);
    let latest = match installed {
        Some(_) => fetch_latest_plugin_version(plugin_id).await,
        None => None,
    };
    (installed, latest)
}

/// Claude's plugin registry first, then the Codex plugin cache, then the
/// version Jean recorded at install (skills-only backends have no registry).
fn installed_plugin_version(home: &Path, plugin_id: &str) -> Option<String> {
    claude_plugin_version(home, plugin_id)
        .or_else(|| match plugin_id {
            "pstack" => codex_plugin_cache_version(home, PSTACK_MARKETPLACE_NAME, "pstack"),
            _ => None,
        })
        .or_else(|| {
            std::fs::read_to_string(plugin_version_marker_path(home, plugin_id))
                .ok()
                .and_then(|value| extract_version(&value))
        })
}

fn claude_plugin_version(home: &Path, plugin_id: &str) -> Option<String> {
    let path = home
        .join(".claude")
        .join("plugins")
        .join("installed_plugins.json");
    let json: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(path).ok()?).ok()?;
    let plugins = json.get("plugins")?;
    claude_plugin_keys(plugin_id).iter().find_map(|key| {
        plugins
            .get(key)?
            .as_array()?
            .iter()
            .find_map(|entry| entry.get("version")?.as_str().and_then(extract_version))
    })
}

/// Codex keeps one cache dir per installed version:
/// `~/.codex/plugins/cache/<marketplace>/<plugin>/<version>`.
fn codex_plugin_cache_version(home: &Path, marketplace: &str, plugin: &str) -> Option<String> {
    let dir = home
        .join(".codex")
        .join("plugins")
        .join("cache")
        .join(marketplace)
        .join(plugin);
    std::fs::read_dir(dir)
        .ok()?
        .flatten()
        .filter(|entry| entry.path().is_dir())
        .filter_map(|entry| extract_version(&entry.file_name().to_string_lossy()))
        .max_by_key(|version| version_key(version))
}

fn version_key(version: &str) -> Vec<u64> {
    version
        .split('.')
        .map(|part| part.parse().unwrap_or(0))
        .collect()
}

fn plugin_version_marker_path(home: &Path, plugin_id: &str) -> PathBuf {
    home.join(".jean")
        .join("opinionated")
        .join(format!("{plugin_id}-version.txt"))
}

/// Best effort: a failed write only hides the update hint for skills-only backends.
fn write_plugin_version_marker(home: &Path, plugin_id: &str, version: Option<&str>) {
    let Some(version) = version else {
        return;
    };
    let path = plugin_version_marker_path(home, plugin_id);
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    let _ = std::fs::write(path, version);
}

/// Best effort: a network or rate-limit failure only hides the update hint.
async fn fetch_latest_plugin_version(plugin_id: &str) -> Option<String> {
    let url = match plugin_id {
        "pstack" => PSTACK_LATEST_MANIFEST_URL,
        "caveman" => CAVEMAN_LATEST_MANIFEST_URL,
        _ => return None,
    };
    let client = reqwest::Client::builder()
        .user_agent("Jean-App/1.0")
        .timeout(std::time::Duration::from_secs(5))
        .build()
        .ok()?;
    let manifest: serde_json::Value = client
        .get(url)
        .send()
        .await
        .ok()?
        .error_for_status()
        .ok()?
        .json()
        .await
        .ok()?;
    plugin_manifest_version(&manifest, plugin_id)
}

/// Reads the version from a Claude `plugin.json` (top-level `version`) or a
/// `marketplace.json` (the `plugins[]` entry named `plugin_name`).
fn plugin_manifest_version(manifest: &serde_json::Value, plugin_name: &str) -> Option<String> {
    manifest
        .get("plugins")
        .and_then(serde_json::Value::as_array)
        .and_then(|plugins| {
            plugins.iter().find(|plugin| {
                plugin.get("name").and_then(serde_json::Value::as_str) == Some(plugin_name)
            })
        })
        .and_then(|plugin| plugin.get("version"))
        .or_else(|| manifest.get("version"))
        .and_then(serde_json::Value::as_str)
        .and_then(extract_version)
}

#[derive(Debug, serde::Deserialize)]
struct RtkGitHubAsset {
    name: String,
    browser_download_url: String,
}

fn rtk_binary_path(app: &AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;
    Ok(app_data_dir.join(RTK_CLI_DIR_NAME).join(RTK_BINARY_NAME))
}

fn add_dir_to_process_path(dir: &Path) -> Result<(), String> {
    let current = std::env::var_os("PATH");
    let updated = path_with_prepended_dir(current.as_deref(), dir)?;
    std::env::set_var("PATH", updated);
    Ok(())
}

fn path_with_prepended_dir(current: Option<&OsStr>, dir: &Path) -> Result<OsString, String> {
    let existing: Vec<PathBuf> = current
        .map(std::env::split_paths)
        .into_iter()
        .flatten()
        .collect();

    if existing.iter().any(|path| path == dir) {
        return current
            .map(OsStr::to_os_string)
            .ok_or_else(|| "PATH is empty".to_string());
    }

    let mut updated = Vec::with_capacity(existing.len() + 1);
    updated.push(dir.to_path_buf());
    updated.extend(existing);
    std::env::join_paths(updated).map_err(|e| format!("Failed to update PATH for RTK: {e}"))
}

#[cfg(windows)]
fn persist_rtk_dir_to_user_path(dir: &Path) {
    let dir = dir.to_string_lossy().to_string();
    let script = r#"
$dir = $args[0]
$old = [Environment]::GetEnvironmentVariable('Path', 'User')
if ([string]::IsNullOrWhiteSpace($old)) {
  [Environment]::SetEnvironmentVariable('Path', $dir, 'User')
  exit 0
}
$parts = $old -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
if ($parts -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', ($old.TrimEnd(';') + ';' + $dir), 'User')
}
"#;
    match silent_command("powershell")
        .args([
            "-NoProfile",
            "-ExecutionPolicy",
            "Bypass",
            "-Command",
            script,
            &dir,
        ])
        .output()
    {
        Ok(output) if output.status.success() => {}
        Ok(output) => log::warn!(
            "Failed to persist RTK install dir to user PATH: {}",
            command_output_detail(&output)
        ),
        Err(e) => log::warn!("Failed to run PowerShell while persisting RTK PATH: {e}"),
    }
}

#[cfg(not(windows))]
fn persist_rtk_dir_to_user_path(_dir: &Path) {}

fn current_rtk_asset() -> Result<RtkAsset, String> {
    rtk_asset_for_platform(std::env::consts::OS, std::env::consts::ARCH)
}

fn parse_glibc_version(value: &str) -> Option<(u32, u32)> {
    let mut parts = value.split_whitespace();
    if parts.next()? != "glibc" {
        return None;
    }
    let (major, minor) = parts.next()?.split_once('.')?;
    Some((major.parse().ok()?, minor.parse().ok()?))
}

fn host_glibc_version() -> Option<(u32, u32)> {
    if std::env::consts::OS != "linux" {
        return None;
    }

    let output = silent_command("getconf")
        .arg("GNU_LIBC_VERSION")
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    parse_glibc_version(&String::from_utf8_lossy(&output.stdout))
}

fn current_rtk_install_unsupported_reason() -> Option<String> {
    rtk_install_unsupported_reason(
        std::env::consts::OS,
        std::env::consts::ARCH,
        host_glibc_version(),
    )
}

fn rtk_install_unsupported_reason(
    os: &str,
    arch: &str,
    glibc_version: Option<(u32, u32)>,
) -> Option<String> {
    if os != "linux" || arch != "aarch64" {
        return None;
    }

    match glibc_version {
        Some(version) if version >= RTK_ARM64_MIN_GLIBC => None,
        Some((major, minor)) => Some(format!(
            "RTK's Linux ARM64 binary requires glibc 2.39 or newer; this system has glibc {major}.{minor}"
        )),
        None => Some(
            "RTK installation is disabled on Linux ARM64 because Jean could not verify glibc 2.39 or newer"
                .to_string(),
        ),
    }
}

fn rtk_asset_for_platform(os: &str, arch: &str) -> Result<RtkAsset, String> {
    let asset = match (os, arch) {
        ("windows", "x86_64") => RtkAsset {
            name: "rtk-x86_64-pc-windows-msvc.zip",
            binary_name: "rtk.exe",
            format: RtkArchiveFormat::Zip,
        },
        ("macos", "aarch64") => RtkAsset {
            name: "rtk-aarch64-apple-darwin.tar.gz",
            binary_name: "rtk",
            format: RtkArchiveFormat::TarGz,
        },
        ("macos", "x86_64") => RtkAsset {
            name: "rtk-x86_64-apple-darwin.tar.gz",
            binary_name: "rtk",
            format: RtkArchiveFormat::TarGz,
        },
        ("linux", "x86_64") => RtkAsset {
            name: "rtk-x86_64-unknown-linux-musl.tar.gz",
            binary_name: "rtk",
            format: RtkArchiveFormat::TarGz,
        },
        ("linux", "aarch64") => RtkAsset {
            name: "rtk-aarch64-unknown-linux-gnu.tar.gz",
            binary_name: "rtk",
            format: RtkArchiveFormat::TarGz,
        },
        _ => {
            return Err(format!(
                "Unsupported RTK platform: {os}/{arch}. Install manually from https://github.com/rtk-ai/rtk/releases"
            ))
        }
    };
    Ok(asset)
}

async fn download_rtk_release(asset: &RtkAsset) -> Result<(Vec<u8>, String), String> {
    let client = reqwest::Client::builder()
        .user_agent("Jean-App/1.0")
        .redirect(reqwest::redirect::Policy::limited(10))
        .build()
        .map_err(|e| format!("Failed to create HTTP client: {e}"))?;

    let release: RtkGitHubRelease = client
        .get(RTK_RELEASE_LATEST_API)
        .header("Accept", "application/vnd.github+json")
        .send()
        .await
        .map_err(|e| format!("Failed to fetch RTK release info: {e}"))?
        .error_for_status()
        .map_err(|e| format!("Failed to fetch RTK release info: {e}"))?
        .json()
        .await
        .map_err(|e| format!("Failed to parse RTK release info: {e}"))?;

    let archive_url = release_asset_url(&release, asset.name)?;
    let checksums_url = release_asset_url(&release, "checksums.txt")?;

    let archive = client
        .get(archive_url)
        .send()
        .await
        .map_err(|e| format!("Failed to download RTK archive: {e}"))?
        .error_for_status()
        .map_err(|e| format!("Failed to download RTK archive: {e}"))?
        .bytes()
        .await
        .map_err(|e| format!("Failed to read RTK archive: {e}"))?
        .to_vec();

    let checksums = client
        .get(checksums_url)
        .send()
        .await
        .map_err(|e| format!("Failed to download RTK checksums: {e}"))?
        .error_for_status()
        .map_err(|e| format!("Failed to download RTK checksums: {e}"))?
        .text()
        .await
        .map_err(|e| format!("Failed to read RTK checksums: {e}"))?;

    Ok((archive, checksums))
}

fn release_asset_url(release: &RtkGitHubRelease, name: &str) -> Result<String, String> {
    release
        .assets
        .iter()
        .find(|asset| asset.name == name)
        .map(|asset| asset.browser_download_url.clone())
        .ok_or_else(|| format!("RTK release asset not found: {name}"))
}

fn rtk_expected_checksum<'a>(checksums: &'a str, asset_name: &str) -> Option<&'a str> {
    checksums.lines().find_map(|line| {
        let mut parts = line.split_whitespace();
        let checksum = parts.next()?;
        let name = parts.next()?;
        (name == asset_name).then_some(checksum)
    })
}

fn verify_rtk_checksum(archive: &[u8], checksums: &str, asset_name: &str) -> Result<(), String> {
    let expected = rtk_expected_checksum(checksums, asset_name)
        .ok_or_else(|| format!("Checksum for {asset_name} not found"))?;
    let actual = format!("{:x}", Sha256::digest(archive));
    if expected != actual {
        return Err(format!(
            "RTK checksum mismatch for {asset_name}: expected {expected}, got {actual}"
        ));
    }
    Ok(())
}

fn extract_rtk_zip_binary(archive: &[u8], binary_name: &str) -> Result<Vec<u8>, String> {
    let cursor = std::io::Cursor::new(archive);
    let mut zip =
        zip::ZipArchive::new(cursor).map_err(|e| format!("Failed to open RTK zip: {e}"))?;

    for i in 0..zip.len() {
        let mut file = zip
            .by_index(i)
            .map_err(|e| format!("Failed to read RTK zip entry: {e}"))?;
        let Some(name) = file.enclosed_name().and_then(|path| {
            path.file_name()
                .and_then(|name| name.to_str())
                .map(|name| name.to_string())
        }) else {
            continue;
        };

        if name == binary_name {
            let mut binary = Vec::new();
            file.read_to_end(&mut binary)
                .map_err(|e| format!("Failed to read RTK binary from zip: {e}"))?;
            return Ok(binary);
        }
    }

    Err(format!("RTK binary {binary_name} not found in zip"))
}

fn extract_rtk_tar_gz_binary(archive: &[u8], binary_name: &str) -> Result<Vec<u8>, String> {
    let cursor = std::io::Cursor::new(archive);
    let decoder = flate2::read::GzDecoder::new(cursor);
    let mut tar = tar::Archive::new(decoder);

    for entry in tar
        .entries()
        .map_err(|e| format!("Failed to read RTK tar entries: {e}"))?
    {
        let mut entry = entry.map_err(|e| format!("Failed to read RTK tar entry: {e}"))?;
        let path = entry
            .path()
            .map_err(|e| format!("Failed to read RTK tar path: {e}"))?;
        let Some(name) = path.file_name().and_then(|name| name.to_str()) else {
            continue;
        };

        if name == binary_name {
            let mut binary = Vec::new();
            entry
                .read_to_end(&mut binary)
                .map_err(|e| format!("Failed to read RTK binary from tar: {e}"))?;
            return Ok(binary);
        }
    }

    Err(format!("RTK binary {binary_name} not found in tar.gz"))
}

fn command_failure_message(prefix: &str, output: &std::process::Output) -> String {
    format!("{prefix}: {}", command_output_detail(output))
}

fn command_output_detail(output: &std::process::Output) -> String {
    let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
    if !stderr.is_empty() {
        return stderr;
    }
    let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
    if !stdout.is_empty() {
        return stdout;
    }
    format!("exit code {}", output.status)
}

async fn install_caveman(app: &AppHandle) -> Result<String, String> {
    let latest_version = fetch_latest_plugin_version("caveman").await;
    let detected_backends = detected_jean_backends(app);
    let backends = installable_jean_backends()
        .iter()
        .map(|(id, _)| *id)
        .collect::<Vec<_>>();
    let native_backends = detected_backends
        .iter()
        .copied()
        .filter(|backend| matches!(*backend, "claude" | "codex" | "opencode" | "cursor"))
        .collect::<Vec<_>>();

    // Headless Linux servers may use Jean-managed backends that are not visible
    // to the Caveman installer. Codex provides a reliable seed install that Jean
    // can mirror to every backend.
    #[cfg(target_os = "linux")]
    let native_backends = {
        let mut native_backends = native_backends;
        if native_backends.is_empty() {
            native_backends.push("codex");
        }
        native_backends
    };

    let install_result = if native_backends.is_empty() {
        None
    } else {
        #[cfg(unix)]
        let command = caveman_unix_install_command(&native_backends);

        #[cfg(not(unix))]
        let mut args = vec![
            "-y".to_string(),
            "github:JuliusBrussee/caveman".to_string(),
            "--".to_string(),
            "--non-interactive".to_string(),
        ];

        #[cfg(not(unix))]
        args.push("--with-init".to_string());

        #[cfg(not(unix))]
        for backend in &native_backends {
            args.push("--only".to_string());
            args.push((*backend).to_string());
        }

        Some(
            tokio::task::spawn_blocking(move || {
                #[cfg(unix)]
                return silent_command("sh").args(["-c", &command]).output();

                #[cfg(not(unix))]
                {
                    // Windows ships `npx.cmd`, which is not directly launchable.
                    let mut command = crate::platform::path_tool_command("npx");
                    command.args(args);
                    command.output()
                }
            })
            .await
            .map_err(|e| e.to_string())?,
        )
    };

    match install_result {
        Some(Ok(output)) if !output.status.success() => {
            let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
            let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
            let detail = if stderr.is_empty() { stdout } else { stderr };
            Err(format!("Failed to install Caveman: {detail}"))
        }
        Some(Err(e)) => Err(format!("Failed to run Caveman installer: {e}")),
        _ => {
            let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
            // The installer skips an installed Claude plugin, so update it here.
            if detected_backends.contains(&"claude")
                && claude_plugin_version(&home, "caveman").is_some()
            {
                update_marketplace_plugin(
                    &crate::claude_cli::resolve_cli_binary(app),
                    &CLAUDE_PLUGIN_CLI,
                    CAVEMAN_MARKETPLACE_NAME,
                    CAVEMAN_PLUGIN,
                )
                .await?;
            }
            write_plugin_version_marker(&home, "caveman", latest_version.as_deref());
            let backends_for_global = backends.clone();
            let global_result = tokio::task::spawn_blocking(move || {
                mirror_caveman_to_jean_global_backends(&home, &backends_for_global)
            })
            .await
            .map_err(|e| e.to_string())?;

            let mut warnings = Vec::new();
            if let Err(e) = global_result {
                warnings.push(e);
            }

            let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
            let statuses = opinionated_backend_statuses(&home, "caveman");
            let missing = statuses
                .iter()
                .filter(|status| backends.contains(&status.id.as_str()) && !status.installed)
                .map(|status| status.label.clone())
                .collect::<Vec<_>>();
            let installed = statuses
                .iter()
                .filter(|status| backends.contains(&status.id.as_str()) && status.installed)
                .map(|status| status.label.clone())
                .collect::<Vec<_>>();

            if missing.is_empty() {
                Ok(format!(
                    "Caveman installed for Jean backends: {}",
                    installed.join(", ")
                ))
            } else {
                let mut message = format!(
                    "Caveman partially installed. Installed: {}. Missing: {}",
                    if installed.is_empty() {
                        "none".to_string()
                    } else {
                        installed.join(", ")
                    },
                    missing.join(", ")
                );
                if !warnings.is_empty() {
                    message.push_str(&format!(". Warnings: {}", warnings.join("; ")));
                }
                Ok(message)
            }
        }
    }
}

async fn check_superpowers_status(app: &AppHandle) -> Result<PluginStatus, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let statuses = opinionated_backend_statuses(&home, "superpowers");
    let covered_backends = statuses
        .iter()
        .filter(|backend| backend.installed)
        .map(|backend| backend.id.as_str())
        .collect::<Vec<_>>();

    let version = if covered_backends.is_empty() {
        None
    } else {
        Some(covered_backends.join(", "))
    };

    Ok(PluginStatus {
        installed: superpowers_status_installed(&covered_backends, &detected_jean_backends(app)),
        version,
        install_supported: true,
        unsupported_reason: None,
        backends: Some(statuses),
        latest_version: None,
        installed_version: None,
    })
}

async fn check_pstack_status(app: &AppHandle) -> Result<PluginStatus, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let statuses = opinionated_backend_statuses(&home, "pstack");
    let covered_backends = statuses
        .iter()
        .filter(|backend| backend.installed)
        .map(|backend| backend.id.as_str())
        .collect::<Vec<_>>();

    let (installed_version, latest_version) =
        plugin_versions(&home, "pstack", !covered_backends.is_empty()).await;

    Ok(PluginStatus {
        installed: status_installed(&covered_backends, &detected_jean_backends(app)),
        version: (!covered_backends.is_empty()).then(|| covered_backends.join(", ")),
        install_supported: true,
        unsupported_reason: None,
        backends: Some(statuses),
        latest_version,
        installed_version,
    })
}

async fn check_security_audit_status(app: &AppHandle) -> Result<PluginStatus, String> {
    check_copied_skill_pack_status(app, "security-audit").await
}

async fn check_tstack_status(app: &AppHandle) -> Result<PluginStatus, String> {
    check_copied_skill_pack_status(app, "tstack").await
}

async fn check_copied_skill_pack_status(
    app: &AppHandle,
    plugin_id: &str,
) -> Result<PluginStatus, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let statuses = opinionated_backend_statuses(&home, plugin_id);
    let covered_backends = statuses
        .iter()
        .filter(|backend| backend.installed)
        .map(|backend| backend.id.as_str())
        .collect::<Vec<_>>();

    Ok(PluginStatus {
        installed: status_installed(&covered_backends, &detected_jean_backends(app)),
        version: (!covered_backends.is_empty()).then(|| covered_backends.join(", ")),
        install_supported: true,
        unsupported_reason: None,
        backends: Some(statuses),
        latest_version: None,
        installed_version: None,
    })
}

fn plugin_installed_marker(home: &std::path::Path, plugin_id: &str) -> bool {
    let data_dir = home.join(".claude").join("plugins").join("data");
    if data_dir.exists() {
        if let Ok(entries) = std::fs::read_dir(&data_dir) {
            let prefix = format!("{plugin_id}-");
            for entry in entries.flatten() {
                let name = entry.file_name().to_string_lossy().to_lowercase();
                if name.starts_with(&prefix) || name == plugin_id {
                    return true;
                }
            }
        }
    }

    let plugins_cache = home.join(".claude").join("plugins").join("cache");
    if plugins_cache.exists() {
        if let Ok(entries) = std::fs::read_dir(&plugins_cache) {
            for entry in entries.flatten() {
                let entry_name = entry.file_name().to_string_lossy().to_lowercase();
                if entry_name.contains(plugin_id) {
                    return true;
                }
                let path = entry.path();
                if path.is_dir() {
                    if let Ok(children) = std::fs::read_dir(&path) {
                        for child in children.flatten() {
                            let child_name = child.file_name().to_string_lossy().to_lowercase();
                            if child_name.contains(plugin_id) {
                                return true;
                            }
                        }
                    }
                }
            }
        }
    }

    let skills_dir = home.join(".claude").join("skills");
    if skills_dir.exists() {
        if let Ok(entries) = std::fs::read_dir(&skills_dir) {
            for entry in entries.flatten() {
                let name = entry.file_name().to_string_lossy().to_lowercase();
                if name.contains(plugin_id) && entry.path().join("SKILL.md").exists() {
                    return true;
                }
            }
        }
    }

    false
}

fn remove_path_if_exists(path: &Path, removed: &mut Vec<String>) -> Result<(), String> {
    if !path.exists() {
        return Ok(());
    }

    if path.is_dir() {
        std::fs::remove_dir_all(path)
            .map_err(|e| format!("Failed to remove directory {path:?}: {e}"))?;
    } else {
        std::fs::remove_file(path).map_err(|e| format!("Failed to remove file {path:?}: {e}"))?;
    }

    removed.push(path.display().to_string());
    Ok(())
}

fn remove_matching_skill_dirs(
    skills_dir: &Path,
    skill_id: &str,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    if !skills_dir.is_dir() {
        return Ok(());
    }

    let entries = std::fs::read_dir(skills_dir)
        .map_err(|e| format!("Failed to read skills dir {skills_dir:?}: {e}"))?;

    for entry in entries.flatten() {
        let path = entry.path();
        let name = entry.file_name().to_string_lossy().to_lowercase();
        if path.is_dir() && path.join("SKILL.md").exists() && name.contains(skill_id) {
            remove_path_if_exists(&path, removed)?;
        }
    }

    Ok(())
}

fn claude_plugin_keys(plugin_id: &str) -> Vec<String> {
    match plugin_id {
        "superpowers" => vec![
            "superpowers@claude-plugins-official".to_string(),
            "superpowers@superpowers".to_string(),
            "superpowers@superpowers-dev".to_string(),
        ],
        "caveman" => vec![CAVEMAN_PLUGIN.to_string()],
        "pstack" => vec![PSTACK_PLUGIN.to_string()],
        _ => Vec::new(),
    }
}

fn remove_json_object_keys(
    json_path: &Path,
    object_path: &[&str],
    keys: &[String],
    removed: &mut Vec<String>,
) -> Result<(), String> {
    if !json_path.exists() {
        return Ok(());
    }

    let contents = std::fs::read_to_string(json_path)
        .map_err(|e| format!("Failed to read JSON file {json_path:?}: {e}"))?;
    let mut json: serde_json::Value = serde_json::from_str(&contents)
        .map_err(|e| format!("Failed to parse JSON file {json_path:?}: {e}"))?;

    let mut target = &mut json;
    for segment in object_path {
        let Some(next) = target.get_mut(*segment) else {
            return Ok(());
        };
        target = next;
    }

    let Some(object) = target.as_object_mut() else {
        return Ok(());
    };

    let mut changed = false;
    for key in keys {
        if object.remove(key).is_some() {
            removed.push(format!("{} [{}]", json_path.display(), key));
            changed = true;
        }
    }

    if changed {
        let rendered = serde_json::to_string_pretty(&json)
            .map_err(|e| format!("Failed to render JSON file {json_path:?}: {e}"))?;
        std::fs::write(json_path, format!("{rendered}\n"))
            .map_err(|e| format!("Failed to write JSON file {json_path:?}: {e}"))?;
    }

    Ok(())
}

fn remove_claude_plugin_registration(
    home: &Path,
    plugin_id: &str,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    let keys = claude_plugin_keys(plugin_id);
    if keys.is_empty() {
        return Ok(());
    }

    remove_json_object_keys(
        &home.join(".claude").join("settings.json"),
        &["enabledPlugins"],
        &keys,
        removed,
    )?;
    remove_json_object_keys(
        &home
            .join(".claude")
            .join("plugins")
            .join("installed_plugins.json"),
        &["plugins"],
        &keys,
        removed,
    )?;

    Ok(())
}

fn remove_claude_plugin_markers(
    home: &Path,
    plugin_id: &str,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    for dir in [
        home.join(".claude").join("skills"),
        home.join(".claude").join("plugins").join("data"),
        home.join(".claude").join("plugins").join("cache"),
    ] {
        if !dir.is_dir() {
            continue;
        }

        let entries = std::fs::read_dir(&dir)
            .map_err(|e| format!("Failed to read Claude plugin dir {dir:?}: {e}"))?;
        for entry in entries.flatten() {
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if name.contains(plugin_id) {
                remove_path_if_exists(&entry.path(), removed)?;
            }
        }
    }

    Ok(())
}

fn codex_plugin_key(plugin_id: &str) -> String {
    format!("{plugin_id}@openai-curated")
}

fn codex_plugin_registered(home: &Path, key: &str) -> bool {
    let config_path = home.join(".codex").join("config.toml");
    let Ok(contents) = std::fs::read_to_string(config_path) else {
        return false;
    };
    let Ok(doc) = contents.parse::<toml_edit::DocumentMut>() else {
        return contents.contains(&format!("[plugins.\"{key}\"]"));
    };

    doc.get("plugins")
        .and_then(|plugins| plugins.as_table())
        .and_then(|plugins| plugins.get(key))
        .is_some()
}

fn remove_codex_plugin_registration(
    home: &Path,
    key: &str,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    let config_path = home.join(".codex").join("config.toml");
    if !config_path.exists() {
        return Ok(());
    }

    let contents = std::fs::read_to_string(&config_path)
        .map_err(|e| format!("Failed to read Codex config {config_path:?}: {e}"))?;
    let mut doc = contents
        .parse::<toml_edit::DocumentMut>()
        .map_err(|e| format!("Failed to parse Codex config {config_path:?}: {e}"))?;

    let removed_entry = doc
        .get_mut("plugins")
        .and_then(|plugins| plugins.as_table_mut())
        .and_then(|plugins| plugins.remove(key))
        .is_some();

    if removed_entry {
        std::fs::write(&config_path, doc.to_string())
            .map_err(|e| format!("Failed to write Codex config {config_path:?}: {e}"))?;
        removed.push(format!("{} [{}]", config_path.display(), key));
    }

    Ok(())
}

fn remove_codex_plugin_cache(
    home: &Path,
    plugin_id: &str,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    remove_path_if_exists(
        &home
            .join(".codex")
            .join("plugins")
            .join("cache")
            .join("openai-curated")
            .join(plugin_id),
        removed,
    )?;
    remove_path_if_exists(
        &home
            .join(".codex")
            .join(".tmp")
            .join("plugins")
            .join("plugins")
            .join(plugin_id),
        removed,
    )?;

    Ok(())
}

fn uninstall_caveman_from_home(home: &Path) -> Result<Vec<String>, String> {
    let mut removed = Vec::new();

    remove_claude_plugin_registration(home, "caveman", &mut removed)?;
    remove_claude_plugin_markers(home, "caveman", &mut removed)?;
    remove_matching_skill_dirs(&home.join(".codex").join("skills"), "caveman", &mut removed)?;

    let opencode_dir = opencode_config_dir(home);
    remove_matching_skill_dirs(&opencode_dir.join("skills"), "caveman", &mut removed)?;
    remove_path_if_exists(&opencode_dir.join("plugins").join("caveman"), &mut removed)?;
    remove_path_if_exists(
        &opencode_dir.join("commands").join("caveman.md"),
        &mut removed,
    )?;

    remove_matching_skill_dirs(
        &home.join(".cursor").join("skills-cursor"),
        "caveman",
        &mut removed,
    )?;
    remove_path_if_exists(
        &home.join(".cursor").join("rules").join("caveman.mdc"),
        &mut removed,
    )?;
    // Grok CLI discovers skills from ~/.grok/skills, not Jean's global mirror.
    remove_matching_skill_dirs(&home.join(".grok").join("skills"), "caveman", &mut removed)?;
    // Caveman pack also ships cavecrew as a sibling skill name.
    remove_matching_skill_dirs(&home.join(".grok").join("skills"), "cavecrew", &mut removed)?;
    for backend in [
        "claude",
        "codex",
        "opencode",
        "cursor",
        "pi",
        "commandcode",
        "grok",
    ] {
        remove_matching_skill_dirs(
            &jean_global_backend_skills_dir(home, backend),
            "caveman",
            &mut removed,
        )?;
        remove_matching_skill_dirs(
            &jean_global_backend_skills_dir(home, backend),
            "cavecrew",
            &mut removed,
        )?;
    }

    Ok(removed)
}

fn uninstall_superpowers_from_home(home: &Path) -> Result<Vec<String>, String> {
    let mut removed = Vec::new();

    remove_claude_plugin_registration(home, "superpowers", &mut removed)?;
    remove_claude_plugin_markers(home, "superpowers", &mut removed)?;
    remove_matching_skill_dirs(
        &home.join(".codex").join("skills"),
        "superpowers",
        &mut removed,
    )?;
    remove_codex_plugin_registration(home, &codex_plugin_key("superpowers"), &mut removed)?;
    remove_codex_plugin_cache(home, "superpowers", &mut removed)?;
    remove_matching_skill_dirs(
        &opencode_config_dir(home).join("skills"),
        "superpowers",
        &mut removed,
    )?;
    remove_matching_skill_dirs(
        &home.join(".cursor").join("skills-cursor"),
        "superpowers",
        &mut removed,
    )?;
    // Grok CLI discovers skills from ~/.grok/skills, not Jean's global mirror.
    remove_matching_skill_dirs(
        &home.join(".grok").join("skills"),
        "superpowers",
        &mut removed,
    )?;
    for backend in [
        "claude",
        "codex",
        "opencode",
        "cursor",
        "pi",
        "commandcode",
        "grok",
    ] {
        remove_matching_skill_dirs(
            &jean_global_backend_skills_dir(home, backend),
            "superpowers",
            &mut removed,
        )?;
    }

    Ok(removed)
}

async fn uninstall_caveman(_app: &AppHandle) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let removed = tokio::task::spawn_blocking(move || uninstall_caveman_from_home(&home))
        .await
        .map_err(|e| e.to_string())??;

    if removed.is_empty() {
        Ok("Caveman was not installed".to_string())
    } else {
        Ok(format!(
            "Caveman uninstalled from {} location{}",
            removed.len(),
            if removed.len() == 1 { "" } else { "s" }
        ))
    }
}

async fn uninstall_superpowers(_app: &AppHandle) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let removed = tokio::task::spawn_blocking(move || uninstall_superpowers_from_home(&home))
        .await
        .map_err(|e| e.to_string())??;

    if removed.is_empty() {
        Ok("Superpowers was not installed".to_string())
    } else {
        Ok(format!(
            "Superpowers uninstalled from {} location{}",
            removed.len(),
            if removed.len() == 1 { "" } else { "s" }
        ))
    }
}

fn detected_jean_backends(app: &AppHandle) -> Vec<&'static str> {
    let candidates: Vec<(&'static str, Option<PathBuf>)> = vec![
        ("claude", Some(crate::claude_cli::resolve_cli_binary(app))),
        ("codex", crate::codex_cli::resolve_cli_binary(app).ok()),
        (
            "opencode",
            Some(crate::opencode_cli::resolve_cli_binary(app)),
        ),
        ("cursor", Some(crate::cursor_cli::resolve_cli_binary(app))),
        ("pi", Some(crate::pi_cli::resolve_cli_binary(app))),
        (
            "commandcode",
            Some(crate::commandcode_cli::resolve_cli_binary(app)),
        ),
        ("grok", Some(crate::grok_cli::resolve_cli_binary(app))),
    ];

    candidates
        .into_iter()
        .filter_map(|(backend, path)| path.filter(|p| p.exists()).map(|_| backend))
        .collect()
}

fn installable_jean_backends() -> [(&'static str, &'static str); 7] {
    [
        ("claude", "Claude"),
        ("codex", "Codex"),
        ("opencode", "OpenCode"),
        ("cursor", "Cursor"),
        ("pi", "Pi"),
        ("commandcode", "Command Code"),
        ("grok", "Grok"),
    ]
}

fn status_installed(covered_backends: &[&str], detected_backends: &[&str]) -> bool {
    !detected_backends.is_empty()
        && detected_backends
            .iter()
            .all(|backend| covered_backends.contains(backend))
}

fn caveman_status_installed(covered_backends: &[&str], detected_backends: &[&str]) -> bool {
    status_installed(covered_backends, detected_backends)
}

fn superpowers_status_installed(covered_backends: &[&str], detected_backends: &[&str]) -> bool {
    status_installed(covered_backends, detected_backends)
}

fn opinionated_backend_statuses(home: &Path, plugin_id: &str) -> Vec<BackendPluginStatus> {
    installable_jean_backends()
        .into_iter()
        .map(|(id, label)| {
            let installed = match plugin_id {
                "caveman" => caveman_installed_for_backend(home, id),
                "superpowers" => superpowers_installed_for_backend(home, id),
                "pstack" => pstack_installed_for_backend(home, id),
                "tstack" => tstack_installed_for_backend(home, id),
                "security-audit" => security_audit_installed_for_backend(home, id),
                _ => false,
            };

            BackendPluginStatus {
                id: id.to_string(),
                label: label.to_string(),
                installed,
            }
        })
        .collect()
}

fn pstack_installed_for_backend(home: &Path, backend: &str) -> bool {
    // Claude uses the pstack-claude plugin. Loose poteto-mode skill copies in
    // Claude dirs are the old Cursor-flavored install and do not count.
    if backend == "claude" {
        return plugin_installed_marker(home, "pstack");
    }
    if backend == "codex" && codex_plugin_registered(home, PSTACK_PLUGIN) {
        return true;
    }
    skill_installed_marker(
        &jean_global_backend_skills_dir(home, backend),
        "poteto-mode",
    ) || backend_skills_dir(home, backend)
        .is_some_and(|dir| skill_installed_marker(&dir, "poteto-mode"))
}

fn caveman_installed_for_backend(home: &Path, backend: &str) -> bool {
    let global_installed =
        skill_installed_marker(&jean_global_backend_skills_dir(home, backend), "caveman");
    match backend {
        "claude" => plugin_installed_marker(home, "caveman") || global_installed,
        "codex" => {
            skill_installed_marker(&home.join(".codex").join("skills"), "caveman")
                || global_installed
        }
        "opencode" => {
            let config_dir = opencode_config_dir(home);
            config_dir
                .join("plugins")
                .join("caveman")
                .join("plugin.js")
                .exists()
                || skill_installed_marker(&config_dir.join("skills"), "caveman")
                || config_dir.join("commands").join("caveman.md").exists()
                || global_installed
        }
        "cursor" => {
            skill_installed_marker(&home.join(".cursor").join("skills-cursor"), "caveman")
                || home
                    .join(".cursor")
                    .join("rules")
                    .join("caveman.mdc")
                    .exists()
                || global_installed
        }
        // Grok CLI only auto-discovers ~/.grok/skills (plus compat dirs), not
        // Jean's global mirror. Prefer the native path so status matches CLI access.
        "grok" => {
            skill_installed_marker(&home.join(".grok").join("skills"), "caveman")
                || global_installed
        }
        "pi" | "commandcode" | "kimi" => global_installed,
        _ => false,
    }
}

fn superpowers_installed_for_backend(home: &Path, backend: &str) -> bool {
    let global_installed = skill_installed_marker(
        &jean_global_backend_skills_dir(home, backend),
        "superpowers",
    );
    match backend {
        "claude" => plugin_installed_marker(home, "superpowers") || global_installed,
        "codex" => {
            skill_installed_marker(&home.join(".codex").join("skills"), "superpowers")
                || codex_plugin_registered(home, &codex_plugin_key("superpowers"))
                || home
                    .join(".codex")
                    .join("plugins")
                    .join("cache")
                    .join("openai-curated")
                    .join("superpowers")
                    .exists()
                || global_installed
        }
        "opencode" => {
            skill_installed_marker(&opencode_config_dir(home).join("skills"), "superpowers")
                || global_installed
        }
        "cursor" => {
            skill_installed_marker(&home.join(".cursor").join("skills-cursor"), "superpowers")
                || global_installed
        }
        // Grok CLI only auto-discovers ~/.grok/skills (plus compat dirs), not
        // Jean's global mirror. Prefer the native path so status matches CLI access.
        "grok" => {
            skill_installed_marker(&home.join(".grok").join("skills"), "superpowers")
                || global_installed
        }
        "pi" | "commandcode" | "kimi" => global_installed,
        _ => false,
    }
}

fn jean_global_backend_skills_dir(home: &Path, backend: &str) -> PathBuf {
    home.join(".jean").join("skills").join(backend)
}

/// Native skill directory used by the backend's own CLI (when it differs from
/// Jean's global mirror under `~/.jean/skills/<backend>`).
fn backend_skills_dir(home: &Path, backend: &str) -> Option<PathBuf> {
    match backend {
        "codex" => Some(home.join(".codex").join("skills")),
        "opencode" => Some(opencode_config_dir(home).join("skills")),
        "cursor" => Some(home.join(".cursor").join("skills-cursor")),
        // Grok discovers user skills from ~/.grok/skills — not ~/.jean/skills/grok.
        "grok" => Some(home.join(".grok").join("skills")),
        "pi" | "commandcode" | "kimi" => Some(jean_global_backend_skills_dir(home, backend)),
        _ => None,
    }
}

fn find_superpowers_skills_dir(home: &Path) -> Option<PathBuf> {
    for root in [
        home.join(".claude").join("plugins").join("cache"),
        home.join(".claude").join("plugins").join("data"),
    ] {
        if let Some(found) = find_named_skills_dir(&root, "superpowers", 4) {
            return Some(found);
        }
    }
    None
}

fn find_named_skills_dir(root: &Path, name_hint: &str, max_depth: usize) -> Option<PathBuf> {
    if max_depth == 0 || !root.is_dir() {
        return None;
    }

    let root_name = root
        .file_name()
        .map(|name| name.to_string_lossy().to_lowercase())
        .unwrap_or_default();
    let direct = root.join("skills");
    if root_name.contains(name_hint) && direct.is_dir() && dir_contains_skill(&direct) {
        return Some(direct);
    }

    for entry in std::fs::read_dir(root).ok()?.flatten() {
        let path = entry.path();
        if path.is_dir() {
            if let Some(found) = find_named_skills_dir(&path, name_hint, max_depth - 1) {
                return Some(found);
            }
        }
    }
    None
}

fn dir_contains_skill(dir: &Path) -> bool {
    let Ok(entries) = std::fs::read_dir(dir) else {
        return false;
    };
    entries
        .flatten()
        .any(|entry| entry.path().is_dir() && entry.path().join("SKILL.md").exists())
}

fn copy_superpowers_skills(
    source_skills_dir: &Path,
    target_skills_dir: &Path,
) -> Result<usize, String> {
    std::fs::create_dir_all(target_skills_dir)
        .map_err(|e| format!("Failed to create skills dir {target_skills_dir:?}: {e}"))?;

    let entries = std::fs::read_dir(source_skills_dir)
        .map_err(|e| format!("Failed to read Superpowers skills dir {source_skills_dir:?}: {e}"))?;

    let mut copied = 0;
    for entry in entries.flatten() {
        let source = entry.path();
        if !source.is_dir() || !source.join("SKILL.md").exists() {
            continue;
        }

        let name = entry.file_name().to_string_lossy().to_string();
        if is_blocked_superpowers_skill_dir(&name) {
            continue;
        }
        let target_name = if name.starts_with("superpowers") {
            name
        } else {
            format!("superpowers-{name}")
        };
        if is_blocked_superpowers_skill_dir(&target_name) {
            continue;
        }
        let target = target_skills_dir.join(target_name);
        copy_dir_replace(&source, &target)?;
        copied += 1;
    }

    Ok(copied)
}

fn copy_pstack_skills(source_skills_dir: &Path, target_skills_dir: &Path) -> Result<usize, String> {
    std::fs::create_dir_all(target_skills_dir)
        .map_err(|e| format!("Failed to create skills dir {target_skills_dir:?}: {e}"))?;

    let entries = std::fs::read_dir(source_skills_dir)
        .map_err(|e| format!("Failed to read pstack skills dir {source_skills_dir:?}: {e}"))?;
    let mut copied = 0;
    for entry in entries.flatten() {
        let source = entry.path();
        if entry.file_name() == "setup-pstack"
            || !source.is_dir()
            || !source.join("SKILL.md").exists()
        {
            continue;
        }
        let target = target_skills_dir.join(entry.file_name());
        copy_dir_replace(&source, &target)?;
        copied += 1;
    }
    Ok(copied)
}

fn pstack_skill_names(source_skills_dir: &Path) -> Result<Vec<String>, String> {
    let entries = std::fs::read_dir(source_skills_dir)
        .map_err(|e| format!("Failed to read pstack skills dir {source_skills_dir:?}: {e}"))?;
    let mut names = entries
        .flatten()
        .filter(|entry| {
            entry.file_name() != "setup-pstack"
                && entry.path().is_dir()
                && entry.path().join("SKILL.md").exists()
        })
        .map(|entry| entry.file_name().to_string_lossy().to_string())
        .collect::<Vec<_>>();
    names.sort();
    Ok(names)
}

fn pstack_manifest_path(home: &Path) -> PathBuf {
    home.join(".jean")
        .join("opinionated")
        .join("pstack-skills.txt")
}

fn clone_pstack_skills_dir() -> Result<PathBuf, String> {
    let temp = std::env::temp_dir().join(format!("jean-pstack-{}", uuid::Uuid::new_v4()));
    let repo = temp.join("pstack-claude");
    std::fs::create_dir_all(&temp)
        .map_err(|e| format!("Failed to create pstack temp dir {temp:?}: {e}"))?;
    let output = silent_command("git")
        .args([
            "clone",
            "--depth",
            "1",
            "--filter=blob:none",
            "--sparse",
            PSTACK_REPO_URL,
            repo.to_string_lossy().as_ref(),
        ])
        .output()
        .map_err(|e| format!("Failed to run git clone for pstack: {e}"))?;
    if !output.status.success() {
        return Err(command_failure_message("Failed to clone pstack", &output));
    }
    let sparse = silent_command("git")
        .args(["sparse-checkout", "set", "plugins/pstack/skills"])
        .current_dir(&repo)
        .output()
        .map_err(|e| format!("Failed to configure the pstack sparse checkout: {e}"))?;
    if !sparse.status.success() {
        return Err(command_failure_message(
            "Failed to fetch the pstack directory",
            &sparse,
        ));
    }
    let skills = repo.join("plugins").join("pstack").join("skills");
    if !dir_contains_skill(&skills) {
        return Err("pstack did not contain installable skills".to_string());
    }
    Ok(skills)
}

fn copy_dir_replace(source: &Path, target: &Path) -> Result<(), String> {
    if target.exists() {
        std::fs::remove_dir_all(target)
            .map_err(|e| format!("Failed to remove existing dir {target:?}: {e}"))?;
    }
    copy_dir_recursive(source, target)
}

fn copy_dir_recursive(source: &Path, target: &Path) -> Result<(), String> {
    std::fs::create_dir_all(target).map_err(|e| format!("Failed to create dir {target:?}: {e}"))?;

    let entries =
        std::fs::read_dir(source).map_err(|e| format!("Failed to read dir {source:?}: {e}"))?;
    for entry in entries.flatten() {
        let source_path = entry.path();
        let target_path = target.join(entry.file_name());
        if source_path.is_dir() {
            copy_dir_recursive(&source_path, &target_path)?;
        } else {
            std::fs::copy(&source_path, &target_path)
                .map_err(|e| format!("Failed to copy {source_path:?} to {target_path:?}: {e}"))?;
        }
    }
    Ok(())
}

fn find_caveman_skill_dir(home: &Path) -> Option<PathBuf> {
    for skills_dir in [
        home.join(".claude").join("skills"),
        home.join(".codex").join("skills"),
        opencode_config_dir(home).join("skills"),
        home.join(".cursor").join("skills-cursor"),
        home.join(".grok").join("skills"),
        jean_global_backend_skills_dir(home, "pi"),
        jean_global_backend_skills_dir(home, "commandcode"),
        jean_global_backend_skills_dir(home, "grok"),
    ] {
        let Ok(entries) = std::fs::read_dir(skills_dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if path.is_dir() && path.join("SKILL.md").exists() && name.contains("caveman") {
                return Some(path);
            }
        }
    }

    None
}

/// Collect the caveman pack: the primary skill dir plus sibling skills
/// (`caveman-*`, `cavecrew`) from the same parent skills directory.
fn caveman_skill_sources(source: &Path) -> Vec<PathBuf> {
    let mut sources = Vec::new();
    if source.is_dir() && source.join("SKILL.md").exists() {
        sources.push(source.to_path_buf());
    }

    let Some(parent) = source.parent() else {
        return sources;
    };
    let Ok(entries) = std::fs::read_dir(parent) else {
        return sources;
    };

    for entry in entries.flatten() {
        let path = entry.path();
        if sources.iter().any(|existing| existing == &path) {
            continue;
        }
        let name = entry.file_name().to_string_lossy().to_lowercase();
        let is_related = name.contains("caveman") || name == "cavecrew";
        if path.is_dir() && path.join("SKILL.md").exists() && is_related {
            sources.push(path);
        }
    }

    sources
}

fn mirror_caveman_to_jean_global_backends(
    home: &Path,
    backends: &[&'static str],
) -> Result<usize, String> {
    let Some(source) = find_caveman_skill_dir(home) else {
        return Err("No installed Caveman skill directory found to mirror globally".to_string());
    };

    mirror_caveman_source_to_jean_global_backends(&source, home, backends)
}

fn mirror_caveman_source_to_jean_global_backends(
    source: &Path,
    home: &Path,
    backends: &[&'static str],
) -> Result<usize, String> {
    let skill_sources = caveman_skill_sources(source);
    if skill_sources.is_empty() {
        return Err(format!(
            "No Caveman skill files found under {}",
            source.display()
        ));
    }

    let mut copied = 0;
    for backend in backends {
        let jean_dir = jean_global_backend_skills_dir(home, backend);
        for skill_source in &skill_sources {
            let name = skill_source
                .file_name()
                .map(|n| n.to_string_lossy().to_string())
                .unwrap_or_else(|| "caveman".to_string());
            let target = jean_dir.join(&name);
            copy_dir_replace(skill_source, &target)?;
            copied += 1;
        }

        // Also install into the backend CLI's native skills dir when it differs
        // from Jean's global mirror (e.g. Grok → ~/.grok/skills).
        if let Some(native_dir) = backend_skills_dir(home, backend) {
            if native_dir != jean_dir {
                for skill_source in &skill_sources {
                    let name = skill_source
                        .file_name()
                        .map(|n| n.to_string_lossy().to_string())
                        .unwrap_or_else(|| "caveman".to_string());
                    let target = native_dir.join(&name);
                    copy_dir_replace(skill_source, &target)?;
                    copied += 1;
                }
            }
        }
    }

    Ok(copied)
}

fn clone_superpowers_skills_dir() -> Result<PathBuf, String> {
    let temp = std::env::temp_dir().join(format!("jean-superpowers-{}", uuid::Uuid::new_v4()));
    std::fs::create_dir_all(&temp)
        .map_err(|e| format!("Failed to create temp dir {temp:?}: {e}"))?;
    let repo_dir = temp.join("superpowers");
    let git_result = silent_command("git")
        .args([
            "clone",
            "--depth",
            "1",
            SUPERPOWERS_REPO_URL,
            repo_dir.to_string_lossy().as_ref(),
        ])
        .output();

    let git_error = match git_result {
        Ok(output) if output.status.success() => {
            let skills_dir = repo_dir.join("skills");
            if skills_dir.is_dir() {
                return Ok(skills_dir);
            }
            Some("Superpowers repository did not contain a skills directory".to_string())
        }
        Ok(output) => {
            let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
            let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
            let detail = if stderr.is_empty() { stdout } else { stderr };
            Some(format!("Failed to clone Superpowers: {detail}"))
        }
        Err(e) => Some(format!("Failed to run git clone: {e}")),
    };

    match download_superpowers_skills_dir(&temp) {
        Ok(skills_dir) => Ok(skills_dir),
        Err(download_error) => Err(format!(
            "{}; archive fallback failed: {download_error}",
            git_error.unwrap_or_else(|| "Git clone failed".to_string())
        )),
    }
}

fn download_superpowers_skills_dir(temp: &Path) -> Result<PathBuf, String> {
    use std::time::Duration;

    let response = reqwest::blocking::Client::builder()
        .user_agent("jean-superpowers-installer")
        .timeout(Duration::from_secs(60))
        .connect_timeout(Duration::from_secs(10))
        .build()
        .map_err(|e| format!("Failed to build HTTP client: {e}"))?
        .get(SUPERPOWERS_ARCHIVE_URL)
        .send()
        .map_err(|e| format!("Failed to download Superpowers archive: {e}"))?;

    if !response.status().is_success() {
        return Err(format!(
            "Failed to download Superpowers archive: HTTP {}",
            response.status()
        ));
    }

    let bytes = response
        .bytes()
        .map_err(|e| format!("Failed to read Superpowers archive: {e}"))?;

    extract_superpowers_archive(&bytes, temp)
}

fn extract_superpowers_archive(archive_content: &[u8], temp: &Path) -> Result<PathBuf, String> {
    use std::io::Cursor;

    let extract_root = temp.join("superpowers-archive");
    let skills_dir = extract_root.join("skills");
    std::fs::create_dir_all(&skills_dir)
        .map_err(|e| format!("Failed to create Superpowers skills dir {skills_dir:?}: {e}"))?;

    let cursor = Cursor::new(archive_content);
    let mut archive =
        zip::ZipArchive::new(cursor).map_err(|e| format!("Failed to open archive: {e}"))?;

    for i in 0..archive.len() {
        let mut file = archive
            .by_index(i)
            .map_err(|e| format!("Failed to read archive entry: {e}"))?;
        let Some(path) = file.enclosed_name() else {
            continue;
        };

        let mut relative = PathBuf::new();
        let mut under_skills = false;
        for part in path.iter() {
            if under_skills {
                relative.push(part);
            } else if part == std::ffi::OsStr::new("skills") {
                under_skills = true;
            }
        }

        if !under_skills || relative.as_os_str().is_empty() {
            continue;
        }

        let target = skills_dir.join(relative);
        if file.is_dir() {
            std::fs::create_dir_all(&target)
                .map_err(|e| format!("Failed to create archive dir {target:?}: {e}"))?;
        } else {
            if let Some(parent) = target.parent() {
                std::fs::create_dir_all(parent)
                    .map_err(|e| format!("Failed to create archive dir {parent:?}: {e}"))?;
            }
            let mut output = std::fs::File::create(&target)
                .map_err(|e| format!("Failed to create archive file {target:?}: {e}"))?;
            std::io::copy(&mut file, &mut output)
                .map_err(|e| format!("Failed to write archive file {target:?}: {e}"))?;
        }
    }

    if !dir_contains_skill(&skills_dir) {
        return Err("Superpowers archive did not contain skills".to_string());
    }
    Ok(skills_dir)
}

fn opencode_config_dir(home: &Path) -> PathBuf {
    if let Ok(xdg_config_home) = std::env::var("XDG_CONFIG_HOME") {
        return PathBuf::from(xdg_config_home).join("opencode");
    }

    #[cfg(windows)]
    {
        if let Ok(app_data) = std::env::var("APPDATA") {
            return PathBuf::from(app_data).join("opencode");
        }
        home.join("AppData").join("Roaming").join("opencode")
    }

    #[cfg(not(windows))]
    {
        home.join(".config").join("opencode")
    }
}

fn skill_installed_marker(skills_dir: &Path, skill_id: &str) -> bool {
    let direct = skills_dir.join(skill_id).join("SKILL.md");
    if direct.exists() {
        return true;
    }

    let Ok(entries) = std::fs::read_dir(skills_dir) else {
        return false;
    };

    entries.flatten().any(|entry| {
        let name = entry.file_name().to_string_lossy().to_lowercase();
        name.contains(skill_id) && entry.path().join("SKILL.md").exists()
    })
}

fn remove_superpowers_git_worktree_skill(
    home: &Path,
    removed: &mut Vec<String>,
) -> Result<(), String> {
    let blocked_names = [
        SUPERPOWERS_GIT_WORKTREE_SKILL.to_string(),
        format!("superpowers-{SUPERPOWERS_GIT_WORKTREE_SKILL}"),
    ];

    for skills_dir in [
        home.join(".claude").join("skills"),
        home.join(".codex").join("skills"),
        opencode_config_dir(home).join("skills"),
        home.join(".cursor").join("skills-cursor"),
        home.join(".grok").join("skills"),
        jean_global_backend_skills_dir(home, "claude"),
        jean_global_backend_skills_dir(home, "codex"),
        jean_global_backend_skills_dir(home, "opencode"),
        jean_global_backend_skills_dir(home, "cursor"),
        jean_global_backend_skills_dir(home, "pi"),
        jean_global_backend_skills_dir(home, "commandcode"),
        jean_global_backend_skills_dir(home, "grok"),
    ] {
        for name in &blocked_names {
            remove_path_if_exists(&skills_dir.join(name), removed)?;
        }
    }

    for root in [
        home.join(".claude").join("plugins").join("cache"),
        home.join(".claude").join("plugins").join("data"),
        home.join(".codex")
            .join("plugins")
            .join("cache")
            .join("openai-curated")
            .join("superpowers"),
        home.join(".codex")
            .join(".tmp")
            .join("plugins")
            .join("plugins")
            .join("superpowers"),
    ] {
        remove_named_skill_dirs_under(&root, &blocked_names, removed)?;
    }

    Ok(())
}

pub fn cleanup_disallowed_opinionated_skills_on_startup() -> Result<usize, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    cleanup_disallowed_opinionated_skills_in_home(&home)
}

fn cleanup_disallowed_opinionated_skills_in_home(home: &Path) -> Result<usize, String> {
    let mut removed = Vec::new();
    remove_superpowers_git_worktree_skill(home, &mut removed)?;
    Ok(removed.len())
}

/// Heal backends whose CLI skill roots differ from Jean's global mirror
/// (notably Grok → `~/.grok/skills`). Copies any skill dirs present under
/// `~/.jean/skills/<backend>` that are missing from the native root.
pub fn sync_native_backend_skills_on_startup() -> Result<usize, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    sync_native_backend_skills_in_home(&home)
}

fn sync_native_backend_skills_in_home(home: &Path) -> Result<usize, String> {
    let mut synced = 0;

    for (backend, _) in installable_jean_backends() {
        let jean_dir = jean_global_backend_skills_dir(home, backend);
        let Some(native_dir) = backend_skills_dir(home, backend) else {
            continue;
        };
        if native_dir == jean_dir || !jean_dir.is_dir() {
            continue;
        }

        let entries = match std::fs::read_dir(&jean_dir) {
            Ok(entries) => entries,
            Err(_) => continue,
        };

        for entry in entries.flatten() {
            let source = entry.path();
            if !source.is_dir() || !source.join("SKILL.md").exists() {
                continue;
            }

            let name = entry.file_name();
            let target = native_dir.join(&name);
            // Only heal missing skills so we do not overwrite user edits in the
            // native dir on every launch.
            if target.join("SKILL.md").exists() {
                continue;
            }

            copy_dir_replace(&source, &target)?;
            synced += 1;
        }
    }

    Ok(synced)
}

fn remove_named_skill_dirs_under(
    root: &Path,
    blocked_names: &[String],
    removed: &mut Vec<String>,
) -> Result<(), String> {
    if !root.is_dir() {
        return Ok(());
    }

    let entries =
        std::fs::read_dir(root).map_err(|e| format!("Failed to read directory {root:?}: {e}"))?;
    for entry in entries.flatten() {
        let path = entry.path();
        if !path.is_dir() {
            continue;
        }

        let name = entry.file_name().to_string_lossy().to_string();
        if blocked_names.iter().any(|blocked| blocked == &name) && path.join("SKILL.md").exists() {
            remove_path_if_exists(&path, removed)?;
            continue;
        }

        remove_named_skill_dirs_under(&path, blocked_names, removed)?;
    }

    Ok(())
}

async fn install_superpowers(app: &AppHandle) -> Result<String, String> {
    let detected_backends = detected_jean_backends(app);
    let backends = installable_jean_backends()
        .iter()
        .map(|(id, _)| *id)
        .collect::<Vec<_>>();

    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let mut installed = Vec::new();
    let mut warnings = Vec::new();

    if detected_backends.contains(&"claude")
        && install_marketplace_plugin(
            crate::claude_cli::resolve_cli_binary(app),
            &CLAUDE_PLUGIN_CLI,
            "obra/superpowers",
            "claude-plugins-official",
            superpowers_claude_plugin_target(),
            &mut warnings,
        )
        .await?
    {
        installed.push("claude");
    }

    let source_from_claude = home.clone();
    let source_skills_dir =
        tokio::task::spawn_blocking(move || find_superpowers_skills_dir(&source_from_claude))
            .await
            .map_err(|e| e.to_string())?;

    let mut cloned_repo_root: Option<PathBuf> = None;
    let source_skills_dir = match source_skills_dir {
        Some(path) => path,
        None => {
            let skills_dir = tokio::task::spawn_blocking(clone_superpowers_skills_dir)
                .await
                .map_err(|e| e.to_string())??;
            cloned_repo_root = skills_dir
                .parent()
                .and_then(|repo| repo.parent())
                .map(Path::to_path_buf);
            skills_dir
        }
    };

    for backend in &backends {
        if *backend == "claude" {
            continue;
        }

        let Some(target_dir) = backend_skills_dir(&home, backend) else {
            continue;
        };
        let source = source_skills_dir.clone();
        let result =
            tokio::task::spawn_blocking(move || copy_superpowers_skills(&source, &target_dir))
                .await
                .map_err(|e| e.to_string())?;

        match result {
            Ok(count) if count > 0 => installed.push(*backend),
            Ok(_) => warnings.push(format!(
                "No Superpowers skills found to install for {backend}"
            )),
            Err(e) => warnings.push(format!("Failed to install Superpowers for {backend}: {e}")),
        }
    }

    for backend in &backends {
        let target_dir = jean_global_backend_skills_dir(&home, backend);
        let source = source_skills_dir.clone();
        let backend_name = *backend;
        let result =
            tokio::task::spawn_blocking(move || copy_superpowers_skills(&source, &target_dir))
                .await
                .map_err(|e| e.to_string())?;

        match result {
            Ok(count) if count > 0 && !installed.contains(&backend_name) => {
                installed.push(backend_name)
            }
            Ok(_) => {}
            Err(e) => warnings.push(format!(
                "Failed to install global Superpowers skills for {backend_name}: {e}"
            )),
        }
    }

    if let Some(path) = cloned_repo_root {
        let _ = std::fs::remove_dir_all(path);
    }

    let home_for_cleanup = home.clone();
    let cleanup_result = tokio::task::spawn_blocking(move || {
        let mut removed = Vec::new();
        remove_superpowers_git_worktree_skill(&home_for_cleanup, &mut removed)?;
        Ok::<usize, String>(removed.len())
    })
    .await
    .map_err(|e| e.to_string())?;

    if let Err(e) = cleanup_result {
        warnings.push(format!(
            "Failed to remove Superpowers git worktree skill: {e}"
        ));
    }

    if installed.is_empty() {
        let detail = if warnings.is_empty() {
            "No backend-specific installer succeeded".to_string()
        } else {
            warnings.join("; ")
        };
        return Err(format!("Failed to install Superpowers: {detail}"));
    }

    let mut message = format!(
        "Superpowers installed for Jean backends: {}",
        installed.join(", ")
    );
    if !warnings.is_empty() {
        message.push_str(&format!(". Warnings: {}", warnings.join("; ")));
    }

    Ok(message)
}

/// Plugin subcommands differ per CLI.
struct PluginCli {
    label: &'static str,
    install_verb: &'static str,
    /// Refreshes a cached marketplace snapshot so a new release is visible.
    marketplace_refresh_verb: &'static str,
    /// Moves an installed plugin to the newest release; `install` alone keeps
    /// the installed version.
    update_verb: Option<&'static str>,
}

const CLAUDE_PLUGIN_CLI: PluginCli = PluginCli {
    label: "Claude",
    install_verb: "install",
    marketplace_refresh_verb: "update",
    update_verb: Some("update"),
};

// `codex plugin add` installs the newest release of the refreshed snapshot.
const CODEX_PLUGIN_CLI: PluginCli = PluginCli {
    label: "Codex",
    install_verb: "add",
    marketplace_refresh_verb: "upgrade",
    update_verb: None,
};

async fn run_plugin_cli(
    binary_path: &Path,
    args: Vec<&'static str>,
) -> Result<std::io::Result<std::process::Output>, String> {
    let binary_path = binary_path.to_path_buf();
    tokio::task::spawn_blocking(move || silent_command(&binary_path).args(args).output())
        .await
        .map_err(|e| e.to_string())
}

/// Refreshes the marketplace snapshot, then updates the installed plugin.
/// Best effort: a failure only leaves the installed version in place.
async fn update_marketplace_plugin(
    binary_path: &Path,
    cli: &PluginCli,
    marketplace_name: &'static str,
    plugin: &'static str,
) -> Result<(), String> {
    let _ = run_plugin_cli(
        binary_path,
        vec![
            "plugin",
            "marketplace",
            cli.marketplace_refresh_verb,
            marketplace_name,
        ],
    )
    .await?;
    if let Some(update_verb) = cli.update_verb {
        let _ = run_plugin_cli(binary_path, vec!["plugin", update_verb, plugin]).await?;
    }
    Ok(())
}

/// Adds the marketplace, refreshes it, installs the plugin, and updates it
/// when it was already installed.
async fn install_marketplace_plugin(
    binary_path: PathBuf,
    cli: &PluginCli,
    marketplace: &'static str,
    marketplace_name: &'static str,
    plugin: &'static str,
    warnings: &mut Vec<String>,
) -> Result<bool, String> {
    let label = cli.label;
    let add_result = run_plugin_cli(
        &binary_path,
        vec!["plugin", "marketplace", "add", marketplace],
    )
    .await?;

    match add_result {
        Ok(output) if !output.status.success() => {
            let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
            warnings.push(format!("{label} marketplace add failed: {stderr}"));
        }
        Err(e) => warnings.push(format!("Failed to run {label} CLI marketplace add: {e}")),
        _ => {}
    }

    // `marketplace add` keeps an existing snapshot, so refresh it first.
    let _ = run_plugin_cli(
        &binary_path,
        vec![
            "plugin",
            "marketplace",
            cli.marketplace_refresh_verb,
            marketplace_name,
        ],
    )
    .await?;

    let install_result =
        run_plugin_cli(&binary_path, vec!["plugin", cli.install_verb, plugin]).await?;

    match install_result {
        Ok(output) if output.status.success() => {
            if let Some(update_verb) = cli.update_verb {
                let _ = run_plugin_cli(&binary_path, vec!["plugin", update_verb, plugin]).await?;
            }
            Ok(true)
        }
        Ok(output) => {
            let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
            warnings.push(format!("{label} plugin install failed: {stderr}"));
            Ok(false)
        }
        Err(e) => {
            warnings.push(format!("Failed to run {label} CLI plugin install: {e}"));
            Ok(false)
        }
    }
}

async fn install_pstack(app: &AppHandle) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let latest_version = fetch_latest_plugin_version("pstack").await;
    let skills_dir = tokio::task::spawn_blocking(clone_pstack_skills_dir)
        .await
        .map_err(|e| e.to_string())??;
    let temp_root = skills_dir
        .ancestors()
        .nth(4)
        .map(Path::to_path_buf)
        .ok_or("Cannot determine the pstack temporary directory")?;
    let names = pstack_skill_names(&skills_dir)?;
    let mut installed = Vec::new();
    let mut warnings = Vec::new();

    // Drop skills from an earlier install first: older installs copied the
    // Cursor-flavored pack into Claude dirs, and the port may drop skills.
    remove_pstack_skill_copies(&home, &pstack_manifest_skill_names(&home))?;

    // Claude and Codex get the native plugin (skills, agents, routing hook).
    // Codex falls back to a skills-only copy below if its plugin install fails;
    // a successful plugin must not also get copies, or Codex lists each skill twice.
    let detected = detected_jean_backends(app);
    let mut native_plugin_backends = Vec::new();
    if detected.contains(&"claude")
        && install_marketplace_plugin(
            crate::claude_cli::resolve_cli_binary(app),
            &CLAUDE_PLUGIN_CLI,
            PSTACK_MARKETPLACE,
            PSTACK_MARKETPLACE_NAME,
            PSTACK_PLUGIN,
            &mut warnings,
        )
        .await?
    {
        installed.push("Claude");
        native_plugin_backends.push("claude");
    }
    if let (true, Ok(codex)) = (
        detected.contains(&"codex"),
        crate::codex_cli::resolve_cli_binary(app),
    ) {
        if install_marketplace_plugin(
            codex,
            &CODEX_PLUGIN_CLI,
            PSTACK_MARKETPLACE,
            PSTACK_MARKETPLACE_NAME,
            PSTACK_PLUGIN,
            &mut warnings,
        )
        .await?
        {
            installed.push("Codex");
            native_plugin_backends.push("codex");
        }
    }

    for (backend, label) in installable_jean_backends() {
        if backend == "claude" || native_plugin_backends.contains(&backend) {
            continue;
        }
        let mut targets = vec![jean_global_backend_skills_dir(&home, backend)];
        if let Some(native) =
            backend_skills_dir(&home, backend).filter(|path| !targets.contains(path))
        {
            targets.push(native);
        }

        let mut backend_ok = true;
        for target in targets {
            if let Err(error) = copy_pstack_skills(&skills_dir, &target) {
                backend_ok = false;
                warnings.push(format!("Failed to install pstack for {label}: {error}"));
            }
        }
        if backend_ok {
            installed.push(label);
        }
    }

    if let Some(parent) = pstack_manifest_path(&home).parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("Failed to create pstack manifest dir {parent:?}: {e}"))?;
    }
    std::fs::write(pstack_manifest_path(&home), names.join("\n"))
        .map_err(|e| format!("Failed to write the pstack install manifest: {e}"))?;
    let _ = std::fs::remove_dir_all(temp_root);

    if installed.is_empty() {
        return Err(format!("Failed to install pstack: {}", warnings.join("; ")));
    }
    write_plugin_version_marker(&home, "pstack", latest_version.as_deref());
    let mut message = format!(
        "pstack installed for Jean backends: {}",
        installed.join(", ")
    );
    if !warnings.is_empty() {
        message.push_str(&format!(". Warnings: {}", warnings.join("; ")));
    }
    Ok(message)
}

fn pstack_manifest_skill_names(home: &Path) -> Vec<String> {
    std::fs::read_to_string(pstack_manifest_path(home))
        .unwrap_or_default()
        .lines()
        .filter(|name| !name.is_empty())
        .map(str::to_string)
        .collect()
}

/// Removes Jean's copied pstack skills from every backend dir, Claude included.
fn remove_pstack_skill_copies(home: &Path, names: &[String]) -> Result<Vec<String>, String> {
    let mut removed = Vec::new();
    for (backend, _) in installable_jean_backends() {
        let mut roots = vec![jean_global_backend_skills_dir(home, backend)];
        let native = if backend == "claude" {
            Some(home.join(".claude").join("skills"))
        } else {
            backend_skills_dir(home, backend)
        };
        if let Some(native) = native.filter(|path| !roots.contains(path)) {
            roots.push(native);
        }
        for root in roots {
            for name in names {
                remove_path_if_exists(&root.join(name), &mut removed)?;
            }
        }
    }
    Ok(removed)
}

fn uninstall_pstack_from_home(home: &Path) -> Result<Vec<String>, String> {
    let mut names = pstack_manifest_skill_names(home);
    if !names.iter().any(|name| name == "poteto-mode") {
        names.push("poteto-mode".to_string());
    }

    let mut removed = remove_pstack_skill_copies(home, &names)?;
    remove_claude_plugin_registration(home, "pstack", &mut removed)?;
    remove_claude_plugin_markers(home, "pstack", &mut removed)?;
    // Fallback for when `codex plugin remove` could not run.
    remove_codex_plugin_registration(home, PSTACK_PLUGIN, &mut removed)?;
    remove_path_if_exists(
        &home
            .join(".codex")
            .join("plugins")
            .join("cache")
            .join("pstack-claude")
            .join("pstack"),
        &mut removed,
    )?;
    remove_path_if_exists(&pstack_manifest_path(home), &mut removed)?;
    Ok(removed)
}

async fn uninstall_pstack(app: &AppHandle) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let mut removed = Vec::new();
    if codex_plugin_registered(&home, PSTACK_PLUGIN) {
        if let Ok(codex) = crate::codex_cli::resolve_cli_binary(app) {
            let output = tokio::task::spawn_blocking(move || {
                silent_command(&codex)
                    .args(["plugin", "remove", PSTACK_PLUGIN])
                    .output()
            })
            .await
            .map_err(|e| e.to_string())?;
            if output.is_ok_and(|output| output.status.success()) {
                removed.push(format!("Codex plugin {PSTACK_PLUGIN}"));
            }
        }
    }
    removed.extend(
        tokio::task::spawn_blocking(move || uninstall_pstack_from_home(&home))
            .await
            .map_err(|e| e.to_string())??,
    );
    if removed.is_empty() {
        Ok("pstack was not installed".to_string())
    } else {
        Ok(format!(
            "pstack uninstalled from {} locations",
            removed.len()
        ))
    }
}

fn skill_named_installed(skills_dir: &Path, skill_name: &str) -> bool {
    skills_dir.join(skill_name).join("SKILL.md").exists()
}

/// A skill pack that Jean copies as-is from `skills/` in an upstream git repo.
/// Claude Code reads `~/.claude/skills`. Other backends use their native skill
/// dir plus the Jean-global mirror.
#[derive(Clone, Copy)]
struct CopiedSkillPack {
    id: &'static str,
    repo_url: &'static str,
    marker_skill: &'static str,
    known_skills: &'static [&'static str],
}

const TSTACK_PACK: CopiedSkillPack = CopiedSkillPack {
    id: "tstack",
    repo_url: TSTACK_REPO_URL,
    marker_skill: TSTACK_MARKER_SKILL,
    known_skills: TSTACK_KNOWN_SKILLS,
};

const SECURITY_AUDIT_PACK: CopiedSkillPack = CopiedSkillPack {
    id: "security-audit",
    repo_url: SECURITY_AUDIT_REPO_URL,
    marker_skill: SECURITY_AUDIT_MARKER_SKILL,
    known_skills: SECURITY_AUDIT_KNOWN_SKILLS,
};

/// Jean-global skills dir, plus the CLI's native skills dir when it differs.
/// Claude is not in `backend_skills_dir` (other packs use the marketplace).
fn copied_skill_install_roots(home: &Path, backend: &str) -> Vec<PathBuf> {
    let mut roots = vec![jean_global_backend_skills_dir(home, backend)];
    if let Some(native) = backend_skills_dir(home, backend).filter(|path| !roots.contains(path)) {
        roots.push(native);
    }
    if backend == "claude" {
        let claude_skills = home.join(".claude").join("skills");
        if !roots.contains(&claude_skills) {
            roots.push(claude_skills);
        }
    }
    roots
}

fn tstack_install_roots(home: &Path, backend: &str) -> Vec<PathBuf> {
    copied_skill_install_roots(home, backend)
}

fn copied_skill_manifest_path(home: &Path, pack: &CopiedSkillPack) -> PathBuf {
    home.join(".jean")
        .join("opinionated")
        .join(format!("{}-skills.txt", pack.id))
}

fn tstack_manifest_path(home: &Path) -> PathBuf {
    copied_skill_manifest_path(home, &TSTACK_PACK)
}

fn copied_skill_manifest_names(home: &Path, pack: &CopiedSkillPack) -> Vec<String> {
    std::fs::read_to_string(copied_skill_manifest_path(home, pack))
        .unwrap_or_default()
        .lines()
        .filter(|name| !name.is_empty())
        .map(str::to_string)
        .collect()
}

fn copied_skill_status_markers(home: &Path, pack: &CopiedSkillPack) -> Vec<String> {
    let names = copied_skill_manifest_names(home, pack);
    if names.is_empty() {
        vec![pack.marker_skill.to_string()]
    } else {
        names
    }
}

fn copied_skill_installed_for_backend(home: &Path, pack: &CopiedSkillPack, backend: &str) -> bool {
    let markers = copied_skill_status_markers(home, pack);
    copied_skill_install_roots(home, backend)
        .iter()
        .any(|root| markers.iter().any(|name| skill_named_installed(root, name)))
}

fn tstack_installed_for_backend(home: &Path, backend: &str) -> bool {
    copied_skill_installed_for_backend(home, &TSTACK_PACK, backend)
}

fn security_audit_installed_for_backend(home: &Path, backend: &str) -> bool {
    copied_skill_installed_for_backend(home, &SECURITY_AUDIT_PACK, backend)
}

fn copied_skill_uninstall_names(home: &Path, pack: &CopiedSkillPack) -> Vec<String> {
    let names = copied_skill_manifest_names(home, pack);
    if names.is_empty() {
        pack.known_skills
            .iter()
            .map(|name| name.to_string())
            .collect()
    } else {
        names
    }
}

fn copy_skill_dirs(source_skills_dir: &Path, target_skills_dir: &Path) -> Result<usize, String> {
    std::fs::create_dir_all(target_skills_dir)
        .map_err(|e| format!("Failed to create skills dir {target_skills_dir:?}: {e}"))?;

    let entries = std::fs::read_dir(source_skills_dir)
        .map_err(|e| format!("Failed to read skills dir {source_skills_dir:?}: {e}"))?;
    let mut copied = 0;
    for entry in entries.flatten() {
        let source = entry.path();
        if !source.is_dir() || !source.join("SKILL.md").exists() {
            continue;
        }
        let target = target_skills_dir.join(entry.file_name());
        copy_dir_replace(&source, &target)?;
        copied += 1;
    }
    Ok(copied)
}

fn copy_tstack_skills(source_skills_dir: &Path, target_skills_dir: &Path) -> Result<usize, String> {
    copy_skill_dirs(source_skills_dir, target_skills_dir)
}

fn skill_dir_names(source_skills_dir: &Path) -> Result<Vec<String>, String> {
    let entries = std::fs::read_dir(source_skills_dir)
        .map_err(|e| format!("Failed to read skills dir {source_skills_dir:?}: {e}"))?;
    let mut names = entries
        .flatten()
        .filter(|entry| entry.path().is_dir() && entry.path().join("SKILL.md").exists())
        .map(|entry| entry.file_name().to_string_lossy().to_string())
        .collect::<Vec<_>>();
    names.sort();
    Ok(names)
}

fn clone_copied_skill_pack(pack: &CopiedSkillPack) -> Result<PathBuf, String> {
    let temp = std::env::temp_dir().join(format!("jean-{}-{}", pack.id, uuid::Uuid::new_v4()));
    let repo = temp.join(pack.id);
    if let Err(error) = std::fs::create_dir_all(&temp) {
        return Err(format!(
            "Failed to create {} temp dir {temp:?}: {error}",
            pack.id
        ));
    }
    let output = silent_command("git")
        .args([
            "clone",
            "--depth",
            "1",
            pack.repo_url,
            repo.to_string_lossy().as_ref(),
        ])
        .output();
    let skills = repo.join("skills");
    let result = match output {
        Ok(output) if output.status.success() && dir_contains_skill(&skills) => Ok(skills),
        Ok(output) if output.status.success() => {
            Err(format!("{} did not contain installable skills", pack.id))
        }
        Ok(output) => Err(command_failure_message(
            &format!("Failed to clone {}", pack.id),
            &output,
        )),
        Err(error) => Err(format!("Failed to run git clone for {}: {error}", pack.id)),
    };
    if result.is_err() {
        let _ = std::fs::remove_dir_all(&temp);
    }
    result
}

fn install_cloned_skill_pack(
    home: &Path,
    pack: &CopiedSkillPack,
    skills_dir: &Path,
) -> Result<String, String> {
    let names = skill_dir_names(skills_dir)?;
    if names.is_empty() {
        return Err(format!("{} did not contain installable skills", pack.id));
    }

    // Drop skills from an earlier install first so a smaller upstream pack
    // does not leave stale folders behind.
    let previous = copied_skill_manifest_names(home, pack);
    if !previous.is_empty() {
        remove_copied_skill_copies(home, &previous)?;
    }

    let mut installed = Vec::new();
    let mut warnings = Vec::new();
    for (backend, label) in installable_jean_backends() {
        let mut backend_ok = true;
        let mut copied = 0;
        for target in copied_skill_install_roots(home, backend) {
            match copy_skill_dirs(skills_dir, &target) {
                Ok(count) => copied += count,
                Err(error) => {
                    backend_ok = false;
                    warnings.push(format!(
                        "Failed to install {} for {label}: {error}",
                        pack.id
                    ));
                }
            }
        }
        if backend_ok && copied > 0 {
            installed.push(label);
        } else if backend_ok {
            warnings.push(format!(
                "No {} skills found to install for {label}",
                pack.id
            ));
        }
    }

    let manifest = copied_skill_manifest_path(home, pack);
    if let Some(parent) = manifest.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("Failed to create {} manifest dir {parent:?}: {e}", pack.id))?;
    }
    std::fs::write(&manifest, names.join("\n"))
        .map_err(|e| format!("Failed to write the {} install manifest: {e}", pack.id))?;

    if installed.is_empty() {
        let detail = if warnings.is_empty() {
            "No backend-specific installer succeeded".to_string()
        } else {
            warnings.join("; ")
        };
        return Err(format!("Failed to install {}: {detail}", pack.id));
    }

    let mut message = format!(
        "{} installed for Jean backends: {}",
        pack.id,
        installed.join(", ")
    );
    if !warnings.is_empty() {
        message.push_str(&format!(". Warnings: {}", warnings.join("; ")));
    }
    Ok(message)
}

fn install_cloned_tstack(home: &Path, skills_dir: &Path) -> Result<String, String> {
    install_cloned_skill_pack(home, &TSTACK_PACK, skills_dir)
}

async fn install_copied_skill_pack(pack: CopiedSkillPack) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let skills_dir = tokio::task::spawn_blocking(move || clone_copied_skill_pack(&pack))
        .await
        .map_err(|e| e.to_string())??;
    let temp_root = skills_dir
        .parent()
        .and_then(Path::parent)
        .map(Path::to_path_buf);
    let result = install_cloned_skill_pack(&home, &pack, &skills_dir);
    if let Some(temp_root) = temp_root {
        let _ = std::fs::remove_dir_all(temp_root);
    }
    result
}

async fn install_tstack(_app: &AppHandle) -> Result<String, String> {
    install_copied_skill_pack(TSTACK_PACK).await
}

async fn install_security_audit(_app: &AppHandle) -> Result<String, String> {
    install_copied_skill_pack(SECURITY_AUDIT_PACK).await
}

fn remove_copied_skill_copies(home: &Path, names: &[String]) -> Result<Vec<String>, String> {
    let mut removed = Vec::new();
    for (backend, _) in installable_jean_backends() {
        for root in copied_skill_install_roots(home, backend) {
            for name in names {
                remove_path_if_exists(&root.join(name), &mut removed)?;
            }
        }
    }
    Ok(removed)
}

fn uninstall_copied_skill_pack_from_home(
    home: &Path,
    pack: &CopiedSkillPack,
) -> Result<Vec<String>, String> {
    let names = copied_skill_uninstall_names(home, pack);
    let mut removed = remove_copied_skill_copies(home, &names)?;
    remove_path_if_exists(&copied_skill_manifest_path(home, pack), &mut removed)?;
    Ok(removed)
}

fn uninstall_tstack_from_home(home: &Path) -> Result<Vec<String>, String> {
    uninstall_copied_skill_pack_from_home(home, &TSTACK_PACK)
}

async fn uninstall_copied_skill_pack(pack: CopiedSkillPack) -> Result<String, String> {
    let home = dirs::home_dir().ok_or("Cannot determine home directory")?;
    let removed =
        tokio::task::spawn_blocking(move || uninstall_copied_skill_pack_from_home(&home, &pack))
            .await
            .map_err(|e| e.to_string())??;
    if removed.is_empty() {
        Ok(format!("{} was not installed", pack.id))
    } else {
        Ok(format!(
            "{} uninstalled from {} locations",
            pack.id,
            removed.len()
        ))
    }
}

async fn uninstall_tstack(_app: &AppHandle) -> Result<String, String> {
    uninstall_copied_skill_pack(TSTACK_PACK).await
}

async fn uninstall_security_audit(_app: &AppHandle) -> Result<String, String> {
    uninstall_copied_skill_pack(SECURITY_AUDIT_PACK).await
}

fn extract_version(s: &str) -> Option<String> {
    let re = regex::Regex::new(r"(\d+\.\d+(?:\.\d+)?)").ok()?;
    re.find(s).map(|m| m.as_str().to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_plugin_version_from_marketplace_and_plugin_manifests() {
        let marketplace = serde_json::json!({
            "name": "pstack-claude",
            "plugins": [
                { "name": "other", "version": "9.9.9" },
                { "name": "pstack", "version": "0.9.162" }
            ]
        });
        assert_eq!(
            plugin_manifest_version(&marketplace, "pstack").as_deref(),
            Some("0.9.162")
        );
        let plugin = serde_json::json!({ "name": "caveman", "version": "5.1.0" });
        assert_eq!(
            plugin_manifest_version(&plugin, "caveman").as_deref(),
            Some("5.1.0")
        );
    }

    #[test]
    fn installed_plugin_version_prefers_claude_then_codex_cache_then_marker() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        assert_eq!(installed_plugin_version(home, "pstack"), None);

        write_plugin_version_marker(home, "pstack", Some("0.9.1"));
        assert_eq!(
            installed_plugin_version(home, "pstack").as_deref(),
            Some("0.9.1")
        );

        let cache = home.join(".codex/plugins/cache/pstack-claude/pstack");
        std::fs::create_dir_all(cache.join("0.9.84")).expect("cache dir");
        std::fs::create_dir_all(cache.join("0.9.162")).expect("cache dir");
        assert_eq!(
            installed_plugin_version(home, "pstack").as_deref(),
            Some("0.9.162")
        );

        let registry = home.join(".claude/plugins/installed_plugins.json");
        std::fs::create_dir_all(registry.parent().unwrap()).expect("claude dir");
        std::fs::write(
            &registry,
            r#"{"plugins":{"pstack@pstack-claude":[{"scope":"user","version":"0.9.100"}],"caveman@caveman":[{"version":"5.0.0"}]}}"#,
        )
        .expect("registry");
        assert_eq!(
            installed_plugin_version(home, "pstack").as_deref(),
            Some("0.9.100")
        );
        assert_eq!(
            installed_plugin_version(home, "caveman").as_deref(),
            Some("5.0.0")
        );
    }

    #[test]
    fn copies_the_complete_pstack_skill_pack_to_a_backend() {
        let temp = tempfile::tempdir().expect("tempdir");
        let source = temp.path().join("source");
        let poteto = source.join("poteto-mode");
        let principle = source.join("principle-prove-it-works");
        let setup = source.join("setup-pstack");
        std::fs::create_dir_all(poteto.join("playbooks")).expect("create poteto skill");
        std::fs::create_dir_all(&principle).expect("create principle skill");
        std::fs::create_dir_all(&setup).expect("create setup skill");
        std::fs::write(
            poteto.join("SKILL.md"),
            "# Poteto mode\nRead ~/.cursor/rules/pstack-models.mdc when present.",
        )
        .expect("write poteto skill");
        std::fs::write(poteto.join("playbooks/feature.md"), "# Feature").expect("write playbook");
        std::fs::write(principle.join("SKILL.md"), "# Prove it works")
            .expect("write principle skill");
        std::fs::write(setup.join("SKILL.md"), "# Setup pstack").expect("write setup skill");

        let target = temp.path().join("target");
        let copied = copy_pstack_skills(&source, &target).expect("copy pstack skills");

        assert_eq!(copied, 2);
        assert!(target.join("poteto-mode/SKILL.md").exists());
        assert!(target.join("poteto-mode/playbooks/feature.md").exists());
        assert!(target.join("principle-prove-it-works/SKILL.md").exists());
        assert!(!target.join("setup-pstack").exists());
        let installed = std::fs::read_to_string(target.join("poteto-mode/SKILL.md"))
            .expect("read installed skill");
        assert!(installed.contains("~/.cursor/rules/pstack-models.mdc"));
    }

    #[test]
    fn uninstalls_only_skills_recorded_in_the_pstack_manifest() {
        let temp = tempfile::tempdir().expect("tempdir");
        let codex_skills = temp.path().join(".codex/skills");
        for name in ["poteto-mode", "principle-prove-it-works", "my-skill"] {
            let skill = codex_skills.join(name);
            std::fs::create_dir_all(&skill).expect("create skill");
            std::fs::write(skill.join("SKILL.md"), format!("# {name}")).expect("write skill");
        }
        let manifest = pstack_manifest_path(temp.path());
        std::fs::create_dir_all(manifest.parent().expect("manifest parent"))
            .expect("create manifest dir");
        std::fs::write(&manifest, "poteto-mode\nprinciple-prove-it-works\n")
            .expect("write manifest");

        uninstall_pstack_from_home(temp.path()).expect("uninstall pstack");

        assert!(!codex_skills.join("poteto-mode").exists());
        assert!(!codex_skills.join("principle-prove-it-works").exists());
        assert!(codex_skills.join("my-skill/SKILL.md").exists());
        assert!(!manifest.exists());
    }

    #[test]
    fn claude_pstack_status_requires_the_plugin_not_loose_skill_copies() {
        let temp = tempfile::tempdir().expect("tempdir");
        let loose = temp.path().join(".claude/skills/poteto-mode");
        std::fs::create_dir_all(&loose).expect("create loose skill");
        std::fs::write(loose.join("SKILL.md"), "# Poteto mode").expect("write loose skill");

        assert!(!pstack_installed_for_backend(temp.path(), "claude"));

        std::fs::create_dir_all(
            temp.path()
                .join(".claude/plugins/cache/pstack-claude/pstack"),
        )
        .expect("create plugin cache");

        assert!(pstack_installed_for_backend(temp.path(), "claude"));
    }

    #[test]
    fn uninstall_pstack_removes_only_the_pstack_claude_plugin() {
        let temp = tempfile::tempdir().expect("tempdir");
        let plugins = temp.path().join(".claude/plugins");
        std::fs::create_dir_all(plugins.join("cache/pstack-claude/pstack/0.9.84"))
            .expect("create pstack cache");
        std::fs::create_dir_all(plugins.join("cache/claude-plugins-official/superpowers"))
            .expect("create superpowers cache");
        std::fs::write(
            plugins.join("installed_plugins.json"),
            r#"{"plugins":{"pstack@pstack-claude":[],"superpowers@claude-plugins-official":[]}}"#,
        )
        .expect("write installed plugins");
        std::fs::write(
            temp.path().join(".claude/settings.json"),
            r#"{"enabledPlugins":{"pstack@pstack-claude":true,"superpowers@claude-plugins-official":true}}"#,
        )
        .expect("write settings");

        uninstall_pstack_from_home(temp.path()).expect("uninstall pstack");

        let installed =
            std::fs::read_to_string(plugins.join("installed_plugins.json")).expect("read plugins");
        let settings = std::fs::read_to_string(temp.path().join(".claude/settings.json"))
            .expect("read settings");
        assert!(!installed.contains("pstack@pstack-claude"));
        assert!(installed.contains("superpowers@claude-plugins-official"));
        assert!(!settings.contains("pstack@pstack-claude"));
        assert!(settings.contains("superpowers@claude-plugins-official"));
        assert!(!plugins.join("cache/pstack-claude").exists());
        assert!(plugins
            .join("cache/claude-plugins-official/superpowers")
            .exists());
        assert!(!pstack_installed_for_backend(temp.path(), "claude"));
    }

    #[test]
    fn codex_pstack_plugin_counts_as_installed_and_uninstall_removes_it() {
        let temp = tempfile::tempdir().expect("tempdir");
        let codex = temp.path().join(".codex");
        let cache = codex.join("plugins/cache/pstack-claude/pstack/0.9.84");
        std::fs::create_dir_all(&cache).expect("create codex plugin cache");
        std::fs::write(
            codex.join("config.toml"),
            "[marketplaces.pstack-claude]\nsource_type = \"git\"\n\n[plugins.\"pstack@pstack-claude\"]\nenabled = true\n\n[plugins.\"superpowers@openai-curated\"]\nenabled = true\n",
        )
        .expect("write codex config");

        assert!(pstack_installed_for_backend(temp.path(), "codex"));

        uninstall_pstack_from_home(temp.path()).expect("uninstall pstack");

        let config = std::fs::read_to_string(codex.join("config.toml")).expect("read config");
        assert!(!config.contains("pstack@pstack-claude"));
        assert!(config.contains("superpowers@openai-curated"));
        assert!(!cache.exists());
        assert!(!pstack_installed_for_backend(temp.path(), "codex"));
    }

    fn write_skill(dir: &Path, body: &str) {
        std::fs::create_dir_all(dir).expect("create skill dir");
        std::fs::write(dir.join("SKILL.md"), body).expect("write skill");
    }

    #[test]
    fn copies_tstack_skills_as_is_including_helper_scripts() {
        let temp = tempfile::tempdir().expect("tempdir");
        let source = temp.path().join("source");
        let full_send = source.join("full-send");
        let babysit = source.join("babysit-pr");
        let notes = source.join("notes");
        write_skill(
            &full_send,
            "# Full send\nUse delegate_task when T3 Code is available.",
        );
        std::fs::create_dir_all(babysit.join("scripts")).expect("create babysit scripts");
        std::fs::write(
            babysit.join("SKILL.md"),
            "# Babysit\nPrefer watch_pull_request, else gh.",
        )
        .expect("write babysit skill");
        std::fs::write(babysit.join("scripts/pr-wait"), "#!/usr/bin/env python3\n")
            .expect("write helper");
        std::fs::create_dir_all(&notes).expect("create notes dir");
        std::fs::write(notes.join("README.md"), "not a skill").expect("write notes");

        let target = temp.path().join("target");
        let copied = copy_tstack_skills(&source, &target).expect("copy tstack skills");

        assert_eq!(copied, 2);
        let installed = std::fs::read_to_string(target.join("full-send/SKILL.md"))
            .expect("read installed skill");
        assert_eq!(
            installed,
            "# Full send\nUse delegate_task when T3 Code is available."
        );
        assert_eq!(
            std::fs::read_to_string(target.join("babysit-pr/scripts/pr-wait"))
                .expect("read helper"),
            "#!/usr/bin/env python3\n"
        );
        assert!(!target.join("notes").exists());
    }

    #[test]
    fn tstack_install_roots_cover_jean_global_and_native_dirs() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();

        assert_eq!(
            tstack_install_roots(home, "claude"),
            vec![
                home.join(".jean/skills/claude"),
                home.join(".claude/skills"),
            ]
        );
        assert_eq!(
            tstack_install_roots(home, "codex"),
            vec![home.join(".jean/skills/codex"), home.join(".codex/skills")]
        );
        assert_eq!(
            tstack_install_roots(home, "pi"),
            vec![home.join(".jean/skills/pi")]
        );
    }

    #[test]
    fn tstack_status_uses_marker_or_manifest_not_the_name_tstack() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        let decoy = home.join(".jean/skills/codex/my-tstack-pack");
        write_skill(&decoy, "# Not tstack");
        assert!(!tstack_installed_for_backend(home, "codex"));

        write_skill(&home.join(".codex/skills/full-send"), "# Full send");
        assert!(tstack_installed_for_backend(home, "codex"));

        let claude_only = home.join(".claude/skills/full-send");
        write_skill(&claude_only, "# Full send");
        assert!(tstack_installed_for_backend(home, "claude"));

        std::fs::remove_dir_all(home.join(".codex/skills/full-send")).expect("remove marker");
        std::fs::remove_dir_all(&claude_only).expect("remove claude marker");
        assert!(!tstack_installed_for_backend(home, "codex"));

        let manifest = tstack_manifest_path(home);
        std::fs::create_dir_all(manifest.parent().expect("manifest parent"))
            .expect("create manifest dir");
        std::fs::write(&manifest, "council\nfile-pr\n").expect("write manifest");
        write_skill(&home.join(".jean/skills/grok/council"), "# Council");
        assert!(tstack_installed_for_backend(home, "grok"));
        assert!(!tstack_installed_for_backend(home, "cursor"));
    }

    #[test]
    fn uninstalls_only_skills_recorded_in_the_tstack_manifest() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        for root in [
            home.join(".jean/skills/codex"),
            home.join(".codex/skills"),
            home.join(".claude/skills"),
        ] {
            write_skill(&root.join("full-send"), "# Full send");
            write_skill(&root.join("council"), "# Council");
            write_skill(&root.join("my-skill"), "# Mine");
            write_skill(&root.join("my-tstack-pack"), "# Decoy");
        }
        let manifest = tstack_manifest_path(home);
        std::fs::create_dir_all(manifest.parent().expect("manifest parent"))
            .expect("create manifest dir");
        std::fs::write(&manifest, "full-send\ncouncil\n").expect("write manifest");

        uninstall_tstack_from_home(home).expect("uninstall tstack");

        for root in [
            home.join(".jean/skills/codex"),
            home.join(".codex/skills"),
            home.join(".claude/skills"),
        ] {
            assert!(!root.join("full-send").exists());
            assert!(!root.join("council").exists());
            assert!(root.join("my-skill/SKILL.md").exists());
            assert!(root.join("my-tstack-pack/SKILL.md").exists());
        }
        assert!(!manifest.exists());
        assert!(!tstack_installed_for_backend(home, "codex"));
        assert!(!tstack_installed_for_backend(home, "claude"));
    }

    #[test]
    fn installs_cloned_tstack_into_each_backend_and_writes_the_manifest() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        let source = temp.path().join("skills");
        write_skill(&source.join("full-send"), "# Full send\ndelegate_task");
        write_skill(&source.join("council"), "# Council");
        std::fs::create_dir_all(source.join("babysit-pr/scripts")).expect("scripts");
        std::fs::write(source.join("babysit-pr/SKILL.md"), "# Babysit").expect("babysit");
        std::fs::write(source.join("babysit-pr/scripts/pr-wait"), "wait\n").expect("helper");

        let message = install_cloned_tstack(home, &source).expect("install tstack");

        assert!(message.contains("Claude"));
        assert!(message.contains("Codex"));
        assert!(message.contains("Grok"));
        assert_eq!(
            std::fs::read_to_string(tstack_manifest_path(home)).expect("manifest"),
            "babysit-pr\ncouncil\nfull-send"
        );
        assert_eq!(
            std::fs::read_to_string(home.join(".jean/skills/pi/full-send/SKILL.md"))
                .expect("pi skill"),
            "# Full send\ndelegate_task"
        );
        assert_eq!(
            std::fs::read_to_string(home.join(".claude/skills/babysit-pr/scripts/pr-wait"))
                .expect("claude helper"),
            "wait\n"
        );
        assert!(home.join(".grok/skills/council/SKILL.md").exists());
        assert!(tstack_installed_for_backend(home, "commandcode"));
    }

    #[test]
    fn reinstall_drops_tstack_skills_missing_from_the_new_pack() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        let stale = home.join(".jean/skills/pi/sol-loop");
        write_skill(&stale, "# Sol loop");
        let manifest = tstack_manifest_path(home);
        std::fs::create_dir_all(manifest.parent().expect("manifest parent"))
            .expect("create manifest dir");
        std::fs::write(&manifest, "sol-loop\nfull-send\n").expect("write manifest");

        let source = temp.path().join("skills");
        write_skill(&source.join("full-send"), "# Full send");
        install_cloned_tstack(home, &source).expect("reinstall tstack");

        assert!(!stale.exists());
        assert!(home.join(".jean/skills/pi/full-send/SKILL.md").exists());
        assert_eq!(
            std::fs::read_to_string(tstack_manifest_path(home)).expect("manifest"),
            "full-send"
        );
    }

    #[test]
    fn uninstall_without_manifest_removes_known_tstack_skills_only() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        let root = home.join(".jean/skills/pi");
        write_skill(&root.join("full-send"), "# Full send");
        write_skill(&root.join("council"), "# Council");
        write_skill(&root.join("my-skill"), "# Mine");

        uninstall_tstack_from_home(home).expect("uninstall tstack");

        assert!(!root.join("full-send").exists());
        assert!(!root.join("council").exists());
        assert!(root.join("my-skill/SKILL.md").exists());
    }

    #[test]
    fn installs_security_audit_skill_with_validators_and_uninstall_leaves_other_skills() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        let source = temp.path().join("skills");
        let skill = source.join("security-audit");
        write_skill(&skill, "# Security Audit\nFind boundary failures.");
        std::fs::write(skill.join("validate-findings.cjs"), "module.exports = {}\n")
            .expect("write validator");
        std::fs::write(skill.join("report-schema.json"), "{}\n").expect("write schema");
        write_skill(&home.join(".jean/skills/pi/full-send"), "# Full send");

        let message =
            install_cloned_skill_pack(home, &SECURITY_AUDIT_PACK, &source).expect("install");

        assert!(message.contains("security-audit installed"));
        assert!(message.contains("Claude"));
        assert!(message.contains("Grok"));
        assert_eq!(
            std::fs::read_to_string(copied_skill_manifest_path(home, &SECURITY_AUDIT_PACK))
                .expect("manifest"),
            "security-audit"
        );
        assert_eq!(
            std::fs::read_to_string(
                home.join(".claude/skills/security-audit/validate-findings.cjs")
            )
            .expect("claude validator"),
            "module.exports = {}\n"
        );
        assert!(home
            .join(".grok/skills/security-audit/report-schema.json")
            .exists());
        assert!(home
            .join(".jean/skills/pi/security-audit/SKILL.md")
            .exists());
        assert!(security_audit_installed_for_backend(home, "codex"));
        assert!(home.join(".jean/skills/pi/full-send/SKILL.md").exists());

        uninstall_copied_skill_pack_from_home(home, &SECURITY_AUDIT_PACK).expect("uninstall");

        assert!(!home.join(".claude/skills/security-audit").exists());
        assert!(!home.join(".grok/skills/security-audit").exists());
        assert!(!home.join(".jean/skills/pi/security-audit").exists());
        assert!(home.join(".jean/skills/pi/full-send/SKILL.md").exists());
        assert!(!copied_skill_manifest_path(home, &SECURITY_AUDIT_PACK).exists());
        assert!(!security_audit_installed_for_backend(home, "claude"));
    }

    #[test]
    fn security_audit_status_ignores_a_name_that_only_contains_the_marker() {
        let temp = tempfile::tempdir().expect("tempdir");
        let home = temp.path();
        write_skill(
            &home.join(".codex/skills/my-security-audit-notes"),
            "# Notes",
        );
        assert!(!security_audit_installed_for_backend(home, "codex"));

        write_skill(
            &home.join(".jean/skills/codex/security-audit"),
            "# Security Audit",
        );
        assert!(security_audit_installed_for_backend(home, "codex"));
    }

    #[test]
    fn skill_marker_detects_direct_skill_dir() {
        let temp = tempfile::tempdir().expect("tempdir");
        let skill_dir = temp.path().join("caveman");
        std::fs::create_dir_all(&skill_dir).expect("create skill dir");
        std::fs::write(skill_dir.join("SKILL.md"), "# Caveman").expect("write skill");

        assert!(skill_installed_marker(temp.path(), "caveman"));
    }

    #[test]
    fn skill_marker_ignores_matching_dir_without_skill_file() {
        let temp = tempfile::tempdir().expect("tempdir");
        std::fs::create_dir_all(temp.path().join("caveman")).expect("create skill dir");

        assert!(!skill_installed_marker(temp.path(), "caveman"));
    }

    #[test]
    fn mirrors_explicit_caveman_source_to_jean_backends() {
        let temp = tempfile::tempdir().expect("tempdir");
        let source = temp.path().join("source").join("caveman");
        std::fs::create_dir_all(&source).expect("create source");
        std::fs::write(source.join("SKILL.md"), "# Caveman").expect("write skill");

        let copied =
            mirror_caveman_source_to_jean_global_backends(&source, temp.path(), &["codex", "pi"])
                .expect("mirror skills");

        // codex gets jean-global + native (~/.codex/skills); pi only jean-global
        assert_eq!(copied, 3);
        assert!(temp
            .path()
            .join(".jean/skills/codex/caveman/SKILL.md")
            .exists());
        assert!(temp.path().join(".codex/skills/caveman/SKILL.md").exists());
        assert!(temp
            .path()
            .join(".jean/skills/pi/caveman/SKILL.md")
            .exists());
    }

    #[test]
    fn mirrors_caveman_pack_to_grok_native_skills_dir() {
        let temp = tempfile::tempdir().expect("tempdir");
        let skills_parent = temp.path().join("source");
        let caveman = skills_parent.join("caveman");
        let sibling = skills_parent.join("caveman-commit");
        std::fs::create_dir_all(&caveman).expect("create caveman");
        std::fs::create_dir_all(&sibling).expect("create sibling");
        std::fs::write(caveman.join("SKILL.md"), "# Caveman").expect("write caveman");
        std::fs::write(sibling.join("SKILL.md"), "# Commit").expect("write sibling");

        let copied =
            mirror_caveman_source_to_jean_global_backends(&caveman, temp.path(), &["grok"])
                .expect("mirror skills");

        // 2 skills × (jean-global + ~/.grok/skills)
        assert_eq!(copied, 4);
        assert!(temp
            .path()
            .join(".jean/skills/grok/caveman/SKILL.md")
            .exists());
        assert!(temp
            .path()
            .join(".jean/skills/grok/caveman-commit/SKILL.md")
            .exists());
        assert!(temp.path().join(".grok/skills/caveman/SKILL.md").exists());
        assert!(temp
            .path()
            .join(".grok/skills/caveman-commit/SKILL.md")
            .exists());
    }

    #[test]
    fn grok_backend_skills_dir_is_native_grok_path() {
        let home = PathBuf::from("/tmp/fake-home");
        assert_eq!(
            backend_skills_dir(&home, "grok"),
            Some(home.join(".grok").join("skills"))
        );
        assert_eq!(
            jean_global_backend_skills_dir(&home, "grok"),
            home.join(".jean").join("skills").join("grok")
        );
    }

    #[test]
    fn backend_marker_detects_grok_native_skill() {
        let temp = tempfile::tempdir().expect("tempdir");
        let skill_dir = temp.path().join(".grok").join("skills").join("caveman");
        std::fs::create_dir_all(&skill_dir).expect("create grok skill dir");
        std::fs::write(skill_dir.join("SKILL.md"), "# Caveman").expect("write skill");

        assert!(caveman_installed_for_backend(temp.path(), "grok"));
        assert!(superpowers_installed_for_backend(temp.path(), "grok") == false);
    }

    #[test]
    fn startup_sync_heals_missing_grok_native_skills() {
        let temp = tempfile::tempdir().expect("tempdir");
        let jean_skill = temp
            .path()
            .join(".jean")
            .join("skills")
            .join("grok")
            .join("superpowers-writing-plans");
        std::fs::create_dir_all(&jean_skill).expect("create jean skill");
        std::fs::write(jean_skill.join("SKILL.md"), "# Plans").expect("write skill");

        // Pre-existing native skill should not be overwritten.
        let native_existing = temp.path().join(".grok").join("skills").join("keep-me");
        std::fs::create_dir_all(&native_existing).expect("create existing");
        std::fs::write(native_existing.join("SKILL.md"), "# Keep").expect("write keep");

        let synced = sync_native_backend_skills_in_home(temp.path()).expect("sync");
        assert_eq!(synced, 1);
        assert!(temp
            .path()
            .join(".grok/skills/superpowers-writing-plans/SKILL.md")
            .exists());
        assert_eq!(
            std::fs::read_to_string(native_existing.join("SKILL.md")).expect("read"),
            "# Keep"
        );

        // Second run is a no-op once native skill exists.
        let synced_again = sync_native_backend_skills_in_home(temp.path()).expect("sync again");
        assert_eq!(synced_again, 0);
    }

    #[test]
    #[cfg(not(windows))]
    fn backend_marker_detects_opencode_plugin() {
        if std::env::var_os("XDG_CONFIG_HOME").is_some() {
            return;
        }

        let temp = tempfile::tempdir().expect("tempdir");
        let plugin_dir = temp
            .path()
            .join(".config")
            .join("opencode")
            .join("plugins")
            .join("caveman");
        std::fs::create_dir_all(&plugin_dir).expect("create plugin dir");
        std::fs::write(plugin_dir.join("plugin.js"), "// plugin").expect("write plugin");

        assert!(caveman_installed_for_backend(temp.path(), "opencode"));
    }

    #[test]
    fn caveman_status_requires_every_detected_backend_covered() {
        assert!(!caveman_status_installed(&["claude"], &["claude", "codex"]));
        assert!(caveman_status_installed(
            &["claude", "codex"],
            &["claude", "codex"]
        ));
        assert!(!caveman_status_installed(&[], &["claude"]));
    }

    #[test]
    fn superpowers_status_requires_every_detected_backend_covered() {
        assert!(!superpowers_status_installed(
            &["codex"],
            &["claude", "codex"]
        ));
        assert!(superpowers_status_installed(
            &["claude", "codex"],
            &["claude", "codex"]
        ));
        assert!(!superpowers_status_installed(&[], &["claude"]));
    }

    #[test]
    fn identifies_superpowers_git_worktree_skill_names() {
        assert!(is_blocked_superpowers_skill_dir("using-git-worktrees"));
        assert!(is_blocked_superpowers_skill_dir(
            "superpowers-using-git-worktrees"
        ));
        assert!(!is_blocked_superpowers_skill_dir("writing-plans"));
    }

    #[test]
    fn uses_official_claude_marketplace_for_superpowers_install() {
        assert_eq!(
            superpowers_claude_plugin_target(),
            "superpowers@claude-plugins-official"
        );
    }

    #[test]
    fn uses_documented_curl_installer_for_caveman_on_unix() {
        assert_eq!(
            caveman_unix_install_command(&["codex", "claude"]),
            "curl -fsSL https://raw.githubusercontent.com/JuliusBrussee/caveman/main/install.sh | bash -s -- --non-interactive --only codex --only claude"
        );
    }

    #[test]
    fn uses_documented_curl_installer_for_rtk_on_unix() {
        assert_eq!(
            rtk_unix_install_command(),
            "curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh"
        );
    }

    #[test]
    fn selects_windows_rtk_release_asset() {
        let asset = rtk_asset_for_platform("windows", "x86_64").expect("asset");

        assert_eq!(asset.name, "rtk-x86_64-pc-windows-msvc.zip");
        assert_eq!(asset.binary_name, "rtk.exe");
        assert_eq!(asset.format, RtkArchiveFormat::Zip);
    }

    #[test]
    fn disables_rtk_install_only_on_incompatible_linux_aarch64() {
        assert!(rtk_install_unsupported_reason("linux", "aarch64", Some((2, 35))).is_some());
        assert!(rtk_install_unsupported_reason("linux", "aarch64", None).is_some());
        assert!(rtk_install_unsupported_reason("linux", "aarch64", Some((2, 39))).is_none());
        assert!(rtk_install_unsupported_reason("linux", "x86_64", Some((2, 35))).is_none());
        assert!(rtk_install_unsupported_reason("macos", "aarch64", Some((2, 35))).is_none());
    }

    #[test]
    fn parses_host_glibc_version() {
        assert_eq!(parse_glibc_version("glibc 2.35\n"), Some((2, 35)));
        assert_eq!(parse_glibc_version("glibc 2.39"), Some((2, 39)));
        assert_eq!(parse_glibc_version("musl libc 1.2.4"), None);
    }

    #[test]
    fn parses_rtk_checksum_for_asset() {
        let checksums = "\
abc123  rtk-aarch64-apple-darwin.tar.gz\n\
def456  rtk-x86_64-pc-windows-msvc.zip\n";

        assert_eq!(
            rtk_expected_checksum(checksums, "rtk-x86_64-pc-windows-msvc.zip"),
            Some("def456")
        );
    }

    #[test]
    fn extracts_rtk_exe_from_zip_archive() {
        use std::io::{Cursor, Write};

        let mut archive_bytes = Cursor::new(Vec::new());
        {
            let mut writer = zip::ZipWriter::new(&mut archive_bytes);
            let options = zip::write::SimpleFileOptions::default();
            writer
                .start_file("rtk.exe", options)
                .expect("start rtk.exe");
            writer.write_all(b"binary").expect("write rtk.exe");
            writer.finish().expect("finish zip");
        }

        let binary = extract_rtk_zip_binary(archive_bytes.get_ref(), "rtk.exe").expect("extract");

        assert_eq!(binary, b"binary");
    }

    #[test]
    fn prepends_rtk_install_dir_to_path_once() {
        let existing = std::env::join_paths([PathBuf::from("/usr/bin")]).expect("join");
        let install_dir = PathBuf::from("/tmp/rtk-cli");

        let updated = path_with_prepended_dir(Some(&existing), &install_dir).expect("path");
        let updated_again = path_with_prepended_dir(Some(&updated), &install_dir).expect("path");
        let parts: Vec<_> = std::env::split_paths(&updated_again).collect();

        assert_eq!(parts[0], install_dir);
        assert_eq!(
            parts
                .iter()
                .filter(|part| **part == PathBuf::from("/tmp/rtk-cli"))
                .count(),
            1
        );
    }

    #[test]
    fn startup_cleanup_removes_only_superpowers_git_worktree_skill() {
        let temp = tempfile::tempdir().expect("tempdir");
        let codex_skills = temp.path().join(".codex").join("skills");
        let blocked = codex_skills.join("superpowers-using-git-worktrees");
        let allowed = codex_skills.join("superpowers-writing-plans");
        std::fs::create_dir_all(&blocked).expect("create blocked skill");
        std::fs::create_dir_all(&allowed).expect("create allowed skill");
        std::fs::write(blocked.join("SKILL.md"), "# blocked").expect("write blocked");
        std::fs::write(allowed.join("SKILL.md"), "# allowed").expect("write allowed");

        let removed = cleanup_disallowed_opinionated_skills_in_home(temp.path()).expect("cleanup");

        assert_eq!(removed, 1);
        assert!(!blocked.exists());
        assert!(allowed.join("SKILL.md").exists());
    }

    #[test]
    fn extracts_superpowers_skills_from_github_archive() {
        use std::io::{Cursor, Write};

        let mut archive_bytes = Cursor::new(Vec::new());
        {
            let mut writer = zip::ZipWriter::new(&mut archive_bytes);
            let options = zip::write::SimpleFileOptions::default();
            writer
                .add_directory("superpowers-main/skills/writing-plans/", options)
                .expect("add skill directory");
            writer
                .start_file("superpowers-main/skills/writing-plans/SKILL.md", options)
                .expect("start skill file");
            writer.write_all(b"# Writing Plans").expect("write skill");
            writer
                .start_file("superpowers-main/README.md", options)
                .expect("start readme");
            writer.write_all(b"# Superpowers").expect("write readme");
            writer.finish().expect("finish zip");
        }

        let temp = tempfile::tempdir().expect("tempdir");
        let skills_dir =
            extract_superpowers_archive(archive_bytes.get_ref(), temp.path()).expect("extract");

        assert!(skills_dir.join("writing-plans").join("SKILL.md").exists());
        assert!(!temp
            .path()
            .join("superpowers-main")
            .join("README.md")
            .exists());
    }

    #[test]
    fn backend_marker_detects_cursor_skill() {
        let temp = tempfile::tempdir().expect("tempdir");
        let skill_dir = temp
            .path()
            .join(".cursor")
            .join("skills-cursor")
            .join("caveman");
        std::fs::create_dir_all(&skill_dir).expect("create cursor skill dir");
        std::fs::write(skill_dir.join("SKILL.md"), "# Caveman").expect("write skill");

        assert!(caveman_installed_for_backend(temp.path(), "cursor"));
    }

    #[test]
    fn opinionated_status_lists_each_installable_backend() {
        let temp = tempfile::tempdir().expect("tempdir");
        let skill_dir = temp.path().join(".codex").join("skills").join("caveman");
        std::fs::create_dir_all(&skill_dir).expect("create codex skill dir");
        std::fs::write(skill_dir.join("SKILL.md"), "# Caveman").expect("write skill");

        let statuses = opinionated_backend_statuses(temp.path(), "caveman");

        assert_eq!(
            statuses
                .iter()
                .map(|status| status.id.as_str())
                .collect::<Vec<_>>(),
            vec![
                "claude",
                "codex",
                "opencode",
                "cursor",
                "pi",
                "commandcode",
                "grok"
            ]
        );
        assert!(!statuses[0].installed);
        assert!(statuses[1].installed);
        assert!(!statuses[2].installed);
        assert!(!statuses[3].installed);
        assert!(!statuses[4].installed);
        assert!(!statuses[5].installed);
        assert!(!statuses[6].installed);
    }
}
