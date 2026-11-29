/// Thin iOS/Android shell. Jean core, PTY, git, and the local HTTP server stay
/// on the desktop target. The bundled UI talks to a remote Jean over WebSocket.
#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let builder = tauri::Builder::default().invoke_handler(tauri::generate_handler![
        crate::mobile_bootstrap::mobile_bootstrap_remotes
    ]);
    // WKWebView's scroll view defaults to adjusting content insets for the
    // safe area. CSS `env(safe-area-inset-*)` still reports that inset, so a
    // page that pads by it is inset twice. `.never` leaves the viewport
    // full-bleed and the stylesheet owns the one inset.
    #[cfg(target_os = "ios")]
    let builder = builder.setup(|app| {
        clear_webview_safe_area_insets(app);
        Ok(())
    });
    builder
        .run(tauri::generate_context!())
        .expect("error building Tauri application");
}

#[cfg(target_os = "ios")]
fn clear_webview_safe_area_insets(app: &tauri::App) {
    use tauri::Manager;
    for (_label, window) in app.webview_windows() {
        let _ = window.with_webview(|webview| unsafe {
            set_content_inset_adjustment_never(webview.inner());
        });
    }
}

/// `UIScrollViewContentInsetAdjustmentNever` is 2.
#[cfg(target_os = "ios")]
unsafe fn set_content_inset_adjustment_never(webview: *mut std::ffi::c_void) {
    if webview.is_null() {
        return;
    }
    unsafe extern "C" {
        fn sel_registerName(name: *const std::ffi::c_char) -> *const std::ffi::c_void;
        fn objc_msgSend();
    }
    unsafe {
        let scroll: unsafe extern "C" fn(
            *mut std::ffi::c_void,
            *const std::ffi::c_void,
        ) -> *mut std::ffi::c_void = std::mem::transmute(objc_msgSend as *const ());
        let scroll_view = scroll(webview, sel_registerName(c"scrollView".as_ptr()));
        if scroll_view.is_null() {
            return;
        }
        let set_behavior: unsafe extern "C" fn(
            *mut std::ffi::c_void,
            *const std::ffi::c_void,
            isize,
        ) = std::mem::transmute(objc_msgSend as *const ());
        set_behavior(
            scroll_view,
            sel_registerName(c"setContentInsetAdjustmentBehavior:".as_ptr()),
            2,
        );
    }
}
