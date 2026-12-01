use axum::{
    body::{Body, Bytes},
    extract::{
        ws::WebSocketUpgrade, ConnectInfo, DefaultBodyLimit, Path as AxumPath, Query, Request,
        State,
    },
    http::{header, HeaderMap, HeaderValue, StatusCode, Uri},
    middleware::{self, Next},
    response::{IntoResponse, Response},
    routing::{get, post},
    Json, Router,
};
use if_addrs::get_if_addrs;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::HashSet;
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr, SocketAddr};
use std::sync::Arc;
use tauri::AppHandle;
use tokio::sync::Mutex;
use tower_http::compression::CompressionLayer;
use tower_http::cors::{AllowOrigin, Any, CorsLayer};

use super::assets;
use super::auth;
use super::websocket::handle_ws_connection;
use super::EmitExt;
use super::WsBroadcaster;

/// Shared state for the Axum server.
#[derive(Clone)]
struct AppState {
    app: AppHandle,
    token: String,
    token_required: bool,
    localhost_only: bool,
    dist_path: std::path::PathBuf,
    sessions: Arc<super::session::WebSessions>,
    cookie_name: String,
}

/// Server handle for shutdown coordination.
pub struct HttpServerHandle {
    pub shutdown_tx: tokio::sync::oneshot::Sender<()>,
    pub port: u16,
    pub token: String,
    pub url: String,
    pub bind_host: String,
    pub localhost_only: bool,
    pub token_required: bool,
}

/// Status response for the HTTP server.
#[derive(Serialize, Clone)]
pub struct ServerStatus {
    pub running: bool,
    pub url: Option<String>,
    pub token: Option<String>,
    pub port: Option<u16>,
    pub bind_host: Option<String>,
    pub localhost_only: Option<bool>,
}

#[derive(Deserialize)]
struct WsAuth {
    token: Option<String>,
    /// Browser-provided selected project id. Overrides this client's
    /// `active_project_id` when the disk copy is stale. Used to scope the init
    /// payload to only the worktrees/sessions the user is currently viewing.
    selected_project: Option<String>,
    /// Browser or desktop client whose navigation snapshot should be restored.
    /// Absent or invalid ids do not fall back to another client's snapshot.
    #[serde(default, alias = "clientId")]
    client_id: Option<String>,
    /// `?download=true` makes file routes send `Content-Disposition: attachment`.
    #[serde(default)]
    download: bool,
}

/// `Content-Disposition` value that makes browsers save the file under its own name.
fn attachment_disposition(path: &std::path::Path) -> String {
    let name = path
        .file_name()
        .map(|name| name.to_string_lossy().into_owned())
        .unwrap_or_else(|| "download".to_string());
    let encoded: String = name
        .bytes()
        .map(|byte| match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'.' | b'-' | b'_' => {
                (byte as char).to_string()
            }
            _ => format!("%{byte:02X}"),
        })
        .collect();
    format!("attachment; filename*=UTF-8''{encoded}")
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct StartCommitJobRequest {
    job_id: String,
    worktree_path: String,
    custom_prompt: Option<String>,
    push: bool,
    remote: Option<String>,
    pr_number: Option<u32>,
    model: Option<String>,
    custom_profile_name: Option<String>,
    reasoning_effort: Option<String>,
    specific_files: Option<Vec<String>>,
}

fn selected_project_id_for_init(
    selected_project: Option<&str>,
    ui_state: Option<&crate::UIState>,
) -> Option<String> {
    selected_project
        .filter(|s| !s.is_empty())
        .map(|s| s.to_string())
        .or_else(|| {
            ui_state
                .and_then(|u| u.active_project_id.clone())
                .filter(|s| !s.is_empty())
        })
}

#[derive(Serialize, Clone)]
pub struct BindHostOption {
    pub host: String,
    pub label: String,
}

#[derive(Serialize, Deserialize, Clone)]
#[serde(rename_all = "camelCase")]
struct WebBuildInfo {
    web_build_id: String,
    app_version: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    git_sha: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    built_at: Option<String>,
}

impl Default for WebBuildInfo {
    fn default() -> Self {
        Self {
            web_build_id: env!("CARGO_PKG_VERSION").to_string(),
            app_version: env!("CARGO_PKG_VERSION").to_string(),
            git_sha: None,
            built_at: None,
        }
    }
}

async fn read_web_build_info(dist_path: &std::path::Path) -> WebBuildInfo {
    let path = dist_path.join("jean-build.json");
    match tokio::fs::read_to_string(&path).await {
        Ok(contents) => serde_json::from_str::<WebBuildInfo>(&contents).unwrap_or_else(|e| {
            log::warn!("Failed to parse {}: {e}", path.display());
            WebBuildInfo::default()
        }),
        Err(e) => {
            log::debug!("No filesystem web build info at {}: {e}", path.display());
            assets::get("jean-build.json")
                .and_then(|data| serde_json::from_slice::<WebBuildInfo>(&data).ok())
                .unwrap_or_default()
        }
    }
}

/// Resolve the dist directory path at runtime.
/// Checks multiple locations for development and production scenarios.
fn resolve_dist_path(app: &AppHandle) -> std::path::PathBuf {
    // Development: prefer local dist output first so `vite build --watch`
    // changes are served immediately instead of stale bundled resources.
    let dev_dist = std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../dist");
    if cfg!(debug_assertions) && dev_dist.exists() && dev_dist.join("index.html").exists() {
        log::info!("Serving frontend from dev dist: {}", dev_dist.display());
        return dev_dist;
    }

    // 1. Check if app has a resource dir with dist/ (bundled via resources config)
    if let Ok(resource_dir) = app.path().resource_dir() {
        log::info!("Resource dir: {}", resource_dir.display());

        let dist = resource_dir.join("dist");
        if dist.exists() && dist.join("index.html").exists() {
            log::info!("Serving frontend from resource dir: {}", dist.display());
            return dist;
        }

        // 1b. Check resource dir itself (flat resources on some platforms)
        if resource_dir.join("index.html").exists() {
            log::info!(
                "Serving frontend from resource dir (flat): {}",
                resource_dir.display()
            );
            return resource_dir;
        }
    }

    // 2. Fallback to local dist path (also used in release if needed)
    if dev_dist.exists() && dev_dist.join("index.html").exists() {
        log::info!("Serving frontend from dev dist: {}", dev_dist.display());
        return dev_dist;
    }

    // 3. Fallback: relative to executable
    if let Ok(exe) = std::env::current_exe() {
        if let Some(parent) = exe.parent() {
            let dist = parent.join("dist");
            if dist.exists() && dist.join("index.html").exists() {
                log::info!(
                    "Serving frontend from exe-relative dist: {}",
                    dist.display()
                );
                return dist;
            }
        }
    }

    // Last resort: return dev path even if it doesn't exist yet
    log::warn!(
        "No dist directory found with index.html, using dev path: {}",
        dev_dist.display()
    );
    dev_dist
}

/// Start the HTTP + WebSocket server.
pub async fn start_server(
    app: AppHandle,
    port: u16,
    token: String,
    bind_host: String,
    token_required: bool,
) -> Result<HttpServerHandle, String> {
    let bind_ip = parse_bind_ip(&bind_host)?;
    let localhost_only = bind_ip.is_loopback();

    // Resolve the dist directory at runtime for static file serving
    let dist_path = resolve_dist_path(&app);

    let addr = SocketAddr::new(bind_ip, port);
    let listener = tokio::net::TcpListener::bind(addr)
        .await
        .map_err(|e| format!("Failed to bind to {bind_host}:{port}: {e}"))?;

    let local_addr = listener
        .local_addr()
        .map_err(|e| format!("Failed to get local address: {e}"))?;

    let sessions_path = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?
        .join("web-sessions.json");

    let state = AppState {
        app: app.clone(),
        token: token.clone(),
        token_required,
        localhost_only,
        dist_path: dist_path.clone(),
        sessions: Arc::new(super::session::WebSessions::load(sessions_path)),
        cookie_name: super::session::cookie_name(local_addr.port()),
    };

    let cors = cors_layer_from_env();

    let protected = Router::new()
        .route("/ws", get(ws_handler))
        .route("/api/commit-jobs", post(start_commit_job_handler))
        .route(
            "/api/pasted-files",
            post(save_pasted_file_handler).layer(DefaultBodyLimit::max(crate::chat::MAX_FILE_SIZE)),
        )
        .route("/api/init", get(init_handler))
        .route("/api/version", get(version_handler))
        .route("/api/files/{*filepath}", get(file_handler))
        .route("/api/project-files/{*filepath}", get(project_file_handler))
        .route_layer(middleware::from_fn_with_state(state.clone(), require_auth));

    let router = Router::new()
        .route("/healthz", get(health_handler))
        .route("/readyz", get(ready_handler))
        .route("/api/auth", get(auth_handler))
        .route("/api/logout", post(logout_handler))
        .merge(protected)
        .fallback(get(static_handler))
        .layer(CompressionLayer::new().br(true).gzip(true))
        .layer(cors)
        .with_state(state);

    let url = format_http_url(&display_host_for_bind_ip(bind_ip), local_addr.port());

    let (shutdown_tx, shutdown_rx) = tokio::sync::oneshot::channel();
    let bind_host_for_log = bind_host.clone();

    // Enable WS broadcasting only while the server runs — otherwise every
    // emitted event pays serialization/replay-buffering cost for no clients.
    if let Some(ws) = app.try_state::<WsBroadcaster>() {
        ws.set_active(true);
    }

    // Spawn the server
    let app_for_shutdown = app.clone();
    tokio::spawn(async move {
        log::info!(
            "HTTP server listening on {local_addr} (bind_host: {bind_host_for_log}, localhost_only: {localhost_only})"
        );
        axum::serve(
            listener,
            router.into_make_service_with_connect_info::<SocketAddr>(),
        )
        .with_graceful_shutdown(async {
            let _ = shutdown_rx.await;
            log::info!("HTTP server shutting down");
        })
        .await
        .unwrap_or_else(|e| log::error!("HTTP server error: {e}"));
        if let Some(ws) = app_for_shutdown.try_state::<WsBroadcaster>() {
            ws.set_active(false);
        }
    });

    Ok(HttpServerHandle {
        shutdown_tx,
        port: local_addr.port(),
        token,
        url,
        bind_host,
        localhost_only,
        token_required,
    })
}

fn cors_layer_from_env() -> CorsLayer {
    let mut layer = CorsLayer::new().allow_methods(Any).allow_headers(Any);
    let raw = std::env::var("JEAN_ALLOWED_ORIGINS").unwrap_or_default();
    let origins = cors_origins(&raw);

    if raw.trim() == "*" {
        layer = layer.allow_origin(AllowOrigin::any());
    } else {
        layer = layer.allow_origin(AllowOrigin::list(origins));
    }

    layer
}

fn cors_origins(raw: &str) -> Vec<HeaderValue> {
    const NATIVE_CLIENT_ORIGINS: &[&str] = &[
        "tauri://localhost",
        "http://tauri.localhost",
        "https://tauri.localhost",
        "http://localhost:1420",
    ];

    raw.split(',')
        .map(str::trim)
        .filter(|origin| !origin.is_empty())
        .chain(NATIVE_CLIENT_ORIGINS.iter().copied())
        .filter_map(|origin| match HeaderValue::from_str(origin) {
            Ok(value) => Some(value),
            Err(e) => {
                log::warn!("Ignoring invalid JEAN_ALLOWED_ORIGINS entry '{origin}': {e}");
                None
            }
        })
        .collect()
}

async fn health_handler() -> Response {
    Json(serde_json::json!({ "ok": true })).into_response()
}

async fn ready_handler(State(state): State<AppState>) -> Response {
    let broadcaster_ready = state.app.try_state::<WsBroadcaster>().is_some();
    let status = if broadcaster_ready {
        StatusCode::OK
    } else {
        StatusCode::SERVICE_UNAVAILABLE
    };

    (
        status,
        Json(serde_json::json!({
            "ok": broadcaster_ready,
            "http": true,
            "websocket_broadcaster": broadcaster_ready,
        })),
    )
        .into_response()
}

/// WebSocket upgrade handler with token auth.
async fn ws_handler(ws: WebSocketUpgrade, State(state): State<AppState>) -> Response {
    // Get broadcast receiver for this client
    let broadcaster = state.app.try_state::<WsBroadcaster>();
    let event_rx = match broadcaster {
        Some(b) => b.subscribe(),
        None => {
            return (StatusCode::INTERNAL_SERVER_ERROR, "Server not initialized").into_response();
        }
    };

    let app = state.app.clone();
    ws.on_upgrade(move |socket| handle_ws_connection(socket, app, event_rx))
}

/// How a request proved access.
#[derive(Debug, PartialEq)]
enum AuthMethod {
    Token,
    Cookie,
}

fn unix_now() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|duration| duration.as_secs())
        .unwrap_or(0)
}

fn first_header_value(headers: &HeaderMap, name: &str) -> Option<String> {
    headers
        .get(name)?
        .to_str()
        .ok()?
        .split(',')
        .next()
        .map(|value| value.trim().to_ascii_lowercase())
        .filter(|value| !value.is_empty())
}

/// Whether a browser `Origin` may use cookie auth. Cookies are sent
/// automatically, so other sites must not be able to ride on them (CSRF and
/// cross-site WebSocket hijacking). A missing `Origin` is a same-origin GET or
/// a non-browser client.
fn origin_allows_cookie_auth(headers: &HeaderMap) -> bool {
    let Some(origin) = headers.get(header::ORIGIN).and_then(|v| v.to_str().ok()) else {
        return true;
    };
    let allowed_raw = std::env::var("JEAN_ALLOWED_ORIGINS").unwrap_or_default();
    if allowed_raw.trim() == "*"
        || allowed_raw
            .split(',')
            .any(|allowed| allowed.trim().trim_end_matches('/') == origin)
    {
        return true;
    }
    let Some(origin_host) = origin
        .split_once("://")
        .map(|(_, rest)| rest.trim_end_matches('/').to_ascii_lowercase())
        .filter(|host| !host.is_empty())
    else {
        return false;
    };
    first_header_value(headers, "host").as_deref() == Some(origin_host.as_str())
        || first_header_value(headers, "x-forwarded-host").as_deref() == Some(origin_host.as_str())
}

/// Check the access token (query or Bearer) or the session cookie.
fn authorize(
    state: &AppState,
    ip: IpAddr,
    headers: &HeaderMap,
    query_token: Option<&str>,
) -> Result<AuthMethod, Response> {
    if let Some(token) = token_from_query_or_bearer(query_token, headers) {
        let now = std::time::Instant::now();
        if state.sessions.is_rate_limited(ip, now) {
            return Err((StatusCode::TOO_MANY_REQUESTS, "Too many failed attempts").into_response());
        }
        if auth::validate_token(&token, &state.token) {
            return Ok(AuthMethod::Token);
        }
        state.sessions.record_failure(ip, now);
        return Err((StatusCode::UNAUTHORIZED, "Invalid token").into_response());
    }

    let session_valid = super::session::cookie_value(headers, &state.cookie_name)
        .is_some_and(|id| state.sessions.validate(&id, &state.token, unix_now()));
    if !session_valid {
        return Err((StatusCode::UNAUTHORIZED, "Invalid token").into_response());
    }
    if !origin_allows_cookie_auth(headers) {
        return Err((StatusCode::FORBIDDEN, "Origin not allowed").into_response());
    }
    Ok(AuthMethod::Cookie)
}

fn query_token(uri: &Uri) -> Option<String> {
    Query::<WsAuth>::try_from_uri(uri).ok()?.0.token
}

async fn require_auth(
    State(state): State<AppState>,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    request: Request,
    next: Next,
) -> Response {
    if state.token_required {
        let token = query_token(request.uri());
        if let Err(response) = authorize(&state, peer.ip(), request.headers(), token.as_deref()) {
            return response;
        }
    }
    next.run(request).await
}

fn with_cookie(mut response: Response, cookie: &str) -> Response {
    if let Ok(value) = HeaderValue::from_str(cookie) {
        response.headers_mut().append(header::SET_COOKIE, value);
    }
    response
        .headers_mut()
        .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
    response
}

/// Sign-in endpoint. A valid access token starts a cookie session for
/// same-origin browsers; a valid cookie keeps the browser signed in.
/// Returns 200 with { ok: true }, or 401/429 with { ok: false, error }.
async fn auth_handler(
    headers: HeaderMap,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    Query(params): Query<WsAuth>,
    State(state): State<AppState>,
) -> Response {
    let build_info = read_web_build_info(&state.dist_path).await;
    let ok_body = || {
        Json(serde_json::json!({
            "ok": true,
            "token_required": state.token_required,
            "webBuildId": build_info.web_build_id,
            "appVersion": build_info.app_version,
        }))
        .into_response()
    };

    if !state.token_required {
        return ok_body();
    }

    match authorize(&state, peer.ip(), &headers, params.token.as_deref()) {
        // Cross-origin clients (the desktop app's remote connections) keep
        // using the token and cannot use a SameSite cookie, so no session.
        Ok(AuthMethod::Token) if origin_allows_cookie_auth(&headers) => {
            let id = state.sessions.create(&state.token, unix_now());
            with_cookie(
                ok_body(),
                &super::session::session_cookie(&state.cookie_name, &id),
            )
        }
        Ok(AuthMethod::Token) => ok_body(),
        Ok(AuthMethod::Cookie) => {
            // Refresh the cookie's Max-Age; the server-side expiry slides too.
            let id = super::session::cookie_value(&headers, &state.cookie_name).unwrap_or_default();
            with_cookie(
                ok_body(),
                &super::session::session_cookie(&state.cookie_name, &id),
            )
        }
        Err(response) => {
            let status = response.status();
            let error = if status == StatusCode::TOO_MANY_REQUESTS {
                "Too many failed attempts. Wait a minute and try again."
            } else if status == StatusCode::FORBIDDEN {
                "Origin not allowed"
            } else {
                "Invalid token"
            };
            (
                status,
                Json(serde_json::json!({ "ok": false, "error": error })),
            )
                .into_response()
        }
    }
}

/// Sign this browser out: revoke its session and clear the cookie.
async fn logout_handler(headers: HeaderMap, State(state): State<AppState>) -> Response {
    if !origin_allows_cookie_auth(&headers) {
        return (StatusCode::FORBIDDEN, "Origin not allowed").into_response();
    }
    if let Some(id) = super::session::cookie_value(&headers, &state.cookie_name) {
        state.sessions.revoke(&id);
    }
    with_cookie(
        StatusCode::NO_CONTENT.into_response(),
        &super::session::expired_cookie(&state.cookie_name),
    )
}

async fn start_commit_job_handler(
    State(state): State<AppState>,
    Json(request): Json<StartCommitJobRequest>,
) -> Response {
    match crate::projects::start_commit_job(
        state.app,
        request.worktree_path,
        request.custom_prompt,
        request.push,
        request.remote,
        request.pr_number,
        request.model,
        request.custom_profile_name,
        request.reasoning_effort,
        request.specific_files,
        Some(request.job_id),
    )
    .await
    {
        Ok(result) => (StatusCode::ACCEPTED, Json(result)).into_response(),
        Err(error) => (StatusCode::CONFLICT, error).into_response(),
    }
}

#[derive(Deserialize)]
struct SavePastedFileQuery {
    token: Option<String>,
    filename: String,
}

/// Save a raw file upload. Large attachments use this route instead of the
/// WebSocket, because one base64 WS message over 16 MiB closes the socket.
async fn save_pasted_file_handler(
    Query(params): Query<SavePastedFileQuery>,
    State(state): State<AppState>,
    body: Bytes,
) -> Response {
    match crate::chat::save_pasted_file_bytes(&state.app, &body, &params.filename) {
        Ok(result) => Json(result).into_response(),
        Err(error) => (StatusCode::BAD_REQUEST, error).into_response(),
    }
}

async fn version_handler(State(state): State<AppState>) -> Response {
    Json(read_web_build_info(&state.dist_path).await).into_response()
}

/// Maximum number of chat messages loaded per active session at init.
/// Older messages are fetched on-demand via `load_older_session_messages`
/// when the user scrolls up in the chat window.
const INIT_MESSAGE_WINDOW: usize = 50;

/// Maximum number of buffered WebSocket events replayed per focused running
/// session at init. Plenty to reconstruct an in-flight turn; full stream
/// continues over the WebSocket connection.
const INIT_REPLAY_EVENT_CAP: usize = 200;

type WorktreesByProject = std::collections::HashMap<String, Vec<crate::projects::types::Worktree>>;
type SessionsByWorktree = std::collections::HashMap<String, crate::chat::types::WorktreeSessions>;

/// Load windowed chat history for focused sessions that belong to the given
/// worktrees. Runs independently of session-list loading so init can overlap both.
async fn load_active_sessions_windowed(
    app: AppHandle,
    worktrees: &[crate::projects::types::Worktree],
    active_session_ids: &std::collections::HashMap<String, String>,
) -> std::collections::HashMap<String, crate::chat::types::Session> {
    if active_session_ids.is_empty() || worktrees.is_empty() {
        return std::collections::HashMap::new();
    }

    let worktree_map: std::collections::HashMap<&str, &crate::projects::types::Worktree> =
        worktrees.iter().map(|wt| (wt.id.as_str(), wt)).collect();

    let session_futures: Vec<_> = active_session_ids
        .iter()
        .filter_map(|(worktree_id, session_id)| {
            worktree_map.get(worktree_id.as_str()).map(|wt| {
                let app = app.clone();
                let wt_id = worktree_id.clone();
                let wt_path = wt.path.clone();
                let sess_id = session_id.clone();
                async move {
                    match crate::chat::get_session(
                        app,
                        wt_id,
                        wt_path,
                        sess_id.clone(),
                        Some(INIT_MESSAGE_WINDOW),
                    )
                    .await
                    {
                        Ok(session) => Some((sess_id, session)),
                        Err(e) => {
                            log::warn!("Failed to load active session {sess_id}: {e}");
                            None
                        }
                    }
                }
            })
        })
        .collect();

    futures_util::future::join_all(session_futures)
        .await
        .into_iter()
        .flatten()
        .collect()
}

/// Initial data endpoint. Returns only the data needed to render the view the
/// user lands on (project list + currently-selected project's worktrees +
/// windowed messages for the focused session). Additional data is lazy-loaded
/// by the frontend via TanStack Query hooks when the user navigates.
async fn init_handler(Query(params): Query<WsAuth>, State(state): State<AppState>) -> Response {
    // The desktop app can serve a client while its startup pass still runs.
    // Sessions read before run recovery would show a crashed run as running.
    if let Err(e) = crate::chat::startup_scan::finished(&state.app).await {
        log::warn!("Startup session pass unavailable for /api/init: {e}");
    }

    // Fetch base (always-included) data in parallel
    let client_id = params.client_id.clone();
    let (projects_result, preferences_result, ui_state_result) = tokio::join!(
        crate::projects::list_projects(state.app.clone()),
        crate::load_preferences(state.app.clone()),
        crate::load_ui_state_for_init(state.app.clone(), client_id.clone()),
    );

    let mut response = serde_json::json!({});
    let build_info = read_web_build_info(&state.dist_path).await;
    response["webBuildId"] = Value::String(build_info.web_build_id.clone());
    response["appVersion"] = Value::String(build_info.app_version.clone());
    response["serverPlatform"] = Value::String(crate::server_platform_name().to_string());
    response["nativeOpenAllowed"] = Value::Bool(crate::platform::native_open_allowed());
    if let Ok(name) = std::env::var("JEAN_SERVER_NAME") {
        let name = name.trim();
        if !name.is_empty() {
            response["serverName"] = Value::String(name.to_string());
        }
    }

    let projects_load_failed = projects_result.is_err();
    let projects = match projects_result {
        Ok(projects) => projects,
        Err(e) => {
            log::error!("Failed to load projects for /api/init: {e}");
            vec![]
        }
    };

    let mut ui_state = match &ui_state_result {
        Ok(ui_state) => Some(ui_state.clone()),
        Err(_) => None,
    };

    // Resolve the "focused" project to scope the payload around.
    // Priority: browser override query param > ui_state.active_project_id.
    // Fall back to active_worktree_id's parent project if no active_project_id.
    let selected_project_id: Option<String> =
        selected_project_id_for_init(params.selected_project.as_deref(), ui_state.as_ref());

    // Validate the selected project exists and is a real project (not a folder).
    let selected_project = selected_project_id.as_deref().and_then(|id| {
        projects
            .iter()
            .find(|p| p.project.id == id && !p.project.is_folder)
    });

    // Fetch worktrees first (cheap JSON read), then overlap session lists with
    // windowed active-session messages so /api/init is one parallel disk phase.
    // Other projects stay lazy-loaded by the frontend on navigation.
    let (worktrees_by_project, sessions_by_worktree, mut active_sessions): (
        WorktreesByProject,
        SessionsByWorktree,
        std::collections::HashMap<String, crate::chat::types::Session>,
    ) = if let Some(project) = selected_project {
        let project_id = project.project.id.clone();
        let worktrees = crate::projects::list_worktrees(state.app.clone(), project_id.clone())
            .await
            .unwrap_or_default();

        let active_ids = ui_state
            .as_ref()
            .map(|ui| ui.active_session_ids.clone())
            .unwrap_or_default();

        let sessions_future = {
            let app = state.app.clone();
            let worktrees = worktrees.clone();
            async move {
                let futures: Vec<_> =
                    worktrees
                        .into_iter()
                        .map(|wt| {
                            let app = app.clone();
                            async move {
                                let worktree_id = wt.id.clone();
                                let sessions = crate::chat::get_sessions(
                                    app,
                                    worktree_id.clone(),
                                    wt.path,
                                    Some(true),
                                )
                                .await
                                .unwrap_or_else(|_| crate::chat::types::WorktreeSessions {
                                    worktree_id: worktree_id.clone(),
                                    sessions: vec![],
                                    active_session_id: None,
                                    default_model: None,
                                    version: 2,
                                    branch_naming_completed: false,
                                    deleted_session_activity_at: None,
                                });
                                (worktree_id, sessions)
                            }
                        })
                        .collect();
                futures_util::future::join_all(futures)
                    .await
                    .into_iter()
                    .collect::<SessionsByWorktree>()
            }
        };

        let active_future =
            load_active_sessions_windowed(state.app.clone(), &worktrees, &active_ids);

        let (sessions_by_worktree, active_sessions) = tokio::join!(sessions_future, active_future);

        let mut worktrees_by_project = std::collections::HashMap::new();
        worktrees_by_project.insert(project_id, worktrees);
        (worktrees_by_project, sessions_by_worktree, active_sessions)
    } else {
        (
            std::collections::HashMap::new(),
            std::collections::HashMap::new(),
            std::collections::HashMap::new(),
        )
    };

    // Only worktrees in the selected project are "known" for validation/cleanup.
    // Entries in ui_state.active_session_ids for worktrees outside this scope
    // are left untouched — we don't have the data to judge them.
    let is_active_session_valid = |worktree_id: &str, session_id: &str| {
        sessions_by_worktree
            .get(worktree_id)
            .map(|ws| {
                ws.sessions
                    .iter()
                    .any(|s| s.id == session_id && s.archived_at.is_none())
            })
            .unwrap_or(false)
    };
    let is_worktree_in_scope = |worktree_id: &str| sessions_by_worktree.contains_key(worktree_id);

    let mut cleaned_active_sessions: Vec<(String, Option<String>)> = Vec::new();

    // Clean up stale active_session_ids that reference deleted/archived sessions.
    // Only operates on worktrees inside the selected project's scope (where
    // we have authoritative session data). Out-of-scope entries are preserved.
    if let Some(ref mut ui) = ui_state {
        let stale_keys: Vec<String> = ui
            .active_session_ids
            .iter()
            .filter(|(worktree_id, session_id)| {
                is_worktree_in_scope(worktree_id)
                    && !is_active_session_valid(worktree_id, session_id)
            })
            .map(|(k, _)| k.clone())
            .collect();

        for worktree_id in stale_keys {
            let old_id = ui.active_session_ids.remove(&worktree_id);
            // Drop the invalid windowed payload if we raced it with session lists.
            if let Some(ref stale_id) = old_id {
                active_sessions.remove(stale_id);
            }
            let fallback_session_id = sessions_by_worktree
                .get(&worktree_id)
                .and_then(|ws| ws.sessions.iter().find(|s| s.archived_at.is_none()))
                .map(|fallback| fallback.id.clone());

            if let Some(ref fallback_id) = fallback_session_id {
                log::info!(
                    "Replacing stale active session {} with {} for worktree {worktree_id}",
                    old_id.as_deref().unwrap_or("?"),
                    fallback_id
                );
                ui.active_session_ids
                    .insert(worktree_id.clone(), fallback_id.clone());
            } else {
                log::info!(
                    "Removed stale active session {} for worktree {worktree_id} (no fallback)",
                    old_id.as_deref().unwrap_or("?")
                );
            }

            cleaned_active_sessions.push((worktree_id, fallback_session_id));
        }
    }

    // If cleanup replaced a stale id with a fallback, load that session now
    // (uncommon path — only when the focused session was deleted/archived).
    if !cleaned_active_sessions.is_empty() {
        let worktree_map: std::collections::HashMap<&str, &crate::projects::types::Worktree> =
            worktrees_by_project
                .values()
                .flat_map(|wts| wts.iter())
                .map(|wt| (wt.id.as_str(), wt))
                .collect();

        let fallback_futures: Vec<_> = cleaned_active_sessions
            .iter()
            .filter_map(|(worktree_id, fallback_id)| {
                let session_id = fallback_id.as_ref()?;
                let wt = worktree_map.get(worktree_id.as_str())?;
                let app = state.app.clone();
                let wt_path = wt.path.clone();
                let sess_id = session_id.clone();
                let wt_id = worktree_id.clone();
                Some(async move {
                    match crate::chat::get_session(
                        app,
                        wt_id,
                        wt_path,
                        sess_id.clone(),
                        Some(INIT_MESSAGE_WINDOW),
                    )
                    .await
                    {
                        Ok(session) => Some((sess_id, session)),
                        Err(e) => {
                            log::warn!("Failed to load fallback active session {sess_id}: {e}");
                            None
                        }
                    }
                })
            })
            .collect();

        for (sess_id, session) in futures_util::future::join_all(fallback_futures)
            .await
            .into_iter()
            .flatten()
        {
            active_sessions.insert(sess_id, session);
        }

        if let Some(client_id) = client_id.filter(|id| !id.trim().is_empty()) {
            match crate::load_ui_state(state.app.clone(), client_id.clone()).await {
                Ok(mut latest_ui_state) => {
                    let mut persisted_cleanup = false;

                    for (worktree_id, fallback_session_id) in &cleaned_active_sessions {
                        let should_update = latest_ui_state
                            .active_session_ids
                            .get(worktree_id)
                            .map(|session_id| !is_active_session_valid(worktree_id, session_id))
                            .unwrap_or(false);

                        if !should_update {
                            continue;
                        }

                        persisted_cleanup = true;

                        if let Some(fallback_id) = fallback_session_id {
                            latest_ui_state
                                .active_session_ids
                                .insert(worktree_id.clone(), fallback_id.clone());
                        } else {
                            latest_ui_state.active_session_ids.remove(worktree_id);
                        }
                    }

                    if persisted_cleanup {
                        if let Err(e) =
                            crate::save_ui_state(state.app.clone(), client_id, latest_ui_state)
                                .await
                        {
                            log::error!("Failed to persist cleaned ui_state for /api/init: {e}");
                        } else if let Err(e) = state.app.emit_all(
                            "cache:invalidate",
                            &serde_json::json!({ "keys": ["ui-state"] }),
                        ) {
                            log::error!(
                                "Failed to emit cache:invalidate after ui_state cleanup: {e}"
                            );
                        }
                    }
                }
                Err(e) => {
                    log::error!(
                        "Failed to reload ui_state before persisting cleanup for /api/init: {e}"
                    );
                }
            }
        }
    }

    // Do not serialize a failed project load as an empty list. Omitting the key
    // lets the frontend run its normal list_projects query and surface the
    // storage error instead of presenting data corruption as an empty account.
    if !projects_load_failed {
        if let Ok(val) = serde_json::to_value(&projects) {
            response["projects"] = val;
        }
    }

    // Only emit worktrees/sessions keys when we actually have data.
    // Frontend checks `if (data.worktreesByProject)` etc. — omitting the key
    // signals lazy-load via TanStack Query hooks.
    if !worktrees_by_project.is_empty() {
        if let Ok(val) = serde_json::to_value(&worktrees_by_project) {
            response["worktreesByProject"] = val;
        }
    }

    if !sessions_by_worktree.is_empty() {
        if let Ok(val) = serde_json::to_value(&sessions_by_worktree) {
            response["sessionsByWorktree"] = val;
        }
    }

    if !active_sessions.is_empty() {
        if let Ok(val) = serde_json::to_value(&active_sessions) {
            response["activeSessions"] = val;
        }
    }

    if let Ok(app_data_dir) = state.app.path().app_data_dir() {
        response["appDataDir"] = Value::String(app_data_dir.to_string_lossy().to_string());
    }

    match preferences_result {
        Ok(preferences) => {
            if let Ok(val) = serde_json::to_value(&preferences) {
                response["preferences"] = val;
            }
        }
        Err(e) => {
            log::error!("Failed to load preferences for /api/init: {e}");
            response["preferences"] = Value::Null;
        }
    }

    let run_states = crate::chat::get_run_states(state.app.clone(), None)
        .await
        .unwrap_or_else(|e| {
            log::error!("Failed to load run states for /api/init: {e}");
            Vec::new()
        });
    response["runStates"] = serde_json::to_value(&run_states).unwrap_or_default();
    let running_sessions: Vec<String> = run_states
        .iter()
        .filter(|run_state| run_state.actively_managed)
        .map(|run_state| run_state.session_id.clone())
        .collect();

    // Replay events: only for running sessions that are also focused (in
    // active_sessions), capped at the last N events per session. The WebSocket
    // fresh WebSocket continues to stream the live event flow.
    if !running_sessions.is_empty() && !active_sessions.is_empty() {
        let focused: std::collections::HashSet<&String> = running_sessions
            .iter()
            .filter(|id| active_sessions.contains_key(id.as_str()))
            .collect();

        if !focused.is_empty() {
            let mut replay_events: Vec<Value> = state
                .app
                .try_state::<WsBroadcaster>()
                .map(|broadcaster| {
                    let mut events: Vec<Value> = focused
                        .iter()
                        .flat_map(|session_id| {
                            let buffered = broadcaster.replay_events(session_id, 0);
                            let start = buffered.len().saturating_sub(INIT_REPLAY_EVENT_CAP);
                            buffered[start..].to_vec()
                        })
                        .filter_map(|(_, json)| serde_json::from_str::<Value>(&json).ok())
                        .collect();
                    events.sort_by_key(|event| {
                        event
                            .get("seq")
                            .and_then(|seq| seq.as_u64())
                            .unwrap_or_default()
                    });
                    events
                })
                .unwrap_or_default();

            replay_events.dedup_by(|a, b| {
                a.get("seq").and_then(|seq| seq.as_u64())
                    == b.get("seq").and_then(|seq| seq.as_u64())
            });

            if !replay_events.is_empty() {
                response["replayEvents"] = Value::Array(replay_events);
            }
        }
    }

    match ui_state {
        Some(cleaned_ui) => {
            if let Ok(val) = serde_json::to_value(&cleaned_ui) {
                response["uiState"] = val;
            }
        }
        None => {
            if let Err(e) = &ui_state_result {
                log::error!("Failed to load ui_state for /api/init: {e}");
            }
            response["uiState"] = Value::Null;
        }
    }

    Json(response).into_response()
}

/// Guess MIME type from file extension.
fn mime_from_extension(path: &std::path::Path) -> &'static str {
    match path.extension().and_then(|e| e.to_str()) {
        Some("jpg" | "jpeg") => "image/jpeg",
        Some("png") => "image/png",
        Some("gif") => "image/gif",
        Some("webp") => "image/webp",
        Some("svg") => "image/svg+xml",
        Some("txt") => "text/plain; charset=utf-8",
        Some("json") => "application/json",
        Some("md") => "text/markdown; charset=utf-8",
        _ => "application/octet-stream",
    }
}

/// Serve files from the app data directory (authenticated).
/// Used by the web view to load images, avatars, and other assets
/// that Tauri's asset:// protocol would serve in native mode.
async fn file_handler(
    AxumPath(filepath): AxumPath<String>,
    State(state): State<AppState>,
) -> Response {
    // Resolve app data directory
    let app_data_dir = match state.app.path().app_data_dir() {
        Ok(dir) => dir,
        Err(_) => {
            return (
                StatusCode::INTERNAL_SERVER_ERROR,
                "Cannot resolve app data dir",
            )
                .into_response()
        }
    };

    // Axum wildcard captures include a leading slash. Treat ordinary wildcard
    // values as app-data-relative, while accepting persisted absolute paths
    // only when they already point inside this app-data directory.
    let requested = resolve_app_data_file_path(&app_data_dir, &filepath);
    let canonical = match requested.canonicalize() {
        Ok(p) => p,
        Err(_) => return (StatusCode::NOT_FOUND, "File not found").into_response(),
    };

    // Security: ensure path is within app data dir (prevents traversal)
    let canonical_base = match app_data_dir.canonicalize() {
        Ok(p) => p,
        Err(_) => {
            return (StatusCode::INTERNAL_SERVER_ERROR, "Cannot resolve base dir").into_response()
        }
    };
    if !canonical.starts_with(&canonical_base) {
        return (StatusCode::FORBIDDEN, "Access denied").into_response();
    }

    // Only serve files, not directories
    if !canonical.is_file() {
        return (StatusCode::NOT_FOUND, "Not a file").into_response();
    }

    // Read and serve the file
    let mime = mime_from_extension(&canonical);
    match tokio::fs::read(&canonical).await {
        Ok(bytes) => Response::builder()
            .header("Content-Type", mime)
            .header("Cache-Control", "private, max-age=3600")
            .body(axum::body::Body::from(bytes))
            .unwrap()
            .into_response(),
        Err(_) => (StatusCode::NOT_FOUND, "Cannot read file").into_response(),
    }
}

fn resolve_app_data_file_path(
    app_data_dir: &std::path::Path,
    filepath: &str,
) -> std::path::PathBuf {
    let candidate = std::path::Path::new(filepath);
    if candidate.starts_with(app_data_dir) {
        candidate.to_path_buf()
    } else {
        app_data_dir.join(filepath.trim_start_matches(['/', '\\']))
    }
}

fn canonicalize_known_project_roots(app: &AppHandle) -> Result<Vec<std::path::PathBuf>, Response> {
    let data = crate::projects::storage::load_projects_data(app).map_err(|e| {
        log::warn!("Failed to load projects for project file request: {e}");
        (StatusCode::INTERNAL_SERVER_ERROR, "Cannot load projects").into_response()
    })?;

    let mut roots = Vec::new();
    for project in data.projects {
        if project.is_folder || project.path.is_empty() {
            continue;
        }
        if let Ok(path) = std::path::Path::new(&project.path).canonicalize() {
            roots.push(path);
        }
    }
    for worktree in data.worktrees {
        if let Ok(path) = std::path::Path::new(&worktree.path).canonicalize() {
            roots.push(path);
        }
    }

    Ok(roots)
}

fn path_is_in_known_roots(path: &std::path::Path, roots: &[std::path::PathBuf]) -> bool {
    roots.iter().any(|root| path.starts_with(root))
}

/// Serve files from known project/worktree directories (authenticated).
/// Used by browser-mode clients for auto-detected project avatars, matching
/// the native asset protocol's project directory allowlist. With
/// `?download=true`, any absolute file path is allowed.
async fn project_file_handler(
    AxumPath(filepath): AxumPath<String>,
    Query(params): Query<WsAuth>,
    State(state): State<AppState>,
) -> Response {
    let requested = std::path::PathBuf::from(&filepath);
    if !requested.is_absolute() {
        return (StatusCode::BAD_REQUEST, "Expected absolute file path").into_response();
    }

    let canonical = match requested.canonicalize() {
        Ok(path) => path,
        Err(_) => return (StatusCode::NOT_FOUND, "File not found").into_response(),
    };
    if !canonical.is_file() {
        return (StatusCode::NOT_FOUND, "Not a file").into_response();
    }

    // Explicit downloads may read any file: web access users already have full
    // server access (terminals, agents). Previews stay limited to projects.
    if !params.download {
        let roots = match canonicalize_known_project_roots(&state.app) {
            Ok(roots) => roots,
            Err(response) => return response,
        };
        if !path_is_in_known_roots(&canonical, &roots) {
            return (StatusCode::FORBIDDEN, "Access denied").into_response();
        }
    }

    let mime = mime_from_extension(&canonical);
    match tokio::fs::read(&canonical).await {
        Ok(bytes) => {
            let mut builder = Response::builder()
                .header("Content-Type", mime)
                .header("Cache-Control", "private, max-age=3600");
            if params.download {
                builder = builder.header("Content-Disposition", attachment_disposition(&canonical));
            }
            builder.body(Body::from(bytes)).unwrap().into_response()
        }
        Err(_) => (StatusCode::NOT_FOUND, "Cannot read file").into_response(),
    }
}

fn static_mime_from_extension(path: &std::path::Path) -> &'static str {
    match path.extension().and_then(|e| e.to_str()) {
        Some("html") => "text/html; charset=utf-8",
        Some("js" | "mjs") => "text/javascript; charset=utf-8",
        Some("css") => "text/css; charset=utf-8",
        Some("json" | "map") => "application/json; charset=utf-8",
        Some("svg") => "image/svg+xml",
        Some("png") => "image/png",
        Some("jpg" | "jpeg") => "image/jpeg",
        Some("webp") => "image/webp",
        Some("ico") => "image/x-icon",
        Some("woff") => "font/woff",
        Some("woff2") => "font/woff2",
        _ => "application/octet-stream",
    }
}

async fn static_handler(uri: Uri, State(state): State<AppState>) -> Response {
    let raw_path = uri.path().trim_start_matches('/');
    if raw_path.split('/').any(|part| part == "..") {
        return (StatusCode::FORBIDDEN, "Access denied").into_response();
    }

    if let Some(response) = try_static_filesystem_response(raw_path, &state.dist_path).await {
        return response;
    }

    embedded_static_response(raw_path)
}

async fn try_static_filesystem_response(
    raw_path: &str,
    dist_path: &std::path::Path,
) -> Option<Response> {
    let index_path = dist_path.join("index.html");
    let requested_path = if raw_path.is_empty() {
        index_path.clone()
    } else {
        dist_path.join(raw_path)
    };

    let path = match tokio::fs::metadata(&requested_path).await {
        Ok(metadata) if metadata.is_file() => requested_path,
        Ok(metadata) if metadata.is_dir() => requested_path.join("index.html"),
        _ => index_path.clone(),
    };

    let canonical_base = match tokio::fs::canonicalize(dist_path).await {
        Ok(path) => path,
        Err(_) => return None,
    };
    let canonical_path = match tokio::fs::canonicalize(&path).await {
        Ok(path) => path,
        Err(_) => return None,
    };
    if !canonical_path.starts_with(&canonical_base) {
        return Some((StatusCode::FORBIDDEN, "Access denied").into_response());
    }

    let bytes = match tokio::fs::read(&canonical_path).await {
        Ok(bytes) => bytes,
        Err(_) => return None,
    };

    let canonical_index = index_path.canonicalize().unwrap_or(index_path);
    let relative_path = if canonical_path == canonical_index {
        "index.html".to_string()
    } else {
        canonical_path
            .strip_prefix(&canonical_base)
            .map(|p| p.to_string_lossy().replace('\\', "/"))
            .unwrap_or_default()
    };
    let cache_control = static_cache_control(&relative_path);

    Some(
        Response::builder()
            .header(
                header::CONTENT_TYPE,
                static_mime_from_extension(&canonical_path),
            )
            .header(header::CACHE_CONTROL, cache_control)
            .body(Body::from(bytes))
            .unwrap()
            .into_response(),
    )
}

/// Only Vite's content-hashed files under `assets/` are safe to cache forever.
/// Unhashed public files (icons, logo, wasm) keep the same URL across releases,
/// so they must revalidate or clients (e.g. iOS home screen icons) keep stale copies.
fn static_cache_control(relative_path: &str) -> &'static str {
    if relative_path == "index.html" || relative_path == "jean-build.json" {
        "no-store"
    } else if relative_path.starts_with("assets/") {
        "public, max-age=31536000, immutable"
    } else {
        "no-cache"
    }
}

fn embedded_asset_path_for_request(raw_path: &str) -> &str {
    if raw_path.is_empty() || !raw_path.contains('.') {
        "index.html"
    } else {
        raw_path
    }
}

fn embedded_static_response(raw_path: &str) -> Response {
    let asset_path = embedded_asset_path_for_request(raw_path);
    let data = assets::get(asset_path).or_else(|| assets::get("index.html"));

    let Some(data) = data else {
        return (
            StatusCode::NOT_FOUND,
            "Frontend assets not found. Run `bun run build` before building jean-server.",
        )
            .into_response();
    };

    let cache_control = static_cache_control(asset_path);

    Response::builder()
        .header(
            header::CONTENT_TYPE,
            static_mime_from_extension(std::path::Path::new(asset_path)),
        )
        .header(header::CACHE_CONTROL, cache_control)
        .body(Body::from(data.into_owned()))
        .unwrap()
}

fn parse_bind_ip(host: &str) -> Result<IpAddr, String> {
    let trimmed = host.trim();
    if trimmed.is_empty() {
        return Err("Bind address cannot be empty".to_string());
    }

    if trimmed.eq_ignore_ascii_case("localhost") {
        return Ok(IpAddr::V4(Ipv4Addr::LOCALHOST));
    }

    trimmed
        .parse::<IpAddr>()
        .map_err(|_| format!("Invalid bind address '{trimmed}'. Use an IP address or 'localhost'"))
}

pub(crate) fn validate_bind_host(host: &str) -> Result<String, String> {
    let trimmed = host.trim();
    parse_bind_ip(trimmed)?;

    if trimmed.eq_ignore_ascii_case("localhost") {
        Ok("localhost".to_string())
    } else {
        Ok(trimmed.to_string())
    }
}

fn display_host_for_bind_ip(bind_ip: IpAddr) -> String {
    display_ip_for_bind_ip_with_candidates(
        bind_ip,
        get_if_addrs()
            .into_iter()
            .flatten()
            .map(|interface| interface.ip()),
    )
    .to_string()
}

fn display_ip_for_bind_ip_with_candidates(
    bind_ip: IpAddr,
    candidates: impl IntoIterator<Item = IpAddr>,
) -> IpAddr {
    if !bind_ip.is_unspecified() {
        return bind_ip;
    }

    let mut ipv4_candidate = None;
    let mut ipv6_candidate = None;

    for ip in candidates {
        if !is_displayable_bind_ip_candidate(ip) {
            continue;
        }

        match ip {
            IpAddr::V4(_) if ipv4_candidate.is_none() => ipv4_candidate = Some(ip),
            IpAddr::V6(_) if ipv6_candidate.is_none() => ipv6_candidate = Some(ip),
            _ => {}
        }
    }

    match bind_ip {
        IpAddr::V4(_) => ipv4_candidate.unwrap_or(IpAddr::V4(Ipv4Addr::LOCALHOST)),
        IpAddr::V6(_) => ipv6_candidate
            .or(ipv4_candidate)
            .unwrap_or(IpAddr::V6(Ipv6Addr::LOCALHOST)),
    }
}

fn is_displayable_bind_ip_candidate(ip: IpAddr) -> bool {
    if ip.is_loopback() || ip.is_unspecified() || ip.is_multicast() {
        return false;
    }

    !matches!(ip, IpAddr::V6(v6) if v6.is_unicast_link_local())
}

fn format_http_url(host: &str, port: u16) -> String {
    if host.contains(':') && !host.starts_with('[') {
        format!("http://[{host}]:{port}")
    } else {
        format!("http://{host}:{port}")
    }
}

fn token_from_query_or_bearer(query_token: Option<&str>, headers: &HeaderMap) -> Option<String> {
    if let Some(token) = query_token.filter(|token| !token.is_empty()) {
        return Some(token.to_string());
    }

    let value = headers.get(header::AUTHORIZATION)?.to_str().ok()?.trim();
    value
        .strip_prefix("Bearer ")
        .or_else(|| value.strip_prefix("bearer "))
        .map(str::trim)
        .filter(|token| !token.is_empty())
        .map(ToOwned::to_owned)
}

pub fn list_bind_host_options() -> Vec<BindHostOption> {
    let mut seen = HashSet::from([
        "127.0.0.1".to_string(),
        "0.0.0.0".to_string(),
        "::1".to_string(),
        "::".to_string(),
    ]);
    let mut options = vec![
        BindHostOption {
            host: "127.0.0.1".to_string(),
            label: "This device only (localhost)".to_string(),
        },
        BindHostOption {
            host: "0.0.0.0".to_string(),
            label: "All interfaces".to_string(),
        },
    ];
    let mut detected = Vec::new();

    if let Ok(interfaces) = get_if_addrs() {
        for interface in interfaces {
            let ip = interface.ip();
            if !is_displayable_bind_ip_candidate(ip) {
                continue;
            }

            let host = ip.to_string();
            if !seen.insert(host.clone()) {
                continue;
            }

            detected.push(BindHostOption {
                label: bind_host_option_label(&interface.name, ip),
                host,
            });
        }
    }

    detected.sort_by(|left, right| {
        bind_host_option_rank(&left.host)
            .cmp(&bind_host_option_rank(&right.host))
            .then_with(|| left.label.cmp(&right.label))
    });
    options.extend(detected);
    options
}

fn bind_host_option_label(interface_name: &str, ip: IpAddr) -> String {
    match ip {
        IpAddr::V4(v4) if is_tailscale_ipv4(v4) => format!("Tailscale ({v4})"),
        IpAddr::V6(v6) if is_tailscale_ipv6(v6) => format!("Tailscale ({v6})"),
        IpAddr::V4(v4) if v4.is_private() => format!("Local network ({interface_name}: {v4})"),
        IpAddr::V4(v4) => format!("{interface_name} ({v4})"),
        IpAddr::V6(v6) => format!("{interface_name} ({v6})"),
    }
}

fn bind_host_option_rank(host: &str) -> u8 {
    host.parse::<IpAddr>()
        .map(|ip| match ip {
            IpAddr::V4(v4) if is_tailscale_ipv4(v4) => 0,
            IpAddr::V6(v6) if is_tailscale_ipv6(v6) => 0,
            IpAddr::V4(v4) if v4.is_private() => 1,
            IpAddr::V4(_) => 2,
            IpAddr::V6(_) => 3,
        })
        .unwrap_or(4)
}

fn is_tailscale_ipv4(ip: Ipv4Addr) -> bool {
    let octets = ip.octets();
    octets[0] == 100 && (64..=127).contains(&octets[1])
}

fn is_tailscale_ipv6(ip: Ipv6Addr) -> bool {
    let segments = ip.segments();
    segments[0] == 0xfd7a && segments[1] == 0x115c && segments[2] == 0xa1e0
}

/// Get current server status. Called from dispatch.
pub async fn get_server_status(app: AppHandle) -> ServerStatus {
    match app.try_state::<Arc<Mutex<Option<HttpServerHandle>>>>() {
        Some(handle_state) => {
            let handle = handle_state.lock().await;
            match handle.as_ref() {
                Some(h) => ServerStatus {
                    running: true,
                    url: Some(h.url.clone()),
                    token: Some(h.token.clone()),
                    port: Some(h.port),
                    bind_host: Some(h.bind_host.clone()),
                    localhost_only: Some(h.localhost_only),
                },
                None => ServerStatus {
                    running: false,
                    url: None,
                    token: None,
                    port: None,
                    bind_host: None,
                    localhost_only: None,
                },
            }
        }
        None => ServerStatus {
            running: false,
            url: None,
            token: None,
            port: None,
            bind_host: None,
            localhost_only: None,
        },
    }
}

#[cfg(test)]
mod tests {
    use super::StatusCode;
    use super::{
        attachment_disposition, authorize, bind_host_option_label, bind_host_option_rank,
        display_host_for_bind_ip, display_ip_for_bind_ip_with_candidates,
        embedded_asset_path_for_request, format_http_url, is_tailscale_ipv4, parse_bind_ip,
        path_is_in_known_roots, static_cache_control, token_from_query_or_bearer, unix_now,
        validate_bind_host, AppHandle, AppState, Arc, AuthMethod,
    };
    use axum::http::{HeaderMap, HeaderValue};
    use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};

    #[test]
    fn attachment_disposition_percent_encodes_file_name() {
        assert_eq!(
            attachment_disposition(std::path::Path::new("/tmp/out/my show\"reel.mp4")),
            "attachment; filename*=UTF-8''my%20show%22reel.mp4"
        );
    }

    #[test]
    fn parse_bind_ip_accepts_localhost_and_ip_literals() {
        assert_eq!(
            parse_bind_ip("localhost").unwrap(),
            IpAddr::V4(Ipv4Addr::LOCALHOST)
        );
        assert_eq!(
            parse_bind_ip("100.64.0.1").unwrap(),
            IpAddr::V4(Ipv4Addr::new(100, 64, 0, 1))
        );
        assert_eq!(
            parse_bind_ip("::1").unwrap(),
            IpAddr::V6(Ipv6Addr::LOCALHOST)
        );
    }

    #[test]
    fn token_auth_accepts_bearer_authorization_header() {
        let mut headers = HeaderMap::new();
        headers.insert(
            axum::http::header::AUTHORIZATION,
            HeaderValue::from_static("Bearer secret-token"),
        );

        assert_eq!(
            token_from_query_or_bearer(None, &headers),
            Some("secret-token".to_string())
        );
    }

    fn test_state(dir: &std::path::Path) -> AppState {
        AppState {
            app: AppHandle::new(dir.to_path_buf(), dir.to_path_buf()).unwrap(),
            token: "secret".to_string(),
            token_required: true,
            localhost_only: false,
            dist_path: dir.to_path_buf(),
            sessions: Arc::new(crate::http_server::session::WebSessions::load(
                dir.join("web-sessions.json"),
            )),
            cookie_name: crate::http_server::session::cookie_name(3456),
        }
    }

    fn headers_with(pairs: &[(&'static str, &str)]) -> HeaderMap {
        let mut headers = HeaderMap::new();
        for (name, value) in pairs {
            headers.append(*name, HeaderValue::from_str(value).unwrap());
        }
        headers
    }

    const IP: IpAddr = IpAddr::V4(Ipv4Addr::new(10, 0, 0, 1));

    #[test]
    fn authorize_accepts_token_and_cookie_session() {
        let dir = tempfile::tempdir().unwrap();
        let state = test_state(dir.path());
        assert_eq!(
            authorize(&state, IP, &HeaderMap::new(), Some("secret")).unwrap(),
            AuthMethod::Token
        );

        let id = state.sessions.create("secret", unix_now());
        let cookie = format!("jean_session_3456={id}");
        let headers = headers_with(&[
            ("cookie", &cookie),
            ("host", "192.168.1.20:3456"),
            ("origin", "http://192.168.1.20:3456"),
        ]);
        assert_eq!(
            authorize(&state, IP, &headers, None).unwrap(),
            AuthMethod::Cookie
        );
        assert!(authorize(&state, IP, &HeaderMap::new(), None).is_err());
    }

    #[test]
    fn authorize_rejects_cookie_from_other_origin() {
        let dir = tempfile::tempdir().unwrap();
        let state = test_state(dir.path());
        let id = state.sessions.create("secret", unix_now());
        let cookie = format!("jean_session_3456={id}");
        let cross_site = headers_with(&[
            ("cookie", &cookie),
            ("host", "192.168.1.20:3456"),
            ("origin", "https://evil.example"),
        ]);
        let response = authorize(&state, IP, &cross_site, None).unwrap_err();
        assert_eq!(response.status(), StatusCode::FORBIDDEN);

        let proxied = headers_with(&[
            ("cookie", &cookie),
            ("host", "127.0.0.1:3456"),
            ("x-forwarded-host", "jean.example.com"),
            ("origin", "https://jean.example.com"),
        ]);
        assert!(authorize(&state, IP, &proxied, None).is_ok());
    }

    #[test]
    fn authorize_rate_limits_failed_tokens_even_when_next_is_valid() {
        let dir = tempfile::tempdir().unwrap();
        let state = test_state(dir.path());
        for _ in 0..10 {
            let response = authorize(&state, IP, &HeaderMap::new(), Some("guess")).unwrap_err();
            assert_eq!(response.status(), StatusCode::UNAUTHORIZED);
        }
        let response = authorize(&state, IP, &HeaderMap::new(), Some("secret")).unwrap_err();
        assert_eq!(response.status(), StatusCode::TOO_MANY_REQUESTS);
    }

    #[tokio::test]
    async fn browser_signs_in_once_then_uses_cookie_session() {
        let dir = tempfile::tempdir().unwrap();
        let app = AppHandle::new(dir.path().to_path_buf(), dir.path().to_path_buf()).unwrap();
        let handle =
            super::start_server(app, 0, "secret".to_string(), "127.0.0.1".to_string(), true)
                .await
                .unwrap();
        let base = format!("http://127.0.0.1:{}", handle.port);
        let client = reqwest::Client::new();

        let version = format!("{base}/api/version");
        let denied = client.get(&version).send().await.unwrap();
        assert_eq!(denied.status(), 401);

        let login = client
            .get(format!("{base}/api/auth?token=secret"))
            .send()
            .await
            .unwrap();
        assert_eq!(login.status(), 200);
        let set_cookie = login
            .headers()
            .get("set-cookie")
            .unwrap()
            .to_str()
            .unwrap()
            .to_string();
        assert!(set_cookie.starts_with(&format!("jean_session_{}=", handle.port)));
        assert!(set_cookie.contains("HttpOnly"));
        let cookie = set_cookie.split(';').next().unwrap().to_string();

        let with_cookie = client
            .get(&version)
            .header("cookie", &cookie)
            .send()
            .await
            .unwrap();
        assert_eq!(with_cookie.status(), 200);

        let cross_site = client
            .get(&version)
            .header("cookie", &cookie)
            .header("origin", "https://evil.example")
            .send()
            .await
            .unwrap();
        assert_eq!(cross_site.status(), 403);

        let logout = client
            .post(format!("{base}/api/logout"))
            .header("cookie", &cookie)
            .send()
            .await
            .unwrap();
        assert_eq!(logout.status(), 204);
        let after_logout = client
            .get(&version)
            .header("cookie", &cookie)
            .send()
            .await
            .unwrap();
        assert_eq!(after_logout.status(), 401);

        let _ = handle.shutdown_tx.send(());
    }

    #[test]
    fn token_auth_prefers_query_token_for_browser_compatibility() {
        let mut headers = HeaderMap::new();
        headers.insert(
            axum::http::header::AUTHORIZATION,
            HeaderValue::from_static("Bearer header-token"),
        );

        assert_eq!(
            token_from_query_or_bearer(Some("query-token"), &headers),
            Some("query-token".to_string())
        );
    }

    #[test]
    fn parse_bind_ip_rejects_invalid_values() {
        let error = parse_bind_ip("tailscale").unwrap_err();
        assert!(error.contains("Invalid bind address"));

        let empty_error = parse_bind_ip("").unwrap_err();
        assert!(empty_error.contains("cannot be empty"));
    }

    #[test]
    fn validate_bind_host_trims_and_normalizes_localhost() {
        assert_eq!(validate_bind_host(" LOCALHOST ").unwrap(), "localhost");
        assert_eq!(
            validate_bind_host(" 100.110.76.47 ").unwrap(),
            "100.110.76.47"
        );
    }

    #[test]
    fn display_host_uses_specific_bind_ip_directly() {
        assert_eq!(
            display_host_for_bind_ip(IpAddr::V4(Ipv4Addr::new(100, 64, 0, 1))),
            "100.64.0.1"
        );
        assert_eq!(
            display_host_for_bind_ip(IpAddr::V6(Ipv6Addr::LOCALHOST)),
            "::1"
        );
    }

    #[test]
    fn ipv4_wildcard_display_host_uses_first_valid_ipv4_candidate() {
        assert_eq!(
            display_ip_for_bind_ip_with_candidates(
                IpAddr::V4(Ipv4Addr::UNSPECIFIED),
                [
                    IpAddr::V6(Ipv6Addr::LOCALHOST),
                    IpAddr::V4(Ipv4Addr::new(192, 168, 1, 25)),
                    IpAddr::V6("fd7a:115c:a1e0::1".parse::<Ipv6Addr>().unwrap()),
                ],
            ),
            IpAddr::V4(Ipv4Addr::new(192, 168, 1, 25))
        );
    }

    #[test]
    fn ipv6_wildcard_display_host_prefers_valid_ipv6_candidate() {
        assert_eq!(
            display_ip_for_bind_ip_with_candidates(
                IpAddr::V6(Ipv6Addr::UNSPECIFIED),
                [
                    IpAddr::V4(Ipv4Addr::new(192, 168, 1, 25)),
                    IpAddr::V6("fd7a:115c:a1e0::1".parse::<Ipv6Addr>().unwrap()),
                ],
            ),
            IpAddr::V6("fd7a:115c:a1e0::1".parse::<Ipv6Addr>().unwrap())
        );
    }

    #[test]
    fn ipv6_wildcard_display_host_falls_back_to_ipv4_when_needed() {
        assert_eq!(
            display_ip_for_bind_ip_with_candidates(
                IpAddr::V6(Ipv6Addr::UNSPECIFIED),
                [IpAddr::V4(Ipv4Addr::new(192, 168, 1, 25))],
            ),
            IpAddr::V4(Ipv4Addr::new(192, 168, 1, 25))
        );
    }

    #[test]
    fn ipv6_wildcard_display_host_falls_back_to_ipv6_localhost_when_no_candidates() {
        assert_eq!(
            display_ip_for_bind_ip_with_candidates(IpAddr::V6(Ipv6Addr::UNSPECIFIED), []),
            IpAddr::V6(Ipv6Addr::LOCALHOST)
        );
    }

    #[test]
    fn format_http_url_wraps_ipv6_hosts() {
        assert_eq!(
            format_http_url("100.64.0.1", 3456),
            "http://100.64.0.1:3456"
        );
        assert_eq!(format_http_url("::1", 3456), "http://[::1]:3456");
    }

    #[test]
    fn static_cache_control_only_makes_hashed_assets_immutable() {
        assert_eq!(static_cache_control("index.html"), "no-store");
        assert_eq!(static_cache_control("jean-build.json"), "no-store");
        assert_eq!(
            static_cache_control("assets/index-abc123.js"),
            "public, max-age=31536000, immutable"
        );
        assert_eq!(static_cache_control("apple-touch-icon.png"), "no-cache");
        assert_eq!(static_cache_control("logo.png"), "no-cache");
    }

    #[test]
    fn embedded_asset_path_maps_root_and_spa_routes_to_index() {
        assert_eq!(embedded_asset_path_for_request(""), "index.html");
        assert_eq!(
            embedded_asset_path_for_request("projects/abc"),
            "index.html"
        );
    }

    #[test]
    fn embedded_asset_path_keeps_asset_paths() {
        assert_eq!(
            embedded_asset_path_for_request("assets/app.js"),
            "assets/app.js"
        );
    }

    #[test]
    fn wildcard_display_urls_never_use_unspecified_hosts() {
        let ipv6_url = format_http_url(
            &display_ip_for_bind_ip_with_candidates(
                IpAddr::V6(Ipv6Addr::UNSPECIFIED),
                [IpAddr::V6("fd7a:115c:a1e0::1".parse::<Ipv6Addr>().unwrap())],
            )
            .to_string(),
            3456,
        );
        assert_eq!(ipv6_url, "http://[fd7a:115c:a1e0::1]:3456");

        let fallback_url = format_http_url(
            &display_ip_for_bind_ip_with_candidates(IpAddr::V6(Ipv6Addr::UNSPECIFIED), [])
                .to_string(),
            3456,
        );
        assert_ne!(fallback_url, "http://[::]:3456");
        assert_eq!(fallback_url, "http://[::1]:3456");
    }

    #[test]
    fn tailscale_ipv4_detection_matches_cgnat_range() {
        assert!(is_tailscale_ipv4(Ipv4Addr::new(100, 110, 76, 47)));
        assert!(!is_tailscale_ipv4(Ipv4Addr::new(100, 63, 0, 1)));
        assert!(!is_tailscale_ipv4(Ipv4Addr::new(192, 168, 1, 10)));
    }

    #[test]
    fn tailscale_ipv6_detection_matches_known_prefix() {
        assert!(super::is_tailscale_ipv6(
            "fd7a:115c:a1e0::1".parse::<Ipv6Addr>().unwrap()
        ));
        assert!(!super::is_tailscale_ipv6(
            "fd00::1".parse::<Ipv6Addr>().unwrap()
        ));
    }

    #[test]
    fn bind_host_labels_prioritize_tailscale_and_lan_ips() {
        assert_eq!(
            bind_host_option_label("utun4", IpAddr::V4(Ipv4Addr::new(100, 110, 76, 47))),
            "Tailscale (100.110.76.47)"
        );
        assert_eq!(
            bind_host_option_label("en0", IpAddr::V4(Ipv4Addr::new(192, 168, 18, 17))),
            "Local network (en0: 192.168.18.17)"
        );
        assert!(bind_host_option_rank("100.110.76.47") < bind_host_option_rank("192.168.18.17"));
    }

    #[test]
    fn bind_host_options_include_default_presets() {
        let options = super::list_bind_host_options();
        assert!(options.iter().any(|option| option.host == "127.0.0.1"));
        assert!(options.iter().any(|option| option.host == "0.0.0.0"));
    }

    #[test]
    fn selected_project_id_for_init_prefers_browser_state() {
        let ui_state = crate::UIState {
            active_project_id: Some("disk-project".to_string()),
            ..Default::default()
        };

        assert_eq!(
            super::selected_project_id_for_init(Some("browser-project"), Some(&ui_state)),
            Some("browser-project".to_string())
        );
    }

    #[test]
    fn selected_project_id_for_init_falls_back_to_ui_state() {
        let ui_state = crate::UIState {
            active_project_id: Some("disk-project".to_string()),
            ..Default::default()
        };

        assert_eq!(
            super::selected_project_id_for_init(None, Some(&ui_state)),
            Some("disk-project".to_string())
        );
    }

    #[test]
    fn selected_project_id_for_init_ignores_empty_values() {
        let ui_state = crate::UIState {
            active_project_id: Some(String::new()),
            ..Default::default()
        };

        assert_eq!(
            super::selected_project_id_for_init(Some(""), Some(&ui_state)),
            None
        );
    }

    #[test]
    fn server_platform_name_matches_supported_frontend_values() {
        assert!(matches!(
            crate::server_platform_name(),
            "mac" | "windows" | "linux"
        ));
    }

    #[test]
    fn default_cors_origins_allow_native_jean_clients() {
        let origins: Vec<String> = super::cors_origins("")
            .into_iter()
            .map(|value| value.to_str().expect("valid origin").to_string())
            .collect();

        assert!(origins.contains(&"tauri://localhost".to_string()));
        assert!(origins.contains(&"http://tauri.localhost".to_string()));
        assert!(origins.contains(&"https://tauri.localhost".to_string()));
        assert!(origins.contains(&"http://localhost:1420".to_string()));
    }

    #[test]
    fn test_path_is_in_known_roots_allows_nested_project_file() {
        let dir = tempfile::tempdir().expect("temp dir");
        let root = dir.path().join("project");
        let nested = root.join("public").join("favicon.png");
        std::fs::create_dir_all(nested.parent().expect("nested parent")).expect("create dirs");
        std::fs::write(&nested, "png").expect("write file");

        let canonical_root = root.canonicalize().expect("canonical root");
        let canonical_nested = nested.canonicalize().expect("canonical nested");

        assert!(path_is_in_known_roots(&canonical_nested, &[canonical_root]));
    }

    #[test]
    fn test_path_is_in_known_roots_rejects_sibling_prefix() {
        let dir = tempfile::tempdir().expect("temp dir");
        let root = dir.path().join("project");
        let sibling = dir.path().join("project-other").join("favicon.png");
        std::fs::create_dir_all(&root).expect("create root");
        std::fs::create_dir_all(sibling.parent().expect("sibling parent")).expect("create sibling");
        std::fs::write(&sibling, "png").expect("write file");

        let canonical_root = root.canonicalize().expect("canonical root");
        let canonical_sibling = sibling.canonicalize().expect("canonical sibling");

        assert!(!path_is_in_known_roots(
            &canonical_sibling,
            &[canonical_root]
        ));
    }

    #[test]
    fn app_data_file_path_handles_axum_wildcards_and_persisted_absolute_paths() {
        let base = std::path::Path::new("/tmp/com.jean.desktop");

        assert_eq!(
            super::resolve_app_data_file_path(base, "/pasted-images/image.png"),
            base.join("pasted-images/image.png")
        );
        assert_eq!(
            super::resolve_app_data_file_path(
                base,
                "/tmp/com.jean.desktop/pasted-images/image.png"
            ),
            base.join("pasted-images/image.png")
        );
    }
}
