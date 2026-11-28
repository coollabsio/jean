mod mobile_bootstrap;

#[cfg(any(target_os = "ios", target_os = "android"))]
mod ios;

#[cfg(any(target_os = "ios", target_os = "android"))]
pub use ios::run;

#[cfg(not(any(target_os = "ios", target_os = "android")))]
use serde_json::Value;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
use std::io::Write as _;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
use tauri::{AppHandle, Emitter, Manager, State};

#[cfg(all(
    not(any(target_os = "ios", target_os = "android")),
    target_os = "macos"
))]
use tauri::menu::{MenuBuilder, MenuItemBuilder, PredefinedMenuItem, SubmenuBuilder};

#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod browser;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod desktop_commands;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod http_server;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod platform;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod remote_install;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod ssh_tunnel;
#[cfg(not(any(target_os = "ios", target_os = "android")))]
mod traffic_lights;

#[cfg(not(any(target_os = "ios", target_os = "android")))]
pub(crate) struct CoreRuntime(pub jean_core::RuntimeContext);

#[cfg(not(any(target_os = "ios", target_os = "android")))]
#[tauri::command]
async fn dispatch_core_command(
    runtime: State<'_, CoreRuntime>,
    command: String,
    args: Option<Value>,
) -> Result<Value, String> {
    jean_core::http_server::dispatch::dispatch_command_off_runtime(
        runtime.0.clone(),
        command,
        args.unwrap_or_else(|| Value::Object(Default::default())),
    )
    .await
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
fn should_run_server() -> bool {
    const SERVER_ARGS: &[&str] = &[
        "--headless",
        "--help",
        "-h",
        "--version",
        "-V",
        "--jean-mcp-stdio",
        "--jean-pi-rpc-host",
        "--jean-claude-host",
        "--jean-grok-acp-host",
        "--jean-kimi-acp-host",
        "--jean-muse-msp-host",
    ];
    std::env::var("JEAN_HEADLESS").is_ok_and(|value| value != "0" && value != "false")
        || std::env::args().any(|argument| SERVER_ARGS.contains(&argument.as_str()))
}

#[cfg(all(
    not(any(target_os = "ios", target_os = "android")),
    target_os = "macos"
))]
fn fix_macos_path() {
    let shell = std::env::var("SHELL").unwrap_or_else(|_| "/bin/zsh".to_string());
    let output = std::process::Command::new(shell)
        .args(["-l", "-i", "-c", "/usr/bin/printenv PATH"])
        .output();
    if let Ok(output) = output {
        if output.status.success() {
            let path = String::from_utf8_lossy(&output.stdout)
                .trim()
                .split(':')
                .filter(|entry| !entry.contains("/Volumes/"))
                .collect::<Vec<_>>()
                .join(":");
            if !path.is_empty() {
                std::env::set_var("PATH", path);
            }
        }
    }
}

#[cfg(all(
    not(any(target_os = "ios", target_os = "android")),
    target_os = "macos"
))]
fn create_app_menu(app: &mut tauri::App) -> Result<(), Box<dyn std::error::Error>> {
    let app_menu = SubmenuBuilder::new(app, "Jean")
        .item(&MenuItemBuilder::with_id("about", "About Jean").build(app)?)
        .separator()
        .item(&MenuItemBuilder::with_id("check-updates", "Check for Updates...").build(app)?)
        .separator()
        .item(
            &MenuItemBuilder::with_id("preferences", "Preferences...")
                .accelerator("CmdOrCtrl+,")
                .build(app)?,
        )
        .separator()
        .item(&PredefinedMenuItem::hide(app, Some("Hide Jean"))?)
        .item(&PredefinedMenuItem::hide_others(app, None)?)
        .item(&PredefinedMenuItem::show_all(app, None)?)
        .separator()
        .item(&PredefinedMenuItem::quit(app, Some("Quit Jean"))?)
        .build()?;
    let edit_menu = SubmenuBuilder::new(app, "Edit")
        .item(&PredefinedMenuItem::undo(app, None)?)
        .item(&PredefinedMenuItem::redo(app, None)?)
        .separator()
        .item(&PredefinedMenuItem::cut(app, None)?)
        .item(&PredefinedMenuItem::copy(app, None)?)
        .item(&PredefinedMenuItem::paste(app, None)?)
        .item(&PredefinedMenuItem::select_all(app, None)?)
        .build()?;
    let view_menu = SubmenuBuilder::new(app, "View")
        .item(&MenuItemBuilder::with_id("toggle-left-sidebar", "Toggle Left Sidebar").build(app)?)
        .item(
            &MenuItemBuilder::with_id("toggle-file-browser", "Toggle File Browser")
                .accelerator("CmdOrCtrl+Shift+B")
                .build(app)?,
        )
        .item(&MenuItemBuilder::with_id("toggle-right-sidebar", "Toggle Right Sidebar").build(app)?)
        .separator()
        .item(
            &MenuItemBuilder::with_id("toggle-terminal", "Toggle Terminal")
                .accelerator("CmdOrCtrl+Backquote")
                .build(app)?,
        )
        .item(
            &MenuItemBuilder::with_id("toggle-browser", "Toggle Browser")
                .accelerator("CmdOrCtrl+Shift+Backquote")
                .build(app)?,
        )
        .build()?;
    let window_menu = SubmenuBuilder::new(app, "Window")
        .item(
            &MenuItemBuilder::with_id("magic-menu", "Magic Menu")
                .accelerator("CmdOrCtrl+M")
                .build(app)?,
        )
        .item(
            &MenuItemBuilder::with_id("quick-menu", "Quick Menu")
                .accelerator("CmdOrCtrl+Period")
                .build(app)?,
        )
        .separator()
        .item(&PredefinedMenuItem::minimize(app, None)?)
        .item(&PredefinedMenuItem::maximize(app, None)?)
        .build()?;
    let menu = MenuBuilder::new(app)
        .item(&app_menu)
        .item(&edit_menu)
        .item(&view_menu)
        .item(&window_menu)
        .build()?;
    app.set_menu(menu)?;
    Ok(())
}

#[cfg(all(
    not(any(target_os = "ios", target_os = "android")),
    target_os = "macos"
))]
fn install_menu_events(app: &tauri::App) {
    app.on_menu_event(|app, event| {
        let frontend_event = match event.id().as_ref() {
            "about" => Some("menu-about"),
            "check-updates" => Some("menu-check-updates"),
            "preferences" => Some("menu-preferences"),
            "toggle-left-sidebar" => Some("menu-toggle-left-sidebar"),
            "toggle-file-browser" => Some("menu-toggle-file-browser"),
            "toggle-right-sidebar" => Some("menu-toggle-right-sidebar"),
            "toggle-terminal" => Some("menu-toggle-terminal"),
            "toggle-browser" => Some("menu-toggle-browser"),
            "magic-menu" => Some("menu-magic-menu"),
            "quick-menu" => Some("menu-quick-menu"),
            _ => None,
        };
        if let Some(frontend_event) = frontend_event {
            let _ = app.emit(frontend_event, ());
        }
    });
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
fn initialize_core(app: &mut tauri::App) -> Result<jean_core::RuntimeContext, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|error| error.to_string())?;
    let resource_dir = app
        .path()
        .resource_dir()
        .map_err(|error| error.to_string())?;
    let core = jean_core::RuntimeContext::new(app_data_dir, resource_dir)?;
    let event_app = app.handle().clone();
    core.set_event_sink(move |event, payload| {
        let payload: Value = serde_json::from_str(payload)
            .map_err(|error| format!("Invalid core event payload: {error}"))?;
        event_app
            .emit(event, payload)
            .map_err(|error| error.to_string())
    });
    tauri::async_runtime::block_on(async {
        jean_core::async_runtime::set(tokio::runtime::Handle::current());
    });
    jean_core::initialize_runtime(&core)?;
    Ok(core)
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
fn allow_project_assets(app: &AppHandle, core: &jean_core::RuntimeContext) {
    let projects =
        tauri::async_runtime::block_on(jean_core::http_server::dispatch::dispatch_command(
            core,
            "list_projects",
            Value::Object(Default::default()),
        ));
    let Ok(Value::Array(projects)) = projects else {
        return;
    };
    for project in projects {
        for key in ["path", "worktrees_dir"] {
            if let Some(path) = project.get(key).and_then(Value::as_str) {
                let _ = app.asset_protocol_scope().allow_directory(path, true);
            }
        }
    }
    if let Some(home) = dirs::home_dir() {
        let _ = app
            .asset_protocol_scope()
            .allow_directory(home.join("jean"), true);
    }
}

#[cfg(all(
    not(any(target_os = "ios", target_os = "android")),
    target_os = "linux"
))]
fn install_linux_file_drop(app: &tauri::App) {
    let Some(window) = app.get_webview_window("main") else {
        return;
    };
    let drop_app = app.handle().clone();
    let result = window.with_webview(move |webview| {
        use gtk::prelude::WidgetExt;
        use std::cell::Cell;
        use std::rc::Rc;
        use webkit2gtk::glib;
        use webkit2gtk::glib::object::ObjectExt;

        let webview: webkit2gtk::WebView = webview.inner();
        let is_dropping = Rc::new(Cell::new(false));
        let drop_flag = is_dropping.clone();
        webview.connect_drag_drop(move |webview, context, _x, _y, time| {
            let target = gtk::gdk::Atom::intern("text/uri-list");
            if !context.list_targets().contains(&target) {
                return false;
            }
            drop_flag.set(true);
            webview.drag_get_data(context, &target, time);
            true
        });

        webview.connect_drag_data_received(move |webview, _context, _x, _y, data, _info, _time| {
            use gtk::gdk::prelude::SeatExt;

            if !is_dropping.replace(false) {
                return;
            }
            webview.stop_signal_emission_by_name("drag-data-received");
            let paths: Vec<String> = data
                .uris()
                .iter()
                .filter_map(|uri| glib::filename_from_uri(uri).ok())
                .map(|(path, _)| path.to_string_lossy().into_owned())
                .collect();
            if paths.is_empty() {
                return;
            }
            let (x, y) = webview
                .window()
                .and_then(|window| {
                    webview.display().default_seat().and_then(|seat| {
                        seat.pointer().map(|pointer| {
                            let (_, x, y, _) = window.device_position(&pointer);
                            (x, y)
                        })
                    })
                })
                .unwrap_or((0, 0));
            let _ = drop_app.emit(
                "linux-file-drop",
                serde_json::json!({ "paths": paths, "x": x, "y": y }),
            );
        });
    });
    if let Err(error) = result {
        log::warn!("Failed to install Linux file-drop handler: {error}");
    }
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
fn shutdown_ssh_tunnels(app: &tauri::AppHandle) {
    if let Some(tunnels) = app.try_state::<ssh_tunnel::SshTunnelSupervisor>() {
        tunnels.shutdown();
    }
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
fn setup_runtime(app: &mut tauri::App) -> Result<(), Box<dyn std::error::Error>> {
    let core = initialize_core(app).map_err(std::io::Error::other)?;
    allow_project_assets(app.handle(), &core);
    app.manage(CoreRuntime(core.clone()));

    let services = core.clone();
    tauri::async_runtime::spawn(async move {
        if let Err(error) = jean_core::start_runtime_services(services).await {
            log::warn!("Failed to start shared runtime services: {error}");
        }
    });

    // Window materials: production config starts opaque (no sidebar effects).
    // Apply the saved window_vibrancy preference once prefs load. Default is
    // false so text stays sharp; vibrancy remains an explicit opt-in.
    let http = core.clone();
    let desktop_app = app.handle().clone();
    tauri::async_runtime::spawn(async move {
        let preferences = jean_core::http_server::dispatch::dispatch_command(
            &http,
            "load_preferences",
            Value::Object(Default::default()),
        )
        .await;
        let preferences = preferences.ok();
        let vibrancy = preferences
            .as_ref()
            .and_then(|value| value.get("window_vibrancy").and_then(Value::as_bool))
            .unwrap_or(false);
        if let Err(error) = desktop_commands::set_window_vibrancy(desktop_app, vibrancy).await {
            log::warn!("Failed to apply window vibrancy preference: {error}");
        }
        let should_start = preferences
            .as_ref()
            .and_then(|value| value.get("http_server_auto_start").and_then(Value::as_bool))
            .unwrap_or(false);
        if should_start {
            if let Err(error) = jean_core::start_http_server(http, None).await {
                log::warn!("Failed to auto-start HTTP server: {error}");
            }
        }
    });

    #[cfg(target_os = "linux")]
    {
        if let Some(window) = app.get_webview_window("main") {
            let _ = window.set_decorations(false);
        }
        install_linux_file_drop(app);
    }

    #[cfg(target_os = "macos")]
    {
        create_app_menu(app)?;
        install_menu_events(app);
    }

    // Recover from WebView2 process death on Windows (issue #575 — blank /
    // "invisible" window after the browser process exits). No-op elsewhere.
    platform::install_process_failed_recovery(app);

    let tunnel_dir = core
        .path()
        .app_data_dir()
        .map_err(std::io::Error::other)?
        .join("ssh-tunnel");
    app.manage(ssh_tunnel::SshTunnelSupervisor::new(
        app.handle().clone(),
        tunnel_dir,
    ));

    Ok(())
}

#[cfg(not(any(target_os = "ios", target_os = "android")))]
pub fn run() {
    // Product version must be the desktop package, not jean-core's library version.
    jean_core::set_app_version(env!("CARGO_PKG_VERSION"));

    // macOS GUI apps inherit a low open-file limit (usually 256). On Unix,
    // raise it when needed before starting Tauri so child processes inherit
    // the safer limit too; this helper is a no-op on Windows.
    jean_core::raise_fd_limit();

    if should_run_server() {
        let runtime =
            jean_core::build_tokio_runtime().expect("failed to create Jean server runtime");
        if let Err(error) = runtime.block_on(jean_core::run_server()) {
            // eprintln! panics if stderr is closed, which aborts under
            // `panic = "abort"` (issue #894). Ignore the write error instead.
            let _ = writeln!(std::io::stderr(), "Jean server failed: {error}");
            std::process::exit(1);
        }
        return;
    }

    #[cfg(target_os = "macos")]
    fix_macos_path();
    #[cfg(target_os = "linux")]
    jean_core::fix_linux_path();
    jean_core::add_fnm_node_to_path();

    // Must run before tauri::Builder creates the WebKitGTK webview.
    // Policy: DMABUF off by default; full software compositing is opt-in
    // via JEAN_SAFE_GRAPHICS=1 (see platform/linux_webkit.rs, issue #129).
    #[cfg(target_os = "linux")]
    platform::apply_linux_webkit_env();

    let log_targets = vec![
        tauri_plugin_log::Target::new(tauri_plugin_log::TargetKind::Stdout),
        tauri_plugin_log::Target::new(tauri_plugin_log::TargetKind::Webview),
        tauri_plugin_log::Target::new(tauri_plugin_log::TargetKind::LogDir { file_name: None }),
    ];

    // Jean's runtime (larger worker stacks) also runs Tauri's async tasks.
    // Leaked on purpose: the runtime must live as long as the app.
    let runtime: &'static tokio::runtime::Runtime = Box::leak(Box::new(
        jean_core::build_tokio_runtime().expect("failed to create Jean runtime"),
    ));
    tauri::async_runtime::set(runtime.handle().clone());

    tauri::Builder::default()
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(tauri_plugin_process::init())
        .plugin(
            tauri_plugin_log::Builder::new()
                .level(if cfg!(debug_assertions) {
                    log::LevelFilter::Debug
                } else {
                    log::LevelFilter::Info
                })
                .level_for("reqwest", log::LevelFilter::Warn)
                .targets(log_targets)
                .build(),
        )
        .plugin(tauri_plugin_fs::init())
        .plugin(tauri_plugin_persisted_scope::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_window_state::Builder::new().build())
        .setup(setup_runtime)
        .on_window_event(traffic_lights::on_window_event)
        .invoke_handler(tauri::generate_handler![
            traffic_lights::set_traffic_light_zoom,
            mobile_bootstrap::mobile_bootstrap_remotes,
            dispatch_core_command,
            desktop_commands::set_window_vibrancy,
            desktop_commands::send_native_notification,
            desktop_commands::read_clipboard_image,
            desktop_commands::write_clipboard_text,
            desktop_commands::read_clipboard_text,
            desktop_commands::save_dropped_image,
            desktop_commands::open_file_in_default_app,
            desktop_commands::open_worktree_in_finder,
            desktop_commands::open_log_directory,
            desktop_commands::open_project_worktrees_folder,
            desktop_commands::open_worktree_in_terminal,
            desktop_commands::open_worktree_in_editor,
            desktop_commands::open_project_on_github,
            desktop_commands::open_branch_on_github,
            desktop_commands::save_file_as,
            desktop_commands::start_http_server,
            desktop_commands::stop_http_server,
            desktop_commands::install_remote_jean_server,
            desktop_commands::list_ssh_config_hosts,
            desktop_commands::test_ssh_connection,
            ssh_tunnel::preview_ssh_host_key,
            ssh_tunnel::trust_ssh_host_key,
            ssh_tunnel::test_ssh_tunnel_auth,
            ssh_tunnel::start_ssh_tunnel,
            ssh_tunnel::stop_ssh_tunnel,
            ssh_tunnel::list_ssh_tunnel_status,
            ssh_tunnel::store_ssh_profile_secret,
            ssh_tunnel::delete_ssh_profile_secret,
            ssh_tunnel::load_ssh_profile_secrets,
            ssh_tunnel::ensure_ssh_preview_forward,
            ssh_tunnel::release_ssh_preview_forwards,
            browser::browser_create,
            browser::browser_navigate,
            browser::browser_back,
            browser::browser_forward,
            browser::browser_reload,
            browser::browser_stop,
            browser::browser_set_bounds,
            browser::browser_set_visible,
            browser::browser_set_focus,
            browser::browser_get_url,
            browser::browser_close,
            browser::browser_report_title,
            browser::browser_enable_grab,
            browser::browser_report_grab_context,
            browser::get_active_browser_tabs,
            browser::has_active_browser_tab,
        ])
        .build(tauri::generate_context!())
        .expect("error building Tauri application")
        .run(|app, event| match event {
            tauri::RunEvent::Exit => {
                shutdown_ssh_tunnels(app);
                jean_core::shutdown_runtime();
            }
            tauri::RunEvent::ExitRequested { api, .. } => {
                if jean_core::has_nonsurvivable_running_sessions() {
                    api.prevent_exit();
                    if let Some(window) = app.get_webview_window("main") {
                        let _ = window.hide();
                    }
                } else {
                    shutdown_ssh_tunnels(app);
                    jean_core::shutdown_runtime();
                }
            }
            #[cfg(target_os = "macos")]
            tauri::RunEvent::Reopen { .. } => {
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.show();
                    let _ = window.set_focus();
                }
            }
            _ => {}
        });
}
