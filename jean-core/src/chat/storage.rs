use std::collections::{HashMap, HashSet};
use std::fs::{self, File};
use std::io::BufReader;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

use once_cell::sync::Lazy;
use tauri::AppHandle;

use super::run_state_index::RunStateIndex;
use super::types::{
    RunStateStamp, SavedContextsMetadata, Session, SessionIndexEntry, SessionMetadata,
    WorktreeIndex, WorktreeSessions,
};

// ============================================================================
// Locking
// ============================================================================

/// Per-worktree mutex to prevent concurrent read-modify-write races on index files.
/// Each worktree gets its own mutex so different worktrees don't block each other.
static INDEX_LOCKS: Lazy<Mutex<HashMap<String, Arc<Mutex<()>>>>> =
    Lazy::new(|| Mutex::new(HashMap::new()));

/// Per-session mutex to prevent concurrent read-modify-write races on metadata files.
/// Each session gets its own mutex so different sessions don't block each other.
static METADATA_LOCKS: Lazy<Mutex<HashMap<String, Arc<Mutex<()>>>>> =
    Lazy::new(|| Mutex::new(HashMap::new()));

/// Serializes metadata attachment references with session attachment deletion.
static PASTED_FILES_LOCK: Lazy<Mutex<()>> = Lazy::new(|| Mutex::new(()));

/// Global mutex to prevent concurrent read-modify-write races on session-context-metadata.json.
static SAVED_CONTEXTS_LOCK: Lazy<Mutex<()>> = Lazy::new(|| Mutex::new(()));

/// Get or create a mutex for a specific worktree index
fn get_index_lock(worktree_id: &str) -> Arc<Mutex<()>> {
    let mut locks = INDEX_LOCKS.lock().unwrap();
    locks
        .entry(worktree_id.to_string())
        .or_insert_with(|| Arc::new(Mutex::new(())))
        .clone()
}

/// Get or create a mutex for a specific session metadata
fn get_metadata_lock(session_id: &str) -> Arc<Mutex<()>> {
    let mut locks = METADATA_LOCKS.lock().unwrap();
    locks
        .entry(session_id.to_string())
        .or_insert_with(|| Arc::new(Mutex::new(())))
        .clone()
}

// ============================================================================
// Utility Functions
// ============================================================================

/// Sanitize a string for use as a filename
pub fn sanitize_filename(name: &str) -> String {
    name.chars()
        .map(|c| {
            if c.is_alphanumeric() || c == '-' || c == '_' {
                c
            } else {
                '-'
            }
        })
        .collect()
}

// ============================================================================
// Directory Structure
// ============================================================================

/// Get the sessions base directory in app data (creates if not exists)
/// Structure: sessions/
pub fn get_sessions_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;

    let sessions_dir = app_data_dir.join("sessions");

    fs::create_dir_all(&sessions_dir)
        .map_err(|e| format!("Failed to create sessions directory: {e}"))?;

    Ok(sessions_dir)
}

/// Get the index directory (creates if not exists)
/// Structure: sessions/index/
pub fn get_index_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let sessions_dir = get_sessions_dir(app)?;
    let index_dir = sessions_dir.join("index");

    fs::create_dir_all(&index_dir).map_err(|e| format!("Failed to create index directory: {e}"))?;

    Ok(index_dir)
}

/// Get the data directory (creates if not exists)
/// Structure: sessions/data/
pub fn get_data_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let sessions_dir = get_sessions_dir(app)?;
    let data_dir = sessions_dir.join("data");

    fs::create_dir_all(&data_dir).map_err(|e| format!("Failed to create data directory: {e}"))?;

    Ok(data_dir)
}

/// Get the index file path for a worktree
/// Path: sessions/index/{worktree_id}.json
pub fn get_index_path(app: &AppHandle, worktree_id: &str) -> Result<PathBuf, String> {
    let index_dir = get_index_dir(app)?;
    let safe_id = sanitize_filename(worktree_id);
    Ok(index_dir.join(format!("{safe_id}.json")))
}

/// Get the session data directory (creates if not exists)
/// Path: sessions/data/{session_id}/
pub fn get_session_dir(app: &AppHandle, session_id: &str) -> Result<PathBuf, String> {
    let data_dir = get_data_dir(app)?;
    let session_dir = data_dir.join(session_id);

    fs::create_dir_all(&session_dir)
        .map_err(|e| format!("Failed to create session directory: {e}"))?;

    Ok(session_dir)
}

/// Get the metadata file path for a session
/// Path: sessions/data/{session_id}/metadata.json
pub fn get_metadata_path(app: &AppHandle, session_id: &str) -> Result<PathBuf, String> {
    let session_dir = get_session_dir(app, session_id)?;
    Ok(session_dir.join("metadata.json"))
}

/// Get the path for a closed base session's preserved index file
/// Path: sessions/index/base-{project_id}.json
pub fn get_base_index_path(app: &AppHandle, project_id: &str) -> Result<PathBuf, String> {
    let index_dir = get_index_dir(app)?;
    let safe_id = sanitize_filename(project_id);
    Ok(index_dir.join(format!("base-{safe_id}.json")))
}

// ============================================================================
// Index Operations (WorktreeIndex)
// ============================================================================

/// Load a worktree index (internal, no locking)
fn load_index_internal(app: &AppHandle, worktree_id: &str) -> Result<WorktreeIndex, String> {
    let path = get_index_path(app, worktree_id)?;

    if path.exists() {
        let contents = fs::read_to_string(&path).map_err(|e| {
            log::error!("Failed to read index file: {e}");
            format!("Failed to read index: {e}")
        })?;

        let index: WorktreeIndex = serde_json::from_str(&contents).map_err(|e| {
            log::error!("Failed to parse index JSON: {e}");
            format!("Failed to parse index: {e}")
        })?;

        return Ok(index);
    }

    // No data exists - create new index with default session
    log::trace!("No existing index found, creating default for worktree {worktree_id}");
    Ok(WorktreeIndex::new(worktree_id.to_string()))
}

/// Save a worktree index (internal, no locking - atomic write)
fn save_index_internal(app: &AppHandle, index: &WorktreeIndex) -> Result<(), String> {
    log::trace!("Saving index for worktree: {}", index.worktree_id);
    let path = get_index_path(app, &index.worktree_id)?;
    let json_content = serde_json::to_string_pretty(index).map_err(|e| {
        log::error!("Failed to serialize index: {e}");
        format!("Failed to serialize index: {e}")
    })?;

    crate::platform::write_file_atomically(&path, json_content.as_bytes()).map_err(|error| {
        log::error!("Failed to save index file: {error}");
        error
    })?;

    log::trace!(
        "Saved {} sessions in index for worktree {}",
        index.sessions.len(),
        index.worktree_id
    );
    Ok(())
}

/// Save an empty worktree index (no default session, auto-naming disabled).
/// Use this to pre-initialize a worktree created programmatically from the backend.
pub fn save_empty_index(app: &AppHandle, worktree_id: &str) -> Result<(), String> {
    let lock = get_index_lock(worktree_id);
    let _guard = lock.lock().unwrap();
    let index = WorktreeIndex::new_empty(worktree_id.to_string());
    save_index_internal(app, &index)
}

/// Load a worktree index (with locking for thread safety)
pub fn load_index(app: &AppHandle, worktree_id: &str) -> Result<WorktreeIndex, String> {
    let lock = get_index_lock(worktree_id);
    let _guard = lock.lock().unwrap();

    let index = load_index_internal(app, worktree_id)?;

    // If this was a new index file, save it
    let index_path = get_index_path(app, worktree_id)?;
    if !index_path.exists() {
        save_index_internal(app, &index)?;
    }

    Ok(index)
}

/// Atomically load, modify, and save a worktree index.
/// This prevents race conditions by holding a lock for the entire operation.
pub fn with_index_mut<F, T>(app: &AppHandle, worktree_id: &str, f: F) -> Result<T, String>
where
    F: FnOnce(&mut WorktreeIndex) -> Result<T, String>,
{
    let lock = get_index_lock(worktree_id);
    let _guard = lock.lock().unwrap();

    let mut index = load_index_internal(app, worktree_id)?;
    let result = f(&mut index)?;
    save_index_internal(app, &index)?;

    Ok(result)
}

/// Keep the index's unread summary synchronized with a metadata write.
///
/// Metadata is the authoritative session store, so this helper only updates an
/// existing index entry. Legacy or partially-created indexes are repaired by
/// the unread-count command when it encounters a missing summary.
pub fn update_session_index_unread_summary(
    app: &AppHandle,
    metadata: &SessionMetadata,
) -> Result<(), String> {
    let summary = metadata.to_unread_summary();
    let lock = get_index_lock(&metadata.worktree_id);
    let _guard = lock.lock().unwrap();

    let mut index = load_index_internal(app, &metadata.worktree_id)?;
    let Some(entry) = index.find_session_mut(&metadata.id) else {
        return Ok(());
    };

    if entry.unread_summary.as_ref() == Some(&summary) {
        return Ok(());
    }

    entry.unread_summary = Some(summary);
    save_index_internal(app, &index)
}

// ============================================================================
// Metadata Operations (SessionMetadata)
// ============================================================================

/// Load session metadata (internal, no locking)
fn load_metadata_internal(
    app: &AppHandle,
    session_id: &str,
) -> Result<Option<SessionMetadata>, String> {
    let path = get_metadata_path(app, session_id)?;

    if !path.exists() {
        return Ok(None);
    }

    let file =
        File::open(&path).map_err(|e| format!("Failed to open metadata file {path:?}: {e}"))?;

    let reader = BufReader::new(file);
    let metadata: SessionMetadata = serde_json::from_reader(reader)
        .map_err(|e| format!("Failed to parse metadata file {path:?}: {e}"))?;

    Ok(Some(metadata))
}

/// Save session metadata (internal, no locking - atomic write).
///
/// `prior` is the stamp of the copy this write replaces. The status version
/// advances here, and only here, when the run state differs from that copy,
/// so no transition site can forget to bump it and a stale in-memory copy can
/// never lower it.
fn save_metadata_internal(
    app: &AppHandle,
    metadata: &SessionMetadata,
    prior: Option<RunStateStamp>,
) -> Result<(), String> {
    let _pasted_files_guard = PASTED_FILES_LOCK.lock().unwrap();
    let version = metadata.next_status_version(prior);
    if version == metadata.status_version {
        return save_metadata_file(app, metadata);
    }
    let mut stamped = metadata.clone();
    stamped.status_version = version;
    save_metadata_file(app, &stamped)
}

/// Stamp of the metadata currently on disk, for a write that did not load it.
fn on_disk_run_state_stamp(app: &AppHandle, session_id: &str) -> Option<RunStateStamp> {
    load_metadata_internal(app, session_id)
        .ok()
        .flatten()
        .map(|metadata| metadata.run_state_stamp())
}

fn save_metadata_file(app: &AppHandle, metadata: &SessionMetadata) -> Result<(), String> {
    let path = get_metadata_path(app, &metadata.id)?;
    let json_content = serde_json::to_vec_pretty(metadata)
        .map_err(|e| format!("Failed to write metadata: {e}"))?;

    crate::platform::write_file_atomically(&path, &json_content)
        .map_err(|error| format!("Failed to save metadata file: {error}"))?;
    RunStateIndex::for_app(app).record(metadata);

    log::trace!("Saved metadata for session: {}", metadata.id);
    Ok(())
}

/// Read every session's metadata once, record it in the run-state index, and
/// hand it to `visit`. Each read and its index entry share the session's
/// metadata lock, so a concurrent write cannot leave an older entry behind.
/// An unreadable session is skipped.
pub fn scan_all_metadata(
    app: &AppHandle,
    mut visit: impl FnMut(&SessionMetadata),
) -> Result<(), String> {
    let index = RunStateIndex::for_app(app);
    for session_id in list_all_session_ids(app)? {
        let metadata = {
            let lock = get_metadata_lock(&session_id);
            let _guard = lock.lock().unwrap();
            match load_metadata_internal(app, &session_id) {
                Ok(Some(metadata)) => {
                    index.record(&metadata);
                    metadata
                }
                Ok(None) => continue,
                Err(e) => {
                    log::warn!("Skipping session {session_id} in metadata scan: {e}");
                    continue;
                }
            }
        };
        visit(&metadata);
    }
    Ok(())
}

/// Load session metadata (with locking for thread safety)
pub fn load_metadata(app: &AppHandle, session_id: &str) -> Result<Option<SessionMetadata>, String> {
    let lock = get_metadata_lock(session_id);
    let _guard = lock.lock().unwrap();
    load_metadata_internal(app, session_id)
}

/// Resolve MCP sessions against existing worktrees, including index-only empty
/// sessions and metadata left behind when a base worktree is reopened.
pub fn load_mcp_session_metadata(
    app: &AppHandle,
    session_id: &str,
) -> Result<Option<SessionMetadata>, String> {
    let metadata = load_metadata(app, session_id)?;
    let projects = crate::projects::storage::load_projects_data(app)?;
    if metadata
        .as_ref()
        .is_some_and(|metadata| projects.find_worktree(&metadata.worktree_id).is_some())
    {
        return Ok(metadata);
    }

    // Only inspect indexes owned by actual worktrees. Preserved indexes for
    // closed base worktrees must not make those sessions runnable.
    for worktree in &projects.worktrees {
        let index_lock = get_index_lock(&worktree.id);
        let _index_guard = index_lock.lock().unwrap();
        if !get_index_path(app, &worktree.id)?.exists() {
            continue;
        }
        let index = load_index_internal(app, &worktree.id)?;
        let Some(entry) = index.sessions.iter().find(|entry| entry.id == session_id) else {
            continue;
        };

        let metadata_lock = get_metadata_lock(session_id);
        let _metadata_guard = metadata_lock.lock().unwrap();
        let mut metadata = load_metadata_internal(app, session_id)?.unwrap_or_else(|| {
            let mut metadata = SessionMetadata::new(
                entry.id.clone(),
                worktree.id.clone(),
                entry.name.clone(),
                entry.order,
            );
            metadata.backend = super::commands::resolve_default_backend(app, Some(&worktree.id));
            let preferences = crate::load_preferences_sync(app).ok();
            let policy = super::commands::default_execution_policy(
                app,
                &worktree.id,
                &metadata.backend,
                preferences.map(|prefs| prefs.default_execution_mode),
            );
            metadata.selected_permission_mode = Some(if policy == "plan" {
                "yolo".to_string()
            } else {
                policy.clone()
            });
            metadata.selected_execution_mode = Some(policy);
            metadata.archived_at = entry.archived_at;
            metadata
        });
        metadata.worktree_id = worktree.id.clone();
        let prior = metadata.run_state_stamp();
        save_metadata_internal(app, &metadata, Some(prior))?;
        return Ok(Some(metadata));
    }

    Ok(metadata)
}

/// Save session metadata (with locking for thread safety)
pub fn save_metadata(app: &AppHandle, metadata: &SessionMetadata) -> Result<(), String> {
    {
        let lock = get_metadata_lock(&metadata.id);
        let _guard = lock.lock().unwrap();
        let prior = on_disk_run_state_stamp(app, &metadata.id);
        save_metadata_internal(app, metadata, prior)?;
    }
    update_session_index_unread_summary(app, metadata)
}

/// Atomically load, modify, and save an existing session's metadata.
/// Returns an error if the session doesn't exist.
/// Holds the lock across the entire read-modify-write cycle to prevent TOCTOU races.
pub fn with_existing_metadata_mut<F, T>(
    app: &AppHandle,
    session_id: &str,
    f: F,
) -> Result<T, String>
where
    F: FnOnce(&mut SessionMetadata) -> T,
{
    let (result, previous_summary, metadata) = {
        let lock = get_metadata_lock(session_id);
        let _guard = lock.lock().unwrap();

        let mut metadata = load_metadata_internal(app, session_id)?
            .ok_or_else(|| format!("Session {session_id} not found"))?;
        let previous_summary = metadata.to_unread_summary();
        let prior = metadata.run_state_stamp();
        let result = f(&mut metadata);
        save_metadata_internal(app, &metadata, Some(prior))?;
        (result, previous_summary, metadata)
    };

    if previous_summary != metadata.to_unread_summary() {
        update_session_index_unread_summary(app, &metadata)?;
    }

    Ok(result)
}

/// Atomically load, modify, and save session metadata.
/// Creates new metadata if it doesn't exist.
pub fn with_metadata_mut<F, T>(
    app: &AppHandle,
    session_id: &str,
    worktree_id: &str,
    session_name: &str,
    order: u32,
    f: F,
) -> Result<T, String>
where
    F: FnOnce(&mut SessionMetadata) -> Result<T, String>,
{
    let (result, previous_summary, metadata) = {
        let lock = get_metadata_lock(session_id);
        let _guard = lock.lock().unwrap();

        let existing_metadata = load_metadata_internal(app, session_id)?;
        let previous_summary = existing_metadata
            .as_ref()
            .map(SessionMetadata::to_unread_summary);
        let prior = existing_metadata
            .as_ref()
            .map(SessionMetadata::run_state_stamp);
        let mut metadata = existing_metadata.unwrap_or_else(|| {
            SessionMetadata::new(
                session_id.to_string(),
                worktree_id.to_string(),
                session_name.to_string(),
                order,
            )
        });

        let result = f(&mut metadata)?;
        save_metadata_internal(app, &metadata, prior)?;
        (result, previous_summary, metadata)
    };

    if previous_summary.as_ref() != Some(&metadata.to_unread_summary()) {
        update_session_index_unread_summary(app, &metadata)?;
    }

    Ok(result)
}

/// Delete a session's metadata and all data files (with locking)
pub fn delete_session_data(app: &AppHandle, session_id: &str) -> Result<(), String> {
    let lock = get_metadata_lock(session_id);
    let _guard = lock.lock().unwrap();
    let _pasted_files_guard = PASTED_FILES_LOCK.lock().unwrap();

    if let Some(metadata) = load_metadata_internal(app, session_id)? {
        let mut other_sessions = Vec::new();
        for other_session_id in list_all_session_ids(app)? {
            if other_session_id == session_id {
                continue;
            }
            if let Some(other_metadata) = load_metadata_internal(app, &other_session_id)? {
                other_sessions.push(other_metadata);
            }
        }

        let app_data_dir = app
            .path()
            .app_data_dir()
            .map_err(|e| format!("Failed to get app data dir: {e}"))?;
        let allowed_dirs = [
            app_data_dir.join("pasted-images"),
            app_data_dir.join("pasted-texts"),
        ];

        let mut deletion_errors = Vec::new();
        for path in session_pasted_paths_safe_to_delete(&metadata, &other_sessions) {
            let path = PathBuf::from(path);
            if !allowed_dirs.iter().any(|dir| path.parent() == Some(dir)) {
                log::warn!("Skipping pasted file outside app data: {}", path.display());
                continue;
            }

            match fs::remove_file(&path) {
                Ok(()) => log::trace!("Deleted session pasted file: {}", path.display()),
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
                Err(e) => deletion_errors.push(format!("{}: {e}", path.display())),
            }
        }

        if !deletion_errors.is_empty() {
            return Err(format!(
                "Failed to delete session pasted files: {}",
                deletion_errors.join(", ")
            ));
        }
    }

    let data_dir = get_data_dir(app)?;
    let session_dir = data_dir.join(session_id);

    let removed = if session_dir.exists() {
        fs::remove_dir_all(&session_dir)
            .map_err(|e| format!("Failed to delete session directory: {e}"))
    } else {
        Ok(())
    };
    // A failed removal may still have deleted the metadata file.
    if !session_dir.join("metadata.json").exists() {
        RunStateIndex::for_app(app).forget(session_id);
    }
    removed?;
    log::trace!("Deleted session data for: {session_id}");

    Ok(())
}

fn collect_session_pasted_paths(metadata: &SessionMetadata) -> Vec<String> {
    let mut paths = Vec::new();

    for run in &metadata.runs {
        paths.extend(super::commands::extract_image_paths(&run.user_message));
        paths.extend(super::commands::extract_text_file_paths(&run.user_message));
    }

    for queued_message in &metadata.queued_messages {
        for key in ["pendingImages", "pendingTextFiles"] {
            if let Some(attachments) = queued_message.get(key).and_then(|value| value.as_array()) {
                paths.extend(attachments.iter().filter_map(|attachment| {
                    attachment
                        .get("path")
                        .and_then(|value| value.as_str())
                        .map(str::to_string)
                }));
            }
        }
    }

    paths.sort();
    paths.dedup();
    paths
}

fn session_pasted_paths_safe_to_delete<'a>(
    metadata: &SessionMetadata,
    other_sessions: impl IntoIterator<Item = &'a SessionMetadata>,
) -> Vec<String> {
    let referenced_elsewhere: HashSet<String> = other_sessions
        .into_iter()
        .flat_map(collect_session_pasted_paths)
        .collect();

    collect_session_pasted_paths(metadata)
        .into_iter()
        .filter(|path| !referenced_elsewhere.contains(path))
        .collect()
}

/// List all session IDs in the data directory (for recovery scanning)
pub fn list_all_session_ids(app: &AppHandle) -> Result<Vec<String>, String> {
    let data_dir = get_data_dir(app)?;
    let mut session_ids = Vec::new();

    let entries =
        fs::read_dir(&data_dir).map_err(|e| format!("Failed to read data directory: {e}"))?;

    for entry in entries.flatten() {
        let path = entry.path();

        // Check if it's a directory with a metadata.json
        if path.is_dir() && path.join("metadata.json").exists() {
            if let Some(session_id) = path.file_name().and_then(|n| n.to_str()) {
                session_ids.push(session_id.to_string());
            }
        }
    }

    Ok(session_ids)
}

/// Worktree ID of a session, from the session index files. New sessions have
/// no metadata file until their first run, so callers that only have a
/// session ID (Jean MCP) use this as a fallback.
pub fn find_session_worktree_id(
    app: &AppHandle,
    session_id: &str,
) -> Result<Option<String>, String> {
    find_session_worktree_id_in_dir(&get_index_dir(app)?, session_id)
}

fn find_session_worktree_id_in_dir(
    index_dir: &Path,
    session_id: &str,
) -> Result<Option<String>, String> {
    let entries = fs::read_dir(index_dir)
        .map_err(|e| format!("Failed to read session index directory: {e}"))?;
    for entry in entries.flatten() {
        let path = entry.path();
        if path.extension().is_none_or(|ext| ext != "json") {
            continue;
        }
        let Ok(text) = fs::read_to_string(&path) else {
            continue;
        };
        // Cheap filter before parsing every index file.
        if !text.contains(session_id) {
            continue;
        }
        let Ok(index) = serde_json::from_str::<serde_json::Value>(&text) else {
            continue;
        };
        let has_session = index["sessions"]
            .as_array()
            .is_some_and(|sessions| sessions.iter().any(|s| s["id"] == session_id));
        if has_session {
            return Ok(index["worktree_id"].as_str().map(str::to_string));
        }
    }
    Ok(None)
}

/// Delete orphaned session data directories that are not referenced by any index file.
/// Returns the number of orphaned directories deleted.
pub fn cleanup_orphaned_session_data(app: &AppHandle) -> Result<u32, String> {
    // Collect all session IDs referenced in index files
    let index_dir = get_index_dir(app)?;
    let mut referenced_ids = std::collections::HashSet::new();

    if let Ok(entries) = fs::read_dir(&index_dir) {
        for entry in entries.flatten() {
            let path = entry.path();
            if path.extension().is_some_and(|ext| ext == "json") {
                if let Ok(content) = fs::read_to_string(&path) {
                    if let Ok(index) =
                        serde_json::from_str::<crate::chat::types::WorktreeIndex>(&content)
                    {
                        for session in &index.sessions {
                            referenced_ids.insert(session.id.clone());
                        }
                    }
                }
            }
        }
    }

    // Compare with what's on disk
    let all_on_disk = list_all_session_ids(app)?;
    let mut deleted = 0u32;

    for session_id in all_on_disk {
        if !referenced_ids.contains(&session_id) {
            log::trace!("Deleting orphaned session data: {session_id}");
            if let Err(e) = delete_session_data(app, &session_id) {
                log::warn!("Failed to delete orphaned session data {session_id}: {e}");
            } else {
                deleted += 1;
            }
        }
    }

    if deleted > 0 {
        log::debug!("Cleaned up {deleted} orphaned session data directories");
    }

    Ok(deleted)
}

/// Delete session index files that are not associated with a known worktree or
/// a preserved base-session index for a known project.
///
/// This cleans up stale `sessions/index/*.json` files left behind when a
/// worktree record was removed before its session index file was deleted.
pub fn cleanup_orphaned_session_indexes(app: &AppHandle) -> Result<u32, String> {
    let index_dir = get_index_dir(app)?;
    let projects_data = crate::projects::storage::load_projects_data(app)?;

    let mut valid_index_stems = HashSet::new();
    for worktree in &projects_data.worktrees {
        valid_index_stems.insert(sanitize_filename(&worktree.id));
    }
    for project in &projects_data.projects {
        valid_index_stems.insert(format!("base-{}", sanitize_filename(&project.id)));
    }

    cleanup_orphaned_session_indexes_in_dir(&index_dir, &valid_index_stems)
}

fn cleanup_orphaned_session_indexes_in_dir(
    index_dir: &Path,
    valid_index_stems: &HashSet<String>,
) -> Result<u32, String> {
    if !index_dir.exists() {
        return Ok(0);
    }

    let entries = fs::read_dir(index_dir)
        .map_err(|e| format!("Failed to read session index directory: {e}"))?;
    let mut deleted = 0u32;

    for entry in entries.flatten() {
        let path = entry.path();
        if !path.is_file() || !path.extension().is_some_and(|ext| ext == "json") {
            continue;
        }

        let Some(stem) = path.file_stem().and_then(|name| name.to_str()) else {
            continue;
        };

        if valid_index_stems.contains(stem) {
            continue;
        }

        log::trace!("Deleting orphaned session index: {}", path.display());
        match fs::remove_file(&path) {
            Ok(()) => deleted += 1,
            Err(e) => log::warn!("Failed to delete orphaned session index {path:?}: {e}"),
        }
    }

    if deleted > 0 {
        log::debug!("Cleaned up {deleted} orphaned session index file(s)");
    }

    Ok(deleted)
}

/// Delete combined-context files for a specific session.
/// Best-effort: logs warnings on failure, never returns an error.
pub fn cleanup_combined_context_files(app: &AppHandle, session_id: &str) {
    let app_data_dir = match app.path().app_data_dir() {
        Ok(dir) => dir,
        Err(e) => {
            log::warn!("Failed to get app data dir for combined-context cleanup: {e}");
            return;
        }
    };

    let combined_dir = app_data_dir.join("combined-contexts");

    for suffix in &["combined.md", "codex-combined.md"] {
        let file_path = combined_dir.join(format!("{session_id}-{suffix}"));
        if file_path.exists() {
            if let Err(e) = fs::remove_file(&file_path) {
                log::warn!(
                    "Failed to delete combined-context file {}: {e}",
                    file_path.display()
                );
            } else {
                log::trace!("Deleted combined-context file: {}", file_path.display());
            }
        }
    }
}

/// Delete orphaned combined-context files whose session IDs are not
/// referenced by any worktree index file.
/// Returns the number of deleted files.
pub fn cleanup_orphaned_combined_contexts(app: &AppHandle) -> Result<u32, String> {
    // Collect all referenced session IDs from index files
    let index_dir = get_index_dir(app)?;
    let mut referenced_ids = std::collections::HashSet::new();

    if let Ok(entries) = fs::read_dir(&index_dir) {
        for entry in entries.flatten() {
            let path = entry.path();
            if path.extension().is_some_and(|ext| ext == "json") {
                if let Ok(content) = fs::read_to_string(&path) {
                    if let Ok(index) =
                        serde_json::from_str::<crate::chat::types::WorktreeIndex>(&content)
                    {
                        for session in &index.sessions {
                            referenced_ids.insert(session.id.clone());
                        }
                    }
                }
            }
        }
    }

    // Scan combined-contexts directory
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data dir: {e}"))?;
    let combined_dir = app_data_dir.join("combined-contexts");

    if !combined_dir.exists() {
        return Ok(0);
    }

    let mut deleted = 0u32;

    if let Ok(entries) = fs::read_dir(&combined_dir) {
        for entry in entries.flatten() {
            let path = entry.path();
            if let Some(filename) = path.file_name().and_then(|n| n.to_str()) {
                // Extract session ID from filename patterns:
                //   {session_id}-combined.md
                //   {session_id}-codex-combined.md
                // Check -codex-combined.md FIRST (it's a superset of -combined.md)
                let session_id = if let Some(id) = filename.strip_suffix("-codex-combined.md") {
                    Some(id)
                } else if let Some(id) = filename.strip_suffix("-combined.md") {
                    Some(id)
                } else {
                    None
                };

                if let Some(session_id) = session_id {
                    if !referenced_ids.contains(session_id) {
                        log::trace!("Deleting orphaned combined-context file: {filename}");
                        if let Err(e) = fs::remove_file(&path) {
                            log::warn!(
                                "Failed to delete orphaned combined-context file {filename}: {e}"
                            );
                        } else {
                            deleted += 1;
                        }
                    }
                }
            }
        }
    }

    if deleted > 0 {
        log::debug!("Cleaned up {deleted} orphaned combined-context files");
    }

    Ok(deleted)
}

// ============================================================================
// High-Level Session API (Backward Compatibility)
// ============================================================================

/// The `Session` a client sees: metadata plus the name of the session that
/// delegated to it (one extra metadata read, only for delegated sessions).
pub fn client_session(app: &AppHandle, metadata: &SessionMetadata) -> Session {
    let mut session = metadata.to_session();
    if let Some(link) = session.delegated_by.as_mut() {
        link.origin_name = load_metadata(app, &link.origin_session_id)
            .ok()
            .flatten()
            .map(|origin| origin.name);
    }
    session
}

/// Load all sessions for a worktree as WorktreeSessions (backward compatible API).
/// This is the main function used by commands.rs for session management.
pub fn load_sessions(
    app: &AppHandle,
    _worktree_path: &str,
    worktree_id: &str,
) -> Result<WorktreeSessions, String> {
    let index = load_index(app, worktree_id)?;

    // Load metadata for each session to build full Session objects
    let mut sessions = Vec::new();
    for entry in &index.sessions {
        let session = if let Ok(Some(metadata)) = load_metadata(app, &entry.id) {
            client_session(app, &metadata)
        } else {
            // No metadata found - create minimal session from index entry
            // Use resolved backend from preferences instead of hardcoded Claude
            let backend = super::commands::resolve_default_backend(app, Some(worktree_id));
            let execution_mode = super::commands::default_execution_policy(
                app,
                worktree_id,
                &backend,
                crate::load_preferences_sync(app)
                    .ok()
                    .map(|prefs| prefs.default_execution_mode),
            );
            let now = std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap_or_default()
                .as_secs();
            let mut session = Session {
                id: entry.id.clone(),
                name: entry.name.clone(),
                order: entry.order,
                created_at: now,
                updated_at: now,
                last_message_at: None,
                messages: vec![],
                message_count: Some(entry.message_count),
                total_usage: None,
                latest_usage: None,
                backend,
                claude_session_id: None,
                codex_thread_id: None,
                codex_goal: None,
                opencode_session_id: None,
                cursor_chat_id: None,
                pi_session_id: None,
                commandcode_session_id: None,
                grok_session_id: None,
                kimi_session_id: None,
                devin_session_id: None,
                kiro_session_id: None,
                devin_location: super::types::DevinLocation::Local,
                devin_config_options: None,
                devin_config_overrides: Default::default(),
                antigravity_session_id: None,
                muse_session_id: None,
                selected_model: None,
                selected_thinking_level: None,
                selected_effort_level: None,
                selected_provider: None,
                selected_execution_mode: None,
                selected_permission_mode: Some("yolo".to_string()),
                session_naming_completed: false,
                archived_at: entry.archived_at,
                last_opened_at: None,
                primary_surface: None,
                terminal_command: None,
                terminal_command_args: vec![],
                terminal_label: None,
                answered_questions: vec![],
                submitted_answers: std::collections::HashMap::new(),
                fixed_findings: vec![],
                review_results: None,
                pending_permission_denials: vec![],
                pending_codex_permission_requests: vec![],
                pending_opencode_permission_requests: vec![],
                pending_codex_command_approval_requests: vec![],
                pending_codex_user_input_requests: vec![],
                pending_codex_mcp_elicitation_requests: vec![],
                pending_codex_dynamic_tool_call_requests: vec![],
                denied_message_context: None,
                is_reviewing: false,
                status_override: None,
                waiting_for_input: false,
                waiting_for_input_type: None,
                approved_plan_message_ids: vec![],
                plan_file_path: None,
                pending_plan_message_id: None,
                enabled_mcp_servers: None,
                table_checked_rows: std::collections::HashMap::new(),
                hidden_table_checklists: vec![],
                pinned_tables: vec![],
                last_run_status: None,
                last_run_execution_mode: None,
                last_run_started_at: None,
                label: None,
                queued_messages: vec![],
                total_runs: 0,
                loaded_run_start_index: 0,
                scheduled_wakeup: None,
                delegated_by: None,
            };
            // Persist an explicit policy: a missing field reloads as legacy Plan.
            session.set_execution_policy(Some(execution_mode));
            session
        };
        sessions.push(session);
    }

    Ok(WorktreeSessions {
        worktree_id: index.worktree_id,
        sessions,
        active_session_id: index.active_session_id,
        default_model: None,
        version: index.version,
        branch_naming_completed: index.branch_naming_completed,
        deleted_session_activity_at: index.deleted_session_activity_at,
    })
}

/// Atomically modify sessions (backward compatible with old with_sessions_mut).
/// Updates both index and metadata files.
pub fn with_sessions_mut<F, T>(
    app: &AppHandle,
    _worktree_path: &str,
    worktree_id: &str,
    f: F,
) -> Result<T, String>
where
    F: FnOnce(&mut WorktreeSessions) -> Result<T, String>,
{
    // Hold the index lock for the full read-modify-write sequence.
    // This prevents lost updates when concurrent mutations run on the same worktree.
    let index_lock = get_index_lock(worktree_id);
    let _index_guard = index_lock.lock().unwrap();

    // Load current index and hydrate sessions from metadata.
    let mut index = load_index_internal(app, worktree_id)?;
    let mut hydrated_sessions = Vec::new();
    // Sessions as loaded from metadata. Unchanged ones are not written back:
    // every write fsyncs, and rewriting all sessions of a large worktree made
    // each mutation (create, cancel, state update) take about a second.
    let mut original_sessions = std::collections::HashMap::new();
    for entry in &index.sessions {
        let session = if let Some(metadata) = load_metadata_internal(app, &entry.id)? {
            let session = client_session(app, &metadata);
            if let Ok(value) = serde_json::to_value(&session) {
                original_sessions.insert(entry.id.clone(), value);
            }
            session
        } else {
            // No metadata found - create minimal session from index entry
            // Use resolved backend from preferences instead of hardcoded Claude
            let backend = super::commands::resolve_default_backend(app, Some(worktree_id));
            let execution_mode = super::commands::default_execution_policy(
                app,
                worktree_id,
                &backend,
                crate::load_preferences_sync(app)
                    .ok()
                    .map(|prefs| prefs.default_execution_mode),
            );
            let now = std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap_or_default()
                .as_secs();
            let mut session = Session {
                id: entry.id.clone(),
                name: entry.name.clone(),
                order: entry.order,
                created_at: now,
                updated_at: now,
                last_message_at: None,
                messages: vec![],
                message_count: Some(entry.message_count),
                total_usage: None,
                latest_usage: None,
                backend,
                claude_session_id: None,
                codex_thread_id: None,
                codex_goal: None,
                opencode_session_id: None,
                cursor_chat_id: None,
                pi_session_id: None,
                commandcode_session_id: None,
                grok_session_id: None,
                kimi_session_id: None,
                devin_session_id: None,
                kiro_session_id: None,
                devin_location: super::types::DevinLocation::Local,
                devin_config_options: None,
                devin_config_overrides: Default::default(),
                antigravity_session_id: None,
                muse_session_id: None,
                selected_model: None,
                selected_thinking_level: None,
                selected_effort_level: None,
                selected_provider: None,
                selected_execution_mode: None,
                selected_permission_mode: Some("yolo".to_string()),
                session_naming_completed: false,
                archived_at: entry.archived_at,
                last_opened_at: None,
                primary_surface: None,
                terminal_command: None,
                terminal_command_args: vec![],
                terminal_label: None,
                answered_questions: vec![],
                submitted_answers: std::collections::HashMap::new(),
                fixed_findings: vec![],
                review_results: None,
                pending_permission_denials: vec![],
                pending_codex_permission_requests: vec![],
                pending_opencode_permission_requests: vec![],
                pending_codex_command_approval_requests: vec![],
                pending_codex_user_input_requests: vec![],
                pending_codex_mcp_elicitation_requests: vec![],
                pending_codex_dynamic_tool_call_requests: vec![],
                denied_message_context: None,
                is_reviewing: false,
                status_override: None,
                waiting_for_input: false,
                waiting_for_input_type: None,
                approved_plan_message_ids: vec![],
                plan_file_path: None,
                pending_plan_message_id: None,
                enabled_mcp_servers: None,
                table_checked_rows: std::collections::HashMap::new(),
                hidden_table_checklists: vec![],
                pinned_tables: vec![],
                last_run_status: None,
                last_run_execution_mode: None,
                last_run_started_at: None,
                label: None,
                queued_messages: vec![],
                total_runs: 0,
                loaded_run_start_index: 0,
                scheduled_wakeup: None,
                delegated_by: None,
            };
            // Persist an explicit policy: a missing field reloads as legacy Plan.
            session.set_execution_policy(Some(execution_mode));
            session
        };
        hydrated_sessions.push(session);
    }

    let mut sessions = WorktreeSessions {
        worktree_id: index.worktree_id.clone(),
        sessions: hydrated_sessions,
        active_session_id: index.active_session_id.clone(),
        default_model: None,
        version: index.version,
        branch_naming_completed: index.branch_naming_completed,
        deleted_session_activity_at: index.deleted_session_activity_at,
    };

    // Apply mutation
    let result = f(&mut sessions)?;

    // Save changes back to index while still holding the same lock.
    index.active_session_id = sessions.active_session_id.clone();
    index.branch_naming_completed = sessions.branch_naming_completed;
    index.deleted_session_activity_at = sessions.deleted_session_activity_at;

    // Update index entries and track which sessions need metadata updates
    let mut session_ids_in_use: std::collections::HashSet<String> =
        std::collections::HashSet::new();

    for session in &sessions.sessions {
        session_ids_in_use.insert(session.id.clone());
        let updated_entry = SessionIndexEntry::from_session(session);

        if let Some(entry) = index.find_session_mut(&session.id) {
            *entry = updated_entry;
        } else {
            index.sessions.push(updated_entry);
        }
    }

    // Remove sessions that were deleted
    index
        .sessions
        .retain(|e| session_ids_in_use.contains(&e.id));

    save_index_internal(app, &index)?;

    // Save metadata for each changed session
    for session in &sessions.sessions {
        let unchanged = original_sessions
            .get(&session.id)
            .is_some_and(|original| serde_json::to_value(session).ok().as_ref() == Some(original));
        if unchanged {
            continue;
        }
        let lock = get_metadata_lock(&session.id);
        let _guard = lock.lock().unwrap();

        let existing = load_metadata_internal(app, &session.id)?;
        let prior = existing.as_ref().map(SessionMetadata::run_state_stamp);
        let mut metadata = existing.unwrap_or_else(|| {
            SessionMetadata::new(
                session.id.clone(),
                worktree_id.to_string(),
                session.name.clone(),
                session.order,
            )
        });

        metadata.update_from_session(session);
        save_metadata_internal(app, &metadata, prior)?;
    }

    Ok(result)
}

/// Get the index file path (for backward compatibility with old get_sessions_path)
pub fn get_sessions_path(app: &AppHandle, worktree_id: &str) -> Result<PathBuf, String> {
    get_index_path(app, worktree_id)
}

/// Load sessions by worktree_id only (for cleanup when worktree path may not exist)
pub fn load_sessions_by_id(app: &AppHandle, worktree_id: &str) -> Result<WorktreeSessions, String> {
    load_sessions(app, "", worktree_id)
}

fn move_session_between_indexes(
    source: &mut WorktreeIndex,
    target: &mut WorktreeIndex,
    metadata: &mut SessionMetadata,
    session_id: &str,
) -> Result<(), String> {
    if source.worktree_id == target.worktree_id {
        return Err("Source and target worktrees are the same".to_string());
    }
    if target
        .sessions
        .iter()
        .any(|session| session.id == session_id)
    {
        return Err(format!(
            "Session {session_id} already exists in target worktree"
        ));
    }
    let source_position = source
        .sessions
        .iter()
        .position(|session| session.id == session_id)
        .ok_or_else(|| format!("Session {session_id} not found in source worktree"))?;

    let mut entry = source.sessions.remove(source_position);
    entry.order = target.sessions.len() as u32;
    metadata.worktree_id = target.worktree_id.clone();
    metadata.order = entry.order;
    target.active_session_id = Some(session_id.to_string());
    target.sessions.push(entry);

    if source.active_session_id.as_deref() == Some(session_id) {
        source.active_session_id = source.sessions.first().map(|session| session.id.clone());
    }

    Ok(())
}

/// Move an existing session to another worktree without changing its identity or data files.
pub fn move_session(
    app: &AppHandle,
    source_worktree_id: &str,
    target_worktree_id: &str,
    session_id: &str,
) -> Result<(), String> {
    if source_worktree_id == target_worktree_id {
        return Err("Source and target worktrees are the same".to_string());
    }

    let (first_id, second_id) = if source_worktree_id < target_worktree_id {
        (source_worktree_id, target_worktree_id)
    } else {
        (target_worktree_id, source_worktree_id)
    };
    let first_lock = get_index_lock(first_id);
    let second_lock = get_index_lock(second_id);
    let _first_guard = first_lock.lock().unwrap();
    let _second_guard = second_lock.lock().unwrap();
    let metadata_lock = get_metadata_lock(session_id);
    let _metadata_guard = metadata_lock.lock().unwrap();

    let mut source = load_index_internal(app, source_worktree_id)?;
    let mut target = load_index_internal(app, target_worktree_id)?;
    let mut metadata = load_metadata_internal(app, session_id)?
        .ok_or_else(|| format!("Session {session_id} not found"))?;
    if metadata.worktree_id != source_worktree_id {
        return Err(format!(
            "Session {session_id} belongs to worktree {}, not {source_worktree_id}",
            metadata.worktree_id
        ));
    }

    let prior = metadata.run_state_stamp();
    move_session_between_indexes(&mut source, &mut target, &mut metadata, session_id)?;
    save_index_internal(app, &source)?;
    save_index_internal(app, &target)?;
    save_metadata_internal(app, &metadata, Some(prior))?;
    Ok(())
}

/// Get the path for a closed base session's preserved index file
/// (Backward compatible with old get_closed_base_sessions_path)
pub fn get_closed_base_sessions_path(app: &AppHandle, project_id: &str) -> Result<PathBuf, String> {
    get_base_index_path(app, project_id)
}

// ============================================================================
// Base Session Preservation
// ============================================================================

/// Restore sessions that an older Jean preserved when it closed a base session.
/// Loads from base-{project_id}.json and updates worktree_id
pub fn restore_base_sessions(
    app: &AppHandle,
    project_id: &str,
    new_worktree_id: &str,
) -> Result<Option<WorktreeIndex>, String> {
    let lock = get_index_lock(new_worktree_id);
    let _guard = lock.lock().unwrap();

    let preserved_path = get_base_index_path(app, project_id)?;

    if !preserved_path.exists() {
        log::trace!("No preserved base sessions found for project {project_id}");
        return Ok(None);
    }

    // Load the preserved index
    let contents = fs::read_to_string(&preserved_path)
        .map_err(|e| format!("Failed to read preserved index: {e}"))?;

    let mut index: WorktreeIndex = serde_json::from_str(&contents)
        .map_err(|e| format!("Failed to parse preserved index: {e}"))?;

    // Update the worktree_id to the new one
    index.worktree_id = new_worktree_id.to_string();

    // Save to the new location
    save_index_internal(app, &index)?;

    // Session metadata must follow the index when a base worktree is reopened.
    for entry in &index.sessions {
        let metadata_lock = get_metadata_lock(&entry.id);
        let _metadata_guard = metadata_lock.lock().unwrap();
        if let Some(mut metadata) = load_metadata_internal(app, &entry.id)? {
            let prior = metadata.run_state_stamp();
            metadata.worktree_id = new_worktree_id.to_string();
            save_metadata_internal(app, &metadata, Some(prior))?;
        }
    }

    // Delete the preserved file
    fs::remove_file(&preserved_path).map_err(|e| {
        log::warn!("Failed to delete preserved index file: {e}");
        format!("Failed to delete preserved index: {e}")
    })?;

    log::trace!(
        "Restored {} sessions for base session {new_worktree_id}",
        index.sessions.len()
    );

    Ok(Some(index))
}

// ============================================================================
// Saved Contexts (unchanged from original)
// ============================================================================

/// Get the images directory path in app data directory (creates if not exists)
/// Used for storing pasted images: ~/Library/Application Support/<app>/pasted-images/
pub fn get_images_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;

    let path = app_data_dir.join("pasted-images");

    fs::create_dir_all(&path).map_err(|e| format!("Failed to create images directory: {e}"))?;

    Ok(path)
}

/// Get the pastes directory path in app data directory (creates if not exists)
/// Used for storing pasted text files: ~/Library/Application Support/<app>/pasted-texts/
pub fn get_pastes_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;

    let path = app_data_dir.join("pasted-texts");

    fs::create_dir_all(&path).map_err(|e| format!("Failed to create pastes directory: {e}"))?;

    Ok(path)
}

/// Get the saved contexts directory path in app data directory (creates if not exists)
/// Used for storing conversation context summaries: ~/Library/Application Support/<app>/session-context/
pub fn get_saved_contexts_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;

    let path = app_data_dir.join("session-context");

    fs::create_dir_all(&path)
        .map_err(|e| format!("Failed to create session-context directory: {e}"))?;

    Ok(path)
}

/// Get the saved contexts metadata file path
pub fn get_saved_contexts_metadata_path(app: &AppHandle) -> Result<PathBuf, String> {
    let contexts_dir = get_saved_contexts_dir(app)?;
    Ok(contexts_dir.join("session-context-metadata.json"))
}

/// Load saved contexts metadata (returns empty if file doesn't exist or is corrupt)
pub fn load_saved_contexts_metadata(app: &AppHandle) -> SavedContextsMetadata {
    let path = match get_saved_contexts_metadata_path(app) {
        Ok(p) => p,
        Err(_) => return SavedContextsMetadata::default(),
    };

    if !path.exists() {
        return SavedContextsMetadata::default();
    }

    match fs::read_to_string(&path) {
        Ok(contents) => serde_json::from_str(&contents).unwrap_or_default(),
        Err(_) => SavedContextsMetadata::default(),
    }
}

/// Save saved contexts metadata (atomic write: temp file + rename, with locking)
pub fn save_saved_contexts_metadata(
    app: &AppHandle,
    metadata: &SavedContextsMetadata,
) -> Result<(), String> {
    let _lock = SAVED_CONTEXTS_LOCK.lock().unwrap();

    let path = get_saved_contexts_metadata_path(app)?;
    let json = serde_json::to_string_pretty(metadata)
        .map_err(|e| format!("Failed to serialize metadata: {e}"))?;

    crate::platform::write_file_atomically(&path, json.as_bytes())
        .map_err(|error| format!("Failed to save metadata file: {error}"))?;

    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::chat::types::RunStatus;

    fn running_run(run_id: &str) -> crate::chat::types::RunEntry {
        crate::chat::types::RunEntry {
            run_id: run_id.to_string(),
            user_message_id: format!("{run_id}-user"),
            user_message: "hi".to_string(),
            model: None,
            execution_mode: None,
            thinking_level: None,
            effort_level: None,
            backend: None,
            custom_profile_name: None,
            started_at: 1,
            ended_at: None,
            status: RunStatus::Running,
            assistant_message_id: None,
            cancelled: false,
            provider_rejected: false,
            recovered: false,
            claude_session_id: None,
            pid: None,
            usage: None,
            codex_thread_id: None,
            codex_turn_id: None,
            opencode_turn: None,
            cursor_chat_id: None,
            grok_session_id: None,
            kimi_session_id: None,
            kiro_session_id: None,
            devin_session_id: None,
            antigravity_session_id: None,
            muse_session_id: None,
            checkpoint_id: None,
        }
    }

    #[test]
    fn status_version_bumps_on_every_persisted_transition_and_survives_reload() {
        let temp = tempfile::tempdir().unwrap();
        let app = AppHandle::new(temp.path().to_path_buf(), temp.path().to_path_buf()).unwrap();
        // Create through the index so the session-sync path below finds it.
        with_sessions_mut(&app, "", "wt", |sessions| {
            let mut session = Session::new(
                "Session".to_string(),
                1,
                super::super::types::Backend::Claude,
            );
            session.id = "s1".to_string();
            sessions.sessions.push(session);
            Ok(())
        })
        .unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            0
        );

        // start_run shape: closure path appends a running run.
        with_existing_metadata_mut(&app, "s1", |m| m.runs.push(running_run("r1"))).unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            1
        );

        // Unrelated edit through the same path: no bump.
        with_existing_metadata_mut(&app, "s1", |m| m.name = "Renamed".into()).unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            1
        );

        // complete / cancel / crash shape.
        with_existing_metadata_mut(&app, "s1", |m| {
            m.runs[0].status = RunStatus::Completed;
            m.runs[0].assistant_message_id = Some("a1".into());
        })
        .unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            2
        );

        // Waiting flag persisted through the load-then-save path.
        let mut copy = load_metadata(&app, "s1").unwrap().unwrap();
        copy.waiting_for_input = true;
        save_metadata(&app, &copy).unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            3
        );

        // with_metadata_mut (run writer path) on an existing session.
        with_metadata_mut(&app, "s1", "wt", "Session", 0, |m| {
            m.runs.push(running_run("r2"));
            Ok(())
        })
        .unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            4
        );

        // Session sync path (UI state written back through with_sessions_mut).
        with_sessions_mut(&app, "", "wt", |sessions| {
            let session = sessions.find_session_mut("s1").unwrap();
            session.waiting_for_input = false;
            Ok(())
        })
        .unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            5
        );
    }

    #[test]
    fn status_version_never_goes_backwards_from_a_stale_copy() {
        let temp = tempfile::tempdir().unwrap();
        let app = AppHandle::new(temp.path().to_path_buf(), temp.path().to_path_buf()).unwrap();
        let mut metadata = SessionMetadata::new("s1".into(), "wt".into(), "Session".into(), 0);
        metadata.runs.push(running_run("r1"));
        save_metadata(&app, &metadata).unwrap();
        let stale = load_metadata(&app, "s1").unwrap().unwrap();

        with_existing_metadata_mut(&app, "s1", |m| m.runs[0].status = RunStatus::Cancelled)
            .unwrap();
        with_existing_metadata_mut(&app, "s1", |m| m.waiting_for_input = true).unwrap();
        let newest = load_metadata(&app, "s1").unwrap().unwrap().status_version;
        assert_eq!(newest, stale.status_version + 2);

        // A writer holding the stale copy rewrites it unchanged: the on-disk
        // run state differs from this copy, so the version still advances.
        save_metadata(&app, &stale).unwrap();
        assert_eq!(
            load_metadata(&app, "s1").unwrap().unwrap().status_version,
            newest + 1
        );
    }

    #[test]
    fn restoring_base_sessions_updates_metadata_owner() {
        let temp = tempfile::tempdir().unwrap();
        let app = AppHandle::new(temp.path().to_path_buf(), temp.path().to_path_buf()).unwrap();
        let index = load_index(&app, "old-base").unwrap();
        let entry = &index.sessions[0];
        let mut metadata = SessionMetadata::new(
            entry.id.clone(),
            "old-base".to_string(),
            entry.name.clone(),
            entry.order,
        );
        metadata.codex_thread_id = Some("resume-thread".to_string());
        save_metadata(&app, &metadata).unwrap();
        fs::rename(
            get_index_path(&app, "old-base").unwrap(),
            get_base_index_path(&app, "project").unwrap(),
        )
        .unwrap();

        let restored = restore_base_sessions(&app, "project", "new-base")
            .unwrap()
            .unwrap();
        let metadata = load_metadata(&app, &entry.id).unwrap().unwrap();
        assert_eq!(restored.worktree_id, "new-base");
        assert_eq!(metadata.worktree_id, "new-base");
        assert_eq!(metadata.codex_thread_id.as_deref(), Some("resume-thread"));
    }

    #[test]
    fn with_sessions_mut_only_writes_changed_sessions() {
        let temp = tempfile::tempdir().unwrap();
        let app = AppHandle::new(temp.path().to_path_buf(), temp.path().to_path_buf()).unwrap();
        let (renamed_id, other_id) = with_sessions_mut(&app, "", "wt", |sessions| {
            let other = Session::new("Other".to_string(), 1, super::super::types::Backend::Claude);
            let ids = (sessions.sessions[0].id.clone(), other.id.clone());
            sessions.sessions.push(other);
            Ok(ids)
        })
        .unwrap();

        with_sessions_mut(&app, "", "wt", |sessions| {
            // A run writer updates the other session while this mutation runs.
            let mut metadata = load_metadata_internal(&app, &other_id).unwrap().unwrap();
            let prior = metadata.run_state_stamp();
            metadata.claude_session_id = Some("written-by-run".to_string());
            save_metadata_internal(&app, &metadata, Some(prior)).unwrap();

            sessions.find_session_mut(&renamed_id).unwrap().name = "Renamed".to_string();
            Ok(())
        })
        .unwrap();

        let renamed = load_metadata(&app, &renamed_id).unwrap().unwrap();
        let other = load_metadata(&app, &other_id).unwrap().unwrap();
        assert_eq!(renamed.name, "Renamed");
        assert_eq!(other.claude_session_id.as_deref(), Some("written-by-run"));
    }

    #[test]
    fn move_session_between_indexes_reassigns_complete_session() {
        let moved_entry = SessionIndexEntry {
            id: "session-move".to_string(),
            name: "Investigate bug".to_string(),
            order: 4,
            message_count: 12,
            archived_at: None,
            unread_summary: None,
        };
        let remaining_entry = SessionIndexEntry {
            id: "session-stays".to_string(),
            name: "Other work".to_string(),
            order: 1,
            message_count: 3,
            archived_at: None,
            unread_summary: None,
        };
        let mut source = WorktreeIndex {
            worktree_id: "source".to_string(),
            active_session_id: Some(moved_entry.id.clone()),
            sessions: vec![moved_entry.clone(), remaining_entry.clone()],
            version: 1,
            branch_naming_completed: true,
            deleted_session_activity_at: None,
        };
        let target_existing = SessionIndexEntry {
            id: "target-existing".to_string(),
            name: "Existing".to_string(),
            order: 0,
            message_count: 0,
            archived_at: None,
            unread_summary: None,
        };
        let mut target = WorktreeIndex {
            worktree_id: "target".to_string(),
            active_session_id: Some(target_existing.id.clone()),
            sessions: vec![target_existing],
            version: 1,
            branch_naming_completed: true,
            deleted_session_activity_at: None,
        };
        let mut metadata = SessionMetadata::new(
            moved_entry.id.clone(),
            source.worktree_id.clone(),
            moved_entry.name.clone(),
            moved_entry.order,
        );
        metadata.claude_session_id = Some("claude-resume-id".to_string());

        move_session_between_indexes(&mut source, &mut target, &mut metadata, "session-move")
            .expect("move session");

        assert_eq!(source.sessions.len(), 1);
        assert_eq!(source.sessions[0].id, remaining_entry.id);
        assert_eq!(source.active_session_id.as_deref(), Some("session-stays"));
        assert_eq!(target.active_session_id.as_deref(), Some("session-move"));
        assert_eq!(target.sessions.len(), 2);
        assert_eq!(target.sessions[1].id, "session-move");
        assert_eq!(target.sessions[1].order, 1);
        assert_eq!(metadata.worktree_id, "target");
        assert_eq!(metadata.order, 1);
        assert_eq!(
            metadata.claude_session_id.as_deref(),
            Some("claude-resume-id")
        );
    }

    #[test]
    fn move_session_between_indexes_rejects_invalid_moves_without_mutation() {
        let entry = SessionIndexEntry {
            id: "session-1".to_string(),
            name: "Session 1".to_string(),
            order: 0,
            message_count: 0,
            archived_at: None,
            unread_summary: None,
        };
        let source = WorktreeIndex {
            worktree_id: "source".to_string(),
            active_session_id: Some(entry.id.clone()),
            sessions: vec![entry.clone()],
            version: 1,
            branch_naming_completed: true,
            deleted_session_activity_at: None,
        };
        let target = WorktreeIndex {
            worktree_id: "target".to_string(),
            active_session_id: Some(entry.id.clone()),
            sessions: vec![entry],
            version: 1,
            branch_naming_completed: true,
            deleted_session_activity_at: None,
        };
        let metadata = SessionMetadata::new(
            "session-1".to_string(),
            "source".to_string(),
            "Session 1".to_string(),
            0,
        );
        let mut actual_source = source.clone();
        let mut actual_target = target.clone();
        let mut actual_metadata = metadata.clone();

        let error = move_session_between_indexes(
            &mut actual_source,
            &mut actual_target,
            &mut actual_metadata,
            "session-1",
        )
        .unwrap_err();

        assert!(error.contains("already exists"));
        assert_eq!(actual_source.sessions.len(), source.sessions.len());
        assert_eq!(actual_target.sessions.len(), target.sessions.len());
        assert_eq!(actual_metadata.worktree_id, metadata.worktree_id);
    }

    #[test]
    fn test_sanitize_filename() {
        // Basic alphanumeric
        assert_eq!(sanitize_filename("test-id"), "test-id");
        assert_eq!(sanitize_filename("test_id"), "test_id");
        assert_eq!(sanitize_filename("TestId123"), "TestId123");

        // Special characters get replaced with dashes
        assert_eq!(sanitize_filename("test/id"), "test-id");
        assert_eq!(sanitize_filename("test:id"), "test-id");
        assert_eq!(sanitize_filename("test id"), "test-id");
        assert_eq!(sanitize_filename("test.id"), "test-id");

        // UUID-like strings
        assert_eq!(
            sanitize_filename("550e8400-e29b-41d4-a716-446655440000"),
            "550e8400-e29b-41d4-a716-446655440000"
        );
    }

    #[test]
    fn test_worktree_index_new() {
        let index = WorktreeIndex::new("test-worktree".to_string());

        assert_eq!(index.worktree_id, "test-worktree");
        assert_eq!(index.sessions.len(), 1);
        assert_eq!(index.sessions[0].name, "Session 1");
        assert_eq!(index.sessions[0].message_count, 0);
        assert_eq!(index.version, 1);
    }

    #[test]
    fn test_worktree_index_new_empty() {
        let index = WorktreeIndex::new_empty("test-worktree".to_string());

        assert_eq!(index.worktree_id, "test-worktree");
        assert_eq!(index.sessions.len(), 0);
        assert!(index.active_session_id.is_none());
        assert_eq!(index.version, 1);
        assert!(index.branch_naming_completed);
    }

    #[test]
    fn test_worktree_index_find_methods() {
        let mut index = WorktreeIndex::new("test".to_string());
        let session_id = index.sessions[0].id.clone();

        // Test find_session
        let found = index.find_session(&session_id);
        assert!(found.is_some());
        assert_eq!(found.unwrap().name, "Session 1");

        // Test find_session with non-existent ID
        let not_found = index.find_session("non-existent");
        assert!(not_found.is_none());

        // Test find_session_mut
        let found_mut = index.find_session_mut(&session_id);
        assert!(found_mut.is_some());
        found_mut.unwrap().name = "Updated Name".to_string();

        // Verify mutation worked
        assert_eq!(index.sessions[0].name, "Updated Name");
    }

    #[test]
    fn test_next_session_number() {
        let mut index = WorktreeIndex::new("test".to_string());

        // Start with 1 session, so next is 2
        assert_eq!(index.sessions.len(), 1);
        assert_eq!(index.next_session_number(), 2);

        // Add another session
        index.sessions.push(SessionIndexEntry {
            id: "sess-2".to_string(),
            name: "Session 2".to_string(),
            order: 1,
            message_count: 0,
            archived_at: None,
            unread_summary: None,
        });
        assert_eq!(index.sessions.len(), 2);
        assert_eq!(index.next_session_number(), 3);
    }

    #[test]
    fn test_session_metadata_new() {
        let metadata = SessionMetadata::new(
            "sess-123".to_string(),
            "wt-456".to_string(),
            "Test Session".to_string(),
            0,
        );

        assert_eq!(metadata.id, "sess-123");
        assert_eq!(metadata.worktree_id, "wt-456");
        assert_eq!(metadata.name, "Test Session");
        assert_eq!(metadata.order, 0);
        assert!(metadata.runs.is_empty());
        assert_eq!(metadata.version, 1);
    }

    #[test]
    fn find_session_worktree_id_reads_index_files() {
        let temp = tempfile::tempdir().expect("temp dir");
        let index = serde_json::json!({
            "worktree_id": "wt-1",
            "sessions": [{ "id": "s-1" }, { "id": "s-2" }],
        });
        std::fs::write(temp.path().join("wt-1.json"), index.to_string()).unwrap();
        std::fs::write(temp.path().join("broken.json"), "{ s-3").unwrap();
        assert_eq!(
            find_session_worktree_id_in_dir(temp.path(), "s-2").unwrap(),
            Some("wt-1".to_string())
        );
        assert_eq!(
            find_session_worktree_id_in_dir(temp.path(), "s-3").unwrap(),
            None
        );
        // A substring match alone (no session with that ID) is not a match.
        assert_eq!(
            find_session_worktree_id_in_dir(temp.path(), "s-").unwrap(),
            None
        );
    }

    #[test]
    fn test_cleanup_orphaned_session_indexes_keeps_linked_and_base_indexes() {
        use std::collections::HashSet;

        let temp = tempfile::tempdir().expect("temp dir");
        let index_dir = temp.path();

        std::fs::write(index_dir.join("wt-1.json"), "{}").expect("write linked index");
        std::fs::write(index_dir.join("base-project-1.json"), "{}").expect("write base index");
        std::fs::write(index_dir.join("orphan-wt.json"), "{}").expect("write orphan index");
        std::fs::write(index_dir.join("base-old-project.json"), "{}").expect("write stale base");
        std::fs::write(index_dir.join("notes.txt"), "ignore").expect("write non-json");

        let valid_stems = HashSet::from(["wt-1".to_string(), "base-project-1".to_string()]);

        let deleted =
            cleanup_orphaned_session_indexes_in_dir(index_dir, &valid_stems).expect("cleanup");

        assert_eq!(deleted, 2);
        assert!(index_dir.join("wt-1.json").exists());
        assert!(index_dir.join("base-project-1.json").exists());
        assert!(!index_dir.join("orphan-wt.json").exists());
        assert!(!index_dir.join("base-old-project.json").exists());
        assert!(index_dir.join("notes.txt").exists());
    }

    #[test]
    fn test_collect_session_pasted_paths_includes_cancelled_runs() {
        let mut metadata = SessionMetadata::new(
            "session-1".to_string(),
            "worktree-1".to_string(),
            "Session 1".to_string(),
            0,
        );
        metadata.runs.push(
            serde_json::from_value(serde_json::json!({
                "run_id": "run-1",
                "user_message_id": "message-1",
                "user_message": "Cancelled prompt\n\n[Image attached: /tmp/pasted-images/image.png - Use the Read tool to view this image]\n[Text file attached: /tmp/pasted-texts/paste.txt - Use the Read tool to view this file]",
                "started_at": 1,
                "ended_at": 2,
                "status": "cancelled",
                "cancelled": true
            }))
            .expect("run entry"),
        );
        metadata.queued_messages.push(serde_json::json!({
            "pendingImages": [{ "path": "/tmp/pasted-images/queued.png" }],
            "pendingTextFiles": [{ "path": "/tmp/pasted-texts/queued.txt" }]
        }));

        let paths = collect_session_pasted_paths(&metadata);

        assert_eq!(
            paths,
            vec![
                "/tmp/pasted-images/image.png".to_string(),
                "/tmp/pasted-images/queued.png".to_string(),
                "/tmp/pasted-texts/paste.txt".to_string(),
                "/tmp/pasted-texts/queued.txt".to_string(),
            ]
        );
    }

    #[test]
    fn test_session_pasted_paths_safe_to_delete_keeps_shared_images() {
        let mut source = SessionMetadata::new(
            "source".to_string(),
            "worktree-1".to_string(),
            "Source".to_string(),
            0,
        );
        source.runs.push(
            serde_json::from_value(serde_json::json!({
                "run_id": "run-1",
                "user_message_id": "message-1",
                "user_message": "[Image attached: /tmp/pasted-images/shared.png - Use the Read tool to view this image]",
                "started_at": 1,
                "status": "completed"
            }))
            .expect("run entry"),
        );
        let mut fork = source.clone();
        fork.id = "fork".to_string();

        let paths = session_pasted_paths_safe_to_delete(&source, [&fork]);

        assert!(paths.is_empty());
    }
}
