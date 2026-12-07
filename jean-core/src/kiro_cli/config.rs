//! Configuration and path resolution for Kiro CLI.

use serde_json::Value;
use std::path::PathBuf;
use tauri::AppHandle;

pub const CLI_DIR_NAME: &str = "kiro-cli";

/// Official binary names (V3 also ships `kiro-cli-chat` for interactive chat).
#[cfg(windows)]
pub const MANAGED_CLI_BINARY_NAME: &str = "kiro-cli.exe";
#[cfg(not(windows))]
pub const MANAGED_CLI_BINARY_NAME: &str = "kiro-cli";

/// Linux system install location used by the official installer.
pub const LINUX_INSTALL_DIR: &str = ".local/bin";

/// Unix name used for Jean-managed installs inside a WSL distro.
pub const CLI_BINARY_NAME_UNIX: &str = "kiro-cli";

#[cfg(windows)]
const MANAGED_CANDIDATES: &[&str] = &["kiro-cli.exe", "kiro-cli.cmd", "kiro-cli.bat"];
#[cfg(not(windows))]
const MANAGED_CANDIDATES: &[&str] = &["kiro-cli"];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum SourcePreference {
    Jean,
    Path,
    Missing,
}

pub fn get_cli_dir(app: &AppHandle) -> Result<PathBuf, String> {
    app.path()
        .app_data_dir()
        .map(|dir| dir.join(CLI_DIR_NAME))
        .map_err(|error| format!("Failed to get app data directory: {error}"))
}

pub fn ensure_cli_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = get_cli_dir(app)?;
    std::fs::create_dir_all(&dir)
        .map_err(|error| format!("Failed to create Kiro CLI directory: {error}"))?;
    Ok(dir)
}

pub fn get_cli_binary_path(app: &AppHandle) -> Result<PathBuf, String> {
    Ok(get_cli_dir(app)?.join(MANAGED_CLI_BINARY_NAME))
}

/// Full Unix path of the Jean-managed Kiro CLI inside a WSL distro.
pub fn get_wsl_cli_binary_path(distro: &str) -> Result<String, String> {
    let home = crate::platform::get_wsl_home_dir(distro)?;
    Ok(format!(
        "{home}/.local/share/jean/{CLI_DIR_NAME}/{CLI_BINARY_NAME_UNIX}"
    ))
}

fn find_managed_binary(app: &AppHandle) -> Option<PathBuf> {
    let dir = get_cli_dir(app).ok()?;
    MANAGED_CANDIDATES
        .iter()
        .map(|name| dir.join(name))
        .find(|path| path.exists())
}

pub fn find_system_kiro_cli_binary(app: &AppHandle) -> Option<PathBuf> {
    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        return crate::platform::wsl_which(
            &wsl.distro,
            "kiro-cli",
            get_wsl_cli_binary_path(&wsl.distro).ok().as_deref(),
        )
        .map(PathBuf::from);
    }

    let managed = find_managed_binary(app)
        .or_else(|| get_cli_binary_path(app).ok())
        .and_then(|path| std::fs::canonicalize(path).ok());
    crate::platform::detect_cli_in_path("kiro-cli", managed.as_deref(), None)
        .path
        .map(PathBuf::from)
}

fn source_preference(app: &AppHandle) -> SourcePreference {
    crate::get_preferences_path(app)
        .ok()
        .and_then(|path| std::fs::read_to_string(path).ok())
        .and_then(|contents| serde_json::from_str::<Value>(&contents).ok())
        .and_then(|value| value.get("kiro_cli_source").cloned())
        .map(|value| {
            if value.as_str() == Some("jean") {
                SourcePreference::Jean
            } else {
                SourcePreference::Path
            }
        })
        .unwrap_or(SourcePreference::Path)
}

fn jean_managed_path(app: &AppHandle) -> PathBuf {
    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        return get_wsl_cli_binary_path(&wsl.distro)
            .map(PathBuf::from)
            .unwrap_or_else(|_| PathBuf::from(CLI_BINARY_NAME_UNIX));
    }
    find_managed_binary(app)
        .or_else(|| get_cli_binary_path(app).ok())
        .unwrap_or_else(|| PathBuf::from("kiro-cli"))
}

fn jean_managed_installed(app: &AppHandle) -> bool {
    let wsl = crate::platform::get_wsl_config();
    if wsl.enabled {
        return get_wsl_cli_binary_path(&wsl.distro)
            .map(|path| crate::platform::wsl_file_executable(&wsl.distro, &path))
            .unwrap_or(false);
    }
    find_managed_binary(app).is_some()
}

/// Resolve the Kiro binary from the source preference.
///
/// `"jean"` (the default) uses the app-managed binary, then a PATH install.
/// `"path"` uses the system binary, then the managed one.
pub fn resolve_cli_binary(app: &AppHandle) -> PathBuf {
    let system = find_system_kiro_cli_binary(app);
    match source_preference(app) {
        SourcePreference::Path => system.unwrap_or_else(|| jean_managed_path(app)),
        SourcePreference::Jean => {
            if jean_managed_installed(app) {
                jean_managed_path(app)
            } else {
                system.unwrap_or_else(|| jean_managed_path(app))
            }
        }
        SourcePreference::Missing => system.unwrap_or_else(|| jean_managed_path(app)),
    }
}

pub fn binary_exists(path: &PathBuf) -> bool {
    if path.is_absolute() || crate::platform::is_wsl_unix_path(path) {
        crate::platform::resolved_cli_exists(path)
    } else {
        which::which(path).is_ok()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn managed_binary_uses_kiro_cli_name() {
        assert!(MANAGED_CLI_BINARY_NAME.starts_with("kiro-cli"));
    }
}
