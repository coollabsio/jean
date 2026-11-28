use serde_json::Value;

/// CI and launchers pass saved remotes as `JEAN_IOS_REMOTES` JSON.
/// The desktop shell registers the same command and returns nothing when the
/// variable is unset, so the frontend bundle can name it on every target.
#[tauri::command]
pub fn mobile_bootstrap_remotes() -> Option<Value> {
    let raw = std::env::var("JEAN_IOS_REMOTES").ok()?;
    serde_json::from_str(&raw).ok()
}
