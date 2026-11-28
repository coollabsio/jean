/// Thin iOS/Android shell. Jean core, PTY, git, and the local HTTP server stay
/// on the desktop target. The bundled UI talks to a remote Jean over WebSocket.
#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![
            crate::mobile_bootstrap::mobile_bootstrap_remotes
        ])
        .run(tauri::generate_context!())
        .expect("error building Tauri application");
}
