use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{SystemTime, UNIX_EPOCH};
use tauri::AppHandle;

use super::git::{get_github_remotes, get_repo_identifier, GitHubRemote};
use crate::gh_cli::config::resolve_gh_binary;
use crate::projects::provider::{resolve_git_provider, GitProvider};

/// True when the project resolves to the GitLab provider, so the GitHub
/// commands below should delegate to [`super::gitlab_issues`].
fn is_gitlab_project(project_path: &str) -> bool {
    resolve_git_provider(project_path).0 == GitProvider::Gitlab
}

pub(super) fn gh_command(gh: &Path, project_path: &str) -> Command {
    crate::platform::resolved_cli_command(gh, Some(Path::new(project_path)))
}

// =============================================================================
// GitHub Types
// =============================================================================

/// GitHub issue label
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GitHubLabel {
    pub name: String,
    pub color: String,
}

pub fn parse_github_labels_response(stdout: &str) -> Result<Vec<GitHubLabel>, String> {
    serde_json::from_str(stdout).map_err(|e| format!("Failed to parse gh labels response: {e}"))
}

/// GitHub user/author
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GitHubAuthor {
    pub login: String,
}

/// GitHub issue from list response
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubIssue {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub state: String,
    pub labels: Vec<GitHubLabel>,
    pub created_at: String,
    pub author: GitHubAuthor,
    /// `owner/name` of the GitHub repository this issue came from.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo: Option<String>,
    /// Git remote that points at `repo` (`origin`, `upstream`, …).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub remote: Option<String>,
}

/// GitHub comment
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubComment {
    pub body: String,
    pub author: GitHubAuthor,
    pub created_at: String,
}

/// GitHub issue detail with comments (from gh issue view)
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubIssueDetail {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub state: String,
    pub labels: Vec<GitHubLabel>,
    pub created_at: String,
    pub author: GitHubAuthor,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub comments: Vec<GitHubComment>,
}

/// Result of listing GitHub issues, includes total count for pagination awareness
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubIssueListResult {
    pub issues: Vec<GitHubIssue>,
    pub total_count: u32,
}

fn is_github_issue(value: &serde_json::Value) -> bool {
    value
        .get("url")
        .and_then(serde_json::Value::as_str)
        .is_some_and(|url| url.contains("/issues/"))
}

fn parse_github_issues_response(stdout: &str) -> Result<Vec<GitHubIssue>, String> {
    let values: Vec<serde_json::Value> =
        serde_json::from_str(stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;

    values
        .into_iter()
        .filter(is_github_issue)
        .map(|value| {
            serde_json::from_value(value).map_err(|e| format!("Failed to parse gh response: {e}"))
        })
        .collect()
}

fn parse_github_issue_response(stdout: &str) -> Result<GitHubIssue, String> {
    let value: serde_json::Value =
        serde_json::from_str(stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;
    if !is_github_issue(&value) {
        return Err("GitHub item is not an issue".to_string());
    }

    serde_json::from_value(value).map_err(|e| format!("Failed to parse gh response: {e}"))
}

fn parse_github_issue_detail_response(stdout: &str) -> Result<GitHubIssueDetail, String> {
    let value: serde_json::Value =
        serde_json::from_str(stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;
    if !is_github_issue(&value) {
        return Err("GitHub item is not an issue".to_string());
    }

    serde_json::from_value(value).map_err(|e| format!("Failed to parse gh response: {e}"))
}

pub async fn list_github_labels(
    app: AppHandle,
    project_path: String,
) -> Result<Vec<GitHubLabel>, String> {
    log::trace!("Listing GitHub labels for {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::list_labels(&app, &project_path).await;
    }
    let gh = resolve_gh_binary(&app);
    let output = gh_command(&gh, &project_path)
        .args(["label", "list", "--json", "name,color", "-L", "1000"])
        .output()
        .map_err(|e| format!("Failed to run gh label list: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("Could not resolve") {
            return Err("Could not resolve repository. Is this a GitHub repository?".to_string());
        }
        return Err(format!("gh label list failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let mut labels = parse_github_labels_response(&stdout)?;
    labels.sort_by_key(|label| label.name.to_lowercase());
    Ok(labels)
}

/// Issue context to pass when creating a worktree
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct IssueContext {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub comments: Vec<GitHubComment>,
    /// `owner/name` when the issue is not the gh-selected repository.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo: Option<String>,
}

/// Detect gh errors caused by a directory that cannot be resolved to a GitHub
/// repository. Some of these messages include "gh auth login" as a suggestion,
/// but they are not authentication failures.
fn is_unsupported_github_repo_error(stderr: &str) -> bool {
    let lower = stderr.to_lowercase();
    lower.contains("none of the git remotes configured")
        || lower.contains("no git remotes found")
        || lower.contains("known github host")
        || lower.contains("not a github repository")
        || lower.contains("remote url is not a github repository")
        || lower.contains("could not resolve repository")
        || lower.contains("not a git repository")
}

pub(super) fn is_gh_cli_auth_error(stderr: &str) -> bool {
    if is_unsupported_github_repo_error(stderr) {
        return false;
    }

    let lower = stderr.to_lowercase();
    lower.contains("gh auth login")
        || lower.contains("not authenticated")
        || lower.contains("requires authentication")
        || lower.contains("authentication required")
        || lower.contains("bad credentials")
}

/// A GitHub repository reached through one of the project's git remotes.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct LinkedGitHubRepo {
    pub remote: String,
    /// `owner/name`
    pub repo: String,
}

/// `owner/name` from a GitHub remote URL.
///
/// Accepts HTTPS and SSH forms. `get_github_remotes` normalizes SSH to HTTPS
/// first; parsing SSH here keeps a raw remote list from dropping the origin.
pub fn github_repo_slug(url: &str) -> Option<String> {
    let url = url.trim().trim_end_matches('/').trim_end_matches(".git");
    let path = url
        .strip_prefix("https://github.com/")
        .or_else(|| url.strip_prefix("http://github.com/"))
        .or_else(|| url.strip_prefix("ssh://git@github.com/"))
        .or_else(|| url.strip_prefix("git@github.com:"))?;
    let (owner, name) = path.split_once('/')?;
    if owner.is_empty() || name.is_empty() || name.contains('/') {
        return None;
    }
    Some(format!("{owner}/{name}"))
}

/// GitHub remotes, origin first, one entry per `owner/name`.
pub fn linked_github_repos(remotes: &[GitHubRemote]) -> Vec<LinkedGitHubRepo> {
    let mut seen = std::collections::BTreeSet::new();
    let mut linked = Vec::new();
    for remote in remotes {
        let Some(repo) = github_repo_slug(&remote.url) else {
            continue;
        };
        if seen.insert(repo.clone()) {
            linked.push(LinkedGitHubRepo {
                remote: remote.name.clone(),
                repo,
            });
        }
    }
    linked
}

fn linked_github_repos_at(project_path: &str) -> Vec<LinkedGitHubRepo> {
    match get_github_remotes(project_path) {
        Ok(remotes) => linked_github_repos(&remotes),
        Err(error) => {
            log::debug!("Could not list GitHub remotes for {project_path}: {error}");
            Vec::new()
        }
    }
}

/// Remote name whose URL is `owner/name`, if one is configured.
pub fn remote_name_for_github_repo(project_path: &str, repo: &str) -> Option<String> {
    let repo = repo.trim();
    if repo.is_empty() {
        return None;
    }
    linked_github_repos_at(project_path)
        .into_iter()
        .find(|linked| linked.repo == repo)
        .map(|linked| linked.remote)
}

/// Context-file key for a source repository, falling back to the origin remote.
pub fn context_repo_key(project_path: &str, repo: Option<&str>) -> Result<String, String> {
    if let Some(slug) = repo.map(str::trim).filter(|slug| !slug.is_empty()) {
        if let Some((owner, name)) = slug.split_once('/') {
            if !owner.is_empty() && !name.is_empty() {
                return Ok(format!("{owner}-{name}"));
            }
        }
    }
    Ok(get_repo_identifier(project_path)?.to_key())
}

/// Identity that keeps issue #12 on two repositories distinct.
pub fn github_item_key(repo: Option<&str>, number: u32) -> String {
    match repo.map(str::trim).filter(|repo| !repo.is_empty()) {
        Some(repo) => format!("{repo}#{number}"),
        None => format!("#{number}"),
    }
}

fn apply_repo_flag(command: &mut std::process::Command, repo: Option<&str>) {
    if let Some(repo) = repo.map(str::trim).filter(|repo| !repo.is_empty()) {
        command.arg("--repo").arg(repo);
    }
}

fn stamp_issue(mut issue: GitHubIssue, source: Option<&LinkedGitHubRepo>) -> GitHubIssue {
    if let Some(source) = source {
        issue.repo = Some(source.repo.clone());
        issue.remote = Some(source.remote.clone());
    }
    issue
}

fn stamp_pr(mut pr: GitHubPullRequest, source: Option<&LinkedGitHubRepo>) -> GitHubPullRequest {
    if let Some(source) = source {
        pr.repo = Some(source.repo.clone());
        pr.remote = Some(source.remote.clone());
    }
    pr
}

fn is_missing_github_item(stderr: &str) -> bool {
    let lower = stderr.to_lowercase();
    lower.contains("not found") || lower.contains("could not resolve")
}

/// List GitHub issues for a repository
///
/// Uses `gh issue list` to fetch issues from the repository.
/// - state: "open", "closed", or "all" (default: "open")
/// - Returns up to 100 issues sorted by creation date (newest first)
/// - Includes total_count from GitHub search API for accurate badge display
fn collect_linked<T>(
    project_path: &str,
    mut query: impl FnMut(Option<&LinkedGitHubRepo>) -> Result<T, String>,
) -> Result<Vec<T>, String> {
    let repos = linked_github_repos_at(project_path);
    if repos.is_empty() {
        return Ok(vec![query(None)?]);
    }

    let mut values = Vec::new();
    let mut errors = Vec::new();
    for repo in &repos {
        match query(Some(repo)) {
            Ok(value) => values.push(value),
            Err(error) => {
                if is_gh_cli_auth_error(&error) {
                    return Err(error);
                }
                log::warn!(
                    "Skipping GitHub remote {} ({}): {error}",
                    repo.remote,
                    repo.repo
                );
                errors.push(error);
            }
        }
    }
    if values.is_empty() {
        return Err(errors
            .into_iter()
            .next()
            .unwrap_or_else(|| "GitHub query failed".to_string()));
    }
    Ok(values)
}

fn list_github_issues_once(
    gh: &std::path::Path,
    project_path: &str,
    state_arg: &str,
    source: Option<&LinkedGitHubRepo>,
) -> Result<GitHubIssueListResult, String> {
    let mut command = gh_command(gh, project_path);
    command.args([
        "issue",
        "list",
        "--json",
        "number,title,body,state,labels,createdAt,author,url",
        "-L",
        "1000",
        "--state",
        state_arg,
    ]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh issue list: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("Could not resolve") {
            return Err("Could not resolve repository. Is this a GitHub repository?".to_string());
        }
        return Err(format!("gh issue list failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let issues = parse_github_issues_response(&stdout)?
        .into_iter()
        .map(|issue| stamp_issue(issue, source))
        .collect::<Vec<_>>();

    let total_count = get_issue_total_count(
        gh,
        project_path,
        state_arg,
        source.map(|source| source.repo.as_str()),
    )
    .unwrap_or(issues.len() as u32);

    Ok(GitHubIssueListResult {
        issues,
        total_count,
    })
}

pub async fn list_github_issues(
    app: AppHandle,
    project_path: String,
    state: Option<String>,
) -> Result<GitHubIssueListResult, String> {
    log::trace!("Listing GitHub issues for {project_path} with state: {state:?}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::list_issues(&app, &project_path, state).await;
    }
    let gh = resolve_gh_binary(&app);
    let state_arg = state.unwrap_or_else(|| "open".to_string());
    let results = collect_linked(&project_path, |source| {
        list_github_issues_once(&gh, &project_path, &state_arg, source)
    })?;

    let mut issues = Vec::new();
    let mut total_count = 0u32;
    for result in results {
        total_count = total_count.saturating_add(result.total_count);
        issues.extend(result.issues);
    }

    log::trace!("Found {} issues (total: {total_count})", issues.len());
    Ok(GitHubIssueListResult {
        issues,
        total_count,
    })
}

#[derive(Deserialize)]
struct IssueLabelsEntry {
    number: u32,
    #[serde(default)]
    labels: Vec<GitHubLabel>,
}

/// Lightweight open-issue listing for Mr. Robot scans: numbers and labels only.
///
/// Unlike `list_github_issues` this skips bodies and the search-API total count
/// (search has a low rate limit), and runs `gh` off the async runtime.
pub async fn list_open_issue_labels(
    app: AppHandle,
    project_path: String,
) -> Result<Vec<crate::auto_fix::types::AutoFixIssueCandidate>, String> {
    let gh = resolve_gh_binary(&app);
    let output = tokio::task::spawn_blocking(move || {
        gh_command(&gh, &project_path)
            .args([
                "issue",
                "list",
                "--json",
                "number,labels",
                "-L",
                "1000",
                "--state",
                "open",
            ])
            .output()
    })
    .await
    .map_err(|e| format!("Failed to run gh issue list: {e}"))?
    .map_err(|e| format!("Failed to run gh issue list: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        return Err(format!("gh issue list failed: {}", stderr.trim()));
    }

    let entries: Vec<IssueLabelsEntry> = serde_json::from_slice(&output.stdout)
        .map_err(|e| format!("Failed to parse gh issue list output: {e}"))?;
    Ok(entries
        .into_iter()
        .map(|entry| crate::auto_fix::types::AutoFixIssueCandidate {
            number: entry.number,
            labels: entry.labels.into_iter().map(|label| label.name).collect(),
        })
        .collect())
}

/// Get accurate total issue count from GitHub search API
///
/// Uses `gh api search/issues` to get the real total count without fetching all issues.
/// Falls back to None on any error so callers can use issues.len() instead.
fn get_issue_total_count(
    gh: &Path,
    project_path: &str,
    state: &str,
    repo: Option<&str>,
) -> Option<u32> {
    let repo_slug = match repo.map(str::trim).filter(|repo| !repo.is_empty()) {
        Some(repo) => repo.to_string(),
        None => {
            let repo_id = get_repo_identifier(project_path).ok()?;
            format!("{}/{}", repo_id.owner, repo_id.repo)
        }
    };
    let state_qualifier = match state {
        "closed" => "+state:closed",
        "all" => "",
        _ => "+state:open",
    };
    let query = format!("search/issues?q=repo:{repo_slug}+is:issue{state_qualifier}&per_page=1");

    let output = gh_command(gh, project_path)
        .args(["api", &query])
        .output()
        .ok()?;

    if !output.status.success() {
        return None;
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let json: serde_json::Value = serde_json::from_str(&stdout).ok()?;
    json.get("total_count")?.as_u64().map(|n| n as u32)
}

/// Search GitHub issues using GitHub's search syntax
///
/// Uses `gh issue list --search` to query GitHub's search API.
/// This finds issues beyond the default -L 100 limit.
fn search_github_issues_once(
    gh: &std::path::Path,
    project_path: &str,
    query: &str,
    source: Option<&LinkedGitHubRepo>,
) -> Result<Vec<GitHubIssue>, String> {
    let mut command = gh_command(gh, project_path);
    command.args([
        "issue",
        "list",
        "--search",
        query,
        "--json",
        "number,title,body,state,labels,createdAt,author,url",
        "-L",
        "100",
        "--state",
        "all",
    ]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh issue list --search: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("Could not resolve") {
            return Err("Could not resolve repository. Is this a GitHub repository?".to_string());
        }
        return Err(format!("gh issue list --search failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    Ok(parse_github_issues_response(&stdout)?
        .into_iter()
        .map(|issue| stamp_issue(issue, source))
        .collect())
}

pub async fn search_github_issues(
    app: AppHandle,
    project_path: String,
    query: String,
) -> Result<Vec<GitHubIssue>, String> {
    log::trace!("Searching GitHub issues for {project_path} with query: {query}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::search_issues(&app, &project_path, query).await;
    }
    let gh = resolve_gh_binary(&app);
    let batches = collect_linked(&project_path, |source| {
        search_github_issues_once(&gh, &project_path, &query, source)
    })?;
    let issues: Vec<GitHubIssue> = batches.into_iter().flatten().collect();

    log::trace!("Search found {} issues", issues.len());
    Ok(issues)
}

/// Get a GitHub issue by number, returning the same type as list_github_issues.
///
/// Uses `gh issue view` to fetch a single issue by exact number.
/// This finds any issue regardless of age or state.
fn view_github_issue_once(
    gh: &std::path::Path,
    project_path: &str,
    issue_number: u32,
    source: Option<&LinkedGitHubRepo>,
) -> Result<GitHubIssue, String> {
    let mut command = gh_command(gh, project_path);
    command.args([
        "issue",
        "view",
        &issue_number.to_string(),
        "--json",
        "number,title,body,state,labels,createdAt,author,url",
    ]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh issue view: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if is_missing_github_item(&stderr) {
            return Err(format!("Issue #{issue_number} not found"));
        }
        return Err(format!("gh issue view failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    Ok(stamp_issue(parse_github_issue_response(&stdout)?, source))
}

pub async fn get_github_issue_by_number(
    app: AppHandle,
    project_path: String,
    issue_number: u32,
) -> Result<GitHubIssue, String> {
    log::trace!("Getting GitHub issue #{issue_number} by number for {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::get_issue_by_number(&app, &project_path, issue_number).await;
    }
    let issues = list_github_issues_by_number(app, project_path, issue_number).await?;
    issues
        .into_iter()
        .next()
        .ok_or_else(|| format!("Issue #{issue_number} not found"))
}

/// Exact-number lookup across every linked GitHub repository.
///
/// The same number in two repositories is returned twice, each stamped with its source.
pub async fn list_github_issues_by_number(
    app: AppHandle,
    project_path: String,
    issue_number: u32,
) -> Result<Vec<GitHubIssue>, String> {
    if is_gitlab_project(&project_path) {
        return match super::gitlab_issues::get_issue_by_number(&app, &project_path, issue_number)
            .await
        {
            Ok(issue) => Ok(vec![issue]),
            Err(error) if error.contains("not found") => Ok(Vec::new()),
            Err(error) => Err(error),
        };
    }
    let gh = resolve_gh_binary(&app);
    let repos = linked_github_repos_at(&project_path);
    let sources: Vec<Option<LinkedGitHubRepo>> = if repos.is_empty() {
        vec![None]
    } else {
        repos.into_iter().map(Some).collect()
    };

    let mut issues = Vec::new();
    let mut errors = Vec::new();
    for source in &sources {
        match view_github_issue_once(&gh, &project_path, issue_number, source.as_ref()) {
            Ok(issue) => issues.push(issue),
            Err(error) if is_missing_github_item(&error) || error.contains("not found") => {}
            Err(error) if is_gh_cli_auth_error(&error) => return Err(error),
            Err(error) => errors.push(error),
        }
    }
    if issues.is_empty() {
        if let Some(error) = errors.into_iter().next() {
            return Err(error);
        }
    }
    Ok(issues)
}

/// Get detailed information about a specific GitHub issue
///
/// Uses `gh issue view` to fetch the issue with comments.
/// `repo` is `owner/name` when the issue lives on a remote other than the gh default.
pub async fn get_github_issue(
    app: AppHandle,
    project_path: String,
    issue_number: u32,
    repo: Option<String>,
) -> Result<GitHubIssueDetail, String> {
    log::trace!("Getting GitHub issue #{issue_number} for {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::get_issue_detail(&app, &project_path, issue_number).await;
    }
    let gh = resolve_gh_binary(&app);
    // Run gh issue view
    let mut command = gh_command(&gh, &project_path);
    command.args([
        "issue",
        "view",
        &issue_number.to_string(),
        "--json",
        "number,title,body,state,labels,createdAt,author,url,comments",
    ]);
    apply_repo_flag(&mut command, repo.as_deref());
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh issue view: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        // Handle specific errors
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("Could not resolve") || stderr.contains("not found") {
            return Err(format!("Issue #{issue_number} not found"));
        }
        return Err(format!("gh issue view failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let issue = parse_github_issue_detail_response(&stdout)?;

    log::trace!("Got issue #{}: {}", issue.number, issue.title);
    Ok(issue)
}

/// Post a comment on a GitHub issue or pull request as the `gh` user.
///
/// `kind` is `issue` or `pr`. The body goes through stdin (`--body-file -`),
/// so long comments do not hit the argument size limit.
pub async fn add_github_comment(
    app: AppHandle,
    project_path: String,
    kind: String,
    number: u32,
    body: String,
    repo: Option<String>,
) -> Result<(), String> {
    use std::io::Write;
    use std::process::Stdio;

    let subcommand = match kind.as_str() {
        "issue" => "issue",
        "pr" => "pr",
        _ => return Err(format!("Cannot comment on item type '{kind}'")),
    };
    if body.trim().is_empty() {
        return Err("Comment is empty".to_string());
    }
    if is_gitlab_project(&project_path) {
        return Err("Commenting is only supported for GitHub projects".to_string());
    }

    let gh = resolve_gh_binary(&app);
    let mut command = gh_command(&gh, &project_path);
    command.args([
        subcommand,
        "comment",
        &number.to_string(),
        "--body-file",
        "-",
    ]);
    apply_repo_flag(&mut command, repo.as_deref());
    let mut child = command
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("Failed to run gh {subcommand} comment: {e}"))?;
    if let Some(mut stdin) = child.stdin.take() {
        stdin
            .write_all(body.as_bytes())
            .map_err(|e| format!("Failed to send comment to gh: {e}"))?;
    }
    let output = child
        .wait_with_output()
        .map_err(|e| format!("Failed to run gh {subcommand} comment: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        return Err(format!("gh {subcommand} comment failed: {stderr}"));
    }
    Ok(())
}

/// Generate a slug from an issue title for branch naming
/// e.g., "Fix the login bug" -> "fix-the-login-bug"
pub fn slugify_issue_title(title: &str) -> String {
    let slug: String = title
        .to_lowercase()
        .chars()
        .map(|c| {
            if c.is_alphanumeric() || c == ' ' {
                c
            } else {
                ' '
            }
        })
        .collect::<String>()
        .split_whitespace()
        .take(5) // Limit to first 5 words
        .collect::<Vec<_>>()
        .join("-");

    // Limit total length on a UTF-8 char boundary (byte index 40 may land
    // inside a multi-byte character for non-ASCII titles, e.g. Japanese).
    if slug.len() > 40 {
        let end = slug.floor_char_boundary(40);
        slug[..end].trim_end_matches('-').to_string()
    } else {
        slug
    }
}

/// Generate a branch name from an issue
/// e.g., Issue #123 "Fix the login bug" -> "issue-123-fix-the-login-bug"
pub fn generate_branch_name_from_issue(issue_number: u32, title: &str) -> String {
    let slug = slugify_issue_title(title);
    format!("issue-{issue_number}-{slug}")
}

/// Format issue context as markdown for the context file
pub fn format_issue_context_markdown(ctx: &IssueContext) -> String {
    let mut content = String::new();

    content.push_str(&format!(
        "# GitHub Issue #{}: {}\n\n",
        ctx.number, ctx.title
    ));

    content.push_str("---\n\n");

    content.push_str("## Description\n\n");
    if let Some(body) = &ctx.body {
        if !body.is_empty() {
            content.push_str(body);
        } else {
            content.push_str("*No description provided.*");
        }
    } else {
        content.push_str("*No description provided.*");
    }
    content.push_str("\n\n");

    if !ctx.comments.is_empty() {
        content.push_str("## Comments\n\n");
        for comment in &ctx.comments {
            content.push_str(&format!(
                "### @{} ({})\n\n",
                comment.author.login, comment.created_at
            ));
            content.push_str(&comment.body);
            content.push_str("\n\n---\n\n");
        }
    }

    content.push_str("---\n\n");
    content.push_str("*Investigate this issue and propose a solution.*\n");

    content
}

/// Loaded issue context info returned to frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoadedIssueContext {
    pub number: u32,
    pub title: String,
    pub comment_count: usize,
    pub repo_owner: String,
    pub repo_name: String,
}

// =============================================================================
// Shared Context Reference Tracking
// =============================================================================

/// Reference tracking for a single context file (issue or PR)
#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct ContextRef {
    #[serde(alias = "worktrees")]
    pub sessions: Vec<String>,
    pub orphaned_at: Option<u64>,
}

/// Tracks which sessions reference which shared context files
#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct ContextReferences {
    pub issues: std::collections::HashMap<String, ContextRef>,
    pub prs: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub security: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub advisories: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub linear: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub sentry: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub discussions: std::collections::HashMap<String, ContextRef>,
    #[serde(default)]
    pub plane: std::collections::HashMap<String, ContextRef>,
}

/// Get the directory for shared GitHub contexts
pub fn get_github_contexts_dir(app: &tauri::AppHandle) -> Result<PathBuf, String> {
    let app_data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("Failed to get app data directory: {e}"))?;
    Ok(app_data_dir.join("git-context"))
}

/// Get the path to the references.json file
pub fn get_references_path(app: &tauri::AppHandle) -> Result<PathBuf, String> {
    Ok(get_github_contexts_dir(app)?.join("references.json"))
}

/// Load context references from disk
pub fn load_context_references(app: &tauri::AppHandle) -> Result<ContextReferences, String> {
    let path = get_references_path(app)?;
    if !path.exists() {
        return Ok(ContextReferences::default());
    }
    let content = std::fs::read_to_string(&path)
        .map_err(|e| format!("Failed to read references.json: {e}"))?;
    serde_json::from_str(&content).map_err(|e| format!("Failed to parse references.json: {e}"))
}

/// Save context references to disk
pub fn save_context_references(
    app: &tauri::AppHandle,
    refs: &ContextReferences,
) -> Result<(), String> {
    let dir = get_github_contexts_dir(app)?;
    std::fs::create_dir_all(&dir)
        .map_err(|e| format!("Failed to create git-context directory: {e}"))?;

    let path = dir.join("references.json");
    let content = serde_json::to_string_pretty(refs)
        .map_err(|e| format!("Failed to serialize references: {e}"))?;
    std::fs::write(&path, content).map_err(|e| format!("Failed to write references.json: {e}"))
}

/// Session and worktree IDs that reference each context item of one project.
/// The frontend resolves the IDs and ignores IDs that no longer exist.
#[derive(Debug, Clone, Serialize, Default, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ContextLinkUsage {
    pub issues: std::collections::HashMap<u32, Vec<String>>,
    pub prs: std::collections::HashMap<u32, Vec<String>>,
    pub security: std::collections::HashMap<u32, Vec<String>>,
    pub advisories: std::collections::HashMap<String, Vec<String>>,
    pub linear: std::collections::HashMap<String, Vec<String>>,
    pub discussions: std::collections::HashMap<u32, Vec<String>>,
}

fn collect_numbered_refs(
    refs: &std::collections::HashMap<String, ContextRef>,
    prefix: &str,
) -> std::collections::HashMap<u32, Vec<String>> {
    refs.iter()
        .filter(|(_, entry)| !entry.sessions.is_empty())
        .filter_map(|(key, entry)| {
            let number = key.strip_prefix(prefix)?.parse::<u32>().ok()?;
            Some((number, entry.sessions.clone()))
        })
        .collect()
}

fn collect_named_refs(
    refs: &std::collections::HashMap<String, ContextRef>,
    prefix: &str,
) -> std::collections::HashMap<String, Vec<String>> {
    refs.iter()
        .filter(|(_, entry)| !entry.sessions.is_empty())
        .filter_map(|(key, entry)| {
            let name = key.strip_prefix(prefix)?;
            (!name.is_empty()).then(|| (name.to_string(), entry.sessions.clone()))
        })
        .collect()
}

fn collect_context_link_usage(
    refs: &ContextReferences,
    repo_key: Option<&str>,
    linear_project_name: Option<&str>,
) -> ContextLinkUsage {
    let mut usage = ContextLinkUsage::default();
    if let Some(repo_key) = repo_key {
        let prefix = format!("{repo_key}-");
        usage.issues = collect_numbered_refs(&refs.issues, &prefix);
        usage.prs = collect_numbered_refs(&refs.prs, &prefix);
        usage.security = collect_numbered_refs(&refs.security, &prefix);
        usage.advisories = collect_named_refs(&refs.advisories, &format!("{repo_key}::"));
        usage.discussions = collect_numbered_refs(&refs.discussions, &prefix);
    }
    if let Some(project_name) = linear_project_name {
        usage.linear = collect_named_refs(&refs.linear, &format!("{project_name}-"));
    }
    usage
}

/// Get which sessions/worktrees already use the context items of a project
pub fn get_context_link_usage(
    app: &tauri::AppHandle,
    project_path: Option<String>,
    project_id: Option<String>,
) -> Result<ContextLinkUsage, String> {
    let refs = load_context_references(app)?;
    let repo_key = project_path
        .as_deref()
        .and_then(|path| get_repo_identifier(path).ok())
        .map(|id| id.to_key());
    let linear_project_name = match project_id {
        Some(id) => super::storage::load_projects_data(app)?
            .find_project(&id)
            .map(|project| project.name.clone()),
        None => None,
    };
    Ok(collect_context_link_usage(
        &refs,
        repo_key.as_deref(),
        linear_project_name.as_deref(),
    ))
}

/// Add a session reference to an issue context
/// Key format: "{owner}-{repo}-{number}"
pub fn add_issue_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    issue_number: u32,
    session_id: &str,
) -> Result<(), String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{issue_number}");

    let entry = refs.issues.entry(key).or_default();
    if !entry.sessions.contains(&session_id.to_string()) {
        entry.sessions.push(session_id.to_string());
    }
    // Clear orphaned status when a reference is added
    entry.orphaned_at = None;

    save_context_references(app, &refs)
}

/// Add a session reference to a PR context
/// Key format: "{owner}-{repo}-{number}"
pub fn add_pr_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    pr_number: u32,
    session_id: &str,
) -> Result<(), String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{pr_number}");

    let entry = refs.prs.entry(key).or_default();
    if !entry.sessions.contains(&session_id.to_string()) {
        entry.sessions.push(session_id.to_string());
    }
    // Clear orphaned status when a reference is added
    entry.orphaned_at = None;

    save_context_references(app, &refs)
}

/// Remove a session reference from an issue context
/// Returns true if the context is now orphaned (no more references)
pub fn remove_issue_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    issue_number: u32,
    session_id: &str,
) -> Result<bool, String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{issue_number}");

    let orphaned = if let Some(entry) = refs.issues.get_mut(&key) {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(
                SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_secs(),
            );
            true
        } else {
            false
        }
    } else {
        false
    };

    save_context_references(app, &refs)?;
    Ok(orphaned)
}

/// Remove a session reference from a PR context
/// Returns true if the context is now orphaned (no more references)
pub fn remove_pr_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    pr_number: u32,
    session_id: &str,
) -> Result<bool, String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{pr_number}");

    let orphaned = if let Some(entry) = refs.prs.get_mut(&key) {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(
                SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_secs(),
            );
            true
        } else {
            false
        }
    } else {
        false
    };

    save_context_references(app, &refs)?;
    Ok(orphaned)
}

/// Get all issue keys referenced by a session
/// Returns keys in format "{owner}-{repo}-{number}"
pub fn get_session_issue_refs(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<String>, String> {
    let refs = load_context_references(app)?;
    Ok(refs
        .issues
        .iter()
        .filter(|(_, entry)| entry.sessions.contains(&session_id.to_string()))
        .map(|(key, _)| key.clone())
        .collect())
}

/// Get all PR keys referenced by a session
/// Returns keys in format "{owner}-{repo}-{number}"
pub fn get_session_pr_refs(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<String>, String> {
    let refs = load_context_references(app)?;
    Ok(refs
        .prs
        .iter()
        .filter(|(_, entry)| entry.sessions.contains(&session_id.to_string()))
        .map(|(key, _)| key.clone())
        .collect())
}

/// Session-only GitHub refs replace worktree refs of the same type. Older
/// sessions can contain copies of worktree refs, so discard those copies when
/// an independently attached session ref exists.
fn preferred_context_refs(session_refs: Vec<String>, worktree_refs: Vec<String>) -> Vec<String> {
    let session_only: Vec<String> = session_refs
        .iter()
        .filter(|key| !worktree_refs.contains(key))
        .cloned()
        .collect();
    if !session_only.is_empty() {
        session_only
    } else if !session_refs.is_empty() {
        session_refs
    } else {
        worktree_refs
    }
}

pub fn get_preferred_issue_refs(
    app: &tauri::AppHandle,
    session_id: &str,
    worktree_id: &str,
) -> Vec<String> {
    preferred_context_refs(
        get_session_issue_refs(app, session_id).unwrap_or_default(),
        get_session_issue_refs(app, worktree_id).unwrap_or_default(),
    )
}

pub fn get_preferred_pr_refs(
    app: &tauri::AppHandle,
    session_id: &str,
    worktree_id: &str,
) -> Vec<String> {
    preferred_context_refs(
        get_session_pr_refs(app, session_id).unwrap_or_default(),
        get_session_pr_refs(app, worktree_id).unwrap_or_default(),
    )
}

/// Add a session reference to a security alert context
/// Key format: "{owner}-{repo}-{number}"
pub fn add_security_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    alert_number: u32,
    session_id: &str,
) -> Result<(), String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{alert_number}");

    let entry = refs.security.entry(key).or_default();
    if !entry.sessions.contains(&session_id.to_string()) {
        entry.sessions.push(session_id.to_string());
    }
    // Clear orphaned status when a reference is added
    entry.orphaned_at = None;

    save_context_references(app, &refs)
}

/// Remove a session reference from a security alert context
/// Returns true if the context is now orphaned (no more references)
pub fn remove_security_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    alert_number: u32,
    session_id: &str,
) -> Result<bool, String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}-{alert_number}");

    let orphaned = if let Some(entry) = refs.security.get_mut(&key) {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(
                SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_secs(),
            );
            true
        } else {
            false
        }
    } else {
        false
    };

    save_context_references(app, &refs)?;
    Ok(orphaned)
}

/// Get all security alert keys referenced by a session
/// Returns keys in format "{owner}-{repo}-{number}"
pub fn get_session_security_refs(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<String>, String> {
    let refs = load_context_references(app)?;
    Ok(refs
        .security
        .iter()
        .filter(|(_, entry)| entry.sessions.contains(&session_id.to_string()))
        .map(|(key, _)| key.clone())
        .collect())
}

/// Add a session reference to an advisory context
/// Key format: "{repo_key}::{ghsa_id}"
pub fn add_advisory_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    ghsa_id: &str,
    session_id: &str,
) -> Result<(), String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}::{ghsa_id}");

    let entry = refs.advisories.entry(key).or_default();
    if !entry.sessions.contains(&session_id.to_string()) {
        entry.sessions.push(session_id.to_string());
    }
    // Clear orphaned status when a reference is added
    entry.orphaned_at = None;

    save_context_references(app, &refs)
}

/// Remove a session reference from an advisory context
/// Returns true if the context is now orphaned (no more references)
pub fn remove_advisory_reference(
    app: &tauri::AppHandle,
    repo_key: &str,
    ghsa_id: &str,
    session_id: &str,
) -> Result<bool, String> {
    let mut refs = load_context_references(app)?;
    let key = format!("{repo_key}::{ghsa_id}");

    let orphaned = if let Some(entry) = refs.advisories.get_mut(&key) {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(
                SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_secs(),
            );
            true
        } else {
            false
        }
    } else {
        false
    };

    save_context_references(app, &refs)?;
    Ok(orphaned)
}

/// Get all advisory keys referenced by a session
/// Returns keys in format "{repo_key}::{ghsa_id}"
pub fn get_session_advisory_refs(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<Vec<String>, String> {
    let refs = load_context_references(app)?;
    Ok(refs
        .advisories
        .iter()
        .filter(|(_, entry)| entry.sessions.contains(&session_id.to_string()))
        .map(|(key, _)| key.clone())
        .collect())
}

/// Parse an advisory context key into (owner, repo, ghsa_id)
/// Key format: "{owner}-{repo}::{ghsa_id}"
fn parse_advisory_context_key(key: &str) -> Option<(String, String, String)> {
    let (repo_key, ghsa_id) = key.split_once("::")?;
    let (owner, repo) = repo_key.split_once('-')?;
    Some((owner.to_string(), repo.to_string(), ghsa_id.to_string()))
}

fn advisory_refs_contain_expected_key(
    session_refs: &[String],
    worktree_refs: Option<&[String]>,
    expected_key: &str,
) -> bool {
    session_refs.iter().any(|key| key == expected_key)
        || worktree_refs
            .map(|refs| refs.iter().any(|key| key == expected_key))
            .unwrap_or(false)
}

/// Extract the number from a context ref key (format: "{owner}-{repo}-{number}")
fn extract_number_from_ref_key(key: &str) -> Option<u32> {
    key.rsplit('-').next()?.parse().ok()
}

/// Get all issue, PR, and security alert numbers referenced by a session
/// Returns (issue_numbers, pr_numbers, security_numbers)
pub fn get_session_context_numbers(
    app: &AppHandle,
    session_id: &str,
    worktree_id: &str,
) -> Result<(Vec<u32>, Vec<u32>, Vec<u32>), String> {
    let issue_keys = get_preferred_issue_refs(app, session_id, worktree_id);
    let pr_keys = get_preferred_pr_refs(app, session_id, worktree_id);
    let mut security_keys = get_session_security_refs(app, session_id)?;
    if worktree_id != session_id {
        for key in get_session_security_refs(app, worktree_id)? {
            if !security_keys.contains(&key) {
                security_keys.push(key);
            }
        }
    }

    let issue_nums: Vec<u32> = issue_keys
        .iter()
        .filter_map(|k| extract_number_from_ref_key(k))
        .collect();
    let pr_nums: Vec<u32> = pr_keys
        .iter()
        .filter_map(|k| extract_number_from_ref_key(k))
        .collect();
    let security_nums: Vec<u32> = security_keys
        .iter()
        .filter_map(|k| extract_number_from_ref_key(k))
        .collect();

    Ok((issue_nums, pr_nums, security_nums))
}

/// Get all loaded context markdown content for a session
/// Returns concatenated markdown of all issue, PR, and security context files, or empty string if none
pub fn get_session_context_content(
    app: &AppHandle,
    session_id: &str,
    worktree_id: &str,
    project_path: &str,
) -> Result<String, String> {
    let repo_id = get_repo_identifier(project_path)?;
    let repo_key = repo_id.to_key();
    let contexts_dir = get_github_contexts_dir(app)?;

    let issue_keys = get_preferred_issue_refs(app, session_id, worktree_id);
    let pr_keys = get_preferred_pr_refs(app, session_id, worktree_id);
    let mut security_keys = get_session_security_refs(app, session_id)?;
    let mut advisory_keys = get_session_advisory_refs(app, session_id)?;
    if worktree_id != session_id {
        for key in get_session_security_refs(app, worktree_id)? {
            if !security_keys.contains(&key) {
                security_keys.push(key);
            }
        }
        for key in get_session_advisory_refs(app, worktree_id)? {
            if !advisory_keys.contains(&key) {
                advisory_keys.push(key);
            }
        }
    }

    let discussion_keys =
        super::github_discussions::get_combined_discussion_refs(app, session_id, Some(worktree_id));

    if issue_keys.is_empty()
        && pr_keys.is_empty()
        && security_keys.is_empty()
        && advisory_keys.is_empty()
        && discussion_keys.is_empty()
    {
        return Ok(String::new());
    }

    let mut parts: Vec<String> = Vec::new();

    for key in &issue_keys {
        if let Some(number) = extract_number_from_ref_key(key) {
            let file = contexts_dir.join(format!("{repo_key}-issue-{number}.md"));
            if file.exists() {
                if let Ok(content) = std::fs::read_to_string(&file) {
                    parts.push(format!("### Issue #{number}\n\n{content}"));
                }
            }
        }
    }

    for key in &pr_keys {
        if let Some(number) = extract_number_from_ref_key(key) {
            let file = contexts_dir.join(format!("{repo_key}-pr-{number}.md"));
            if file.exists() {
                if let Ok(content) = std::fs::read_to_string(&file) {
                    parts.push(format!("### PR #{number}\n\n{content}"));
                }
            }
        }
    }

    for key in &security_keys {
        if let Some(number) = extract_number_from_ref_key(key) {
            let file = contexts_dir.join(format!("{repo_key}-security-{number}.md"));
            if file.exists() {
                if let Ok(content) = std::fs::read_to_string(&file) {
                    parts.push(format!("### Security Alert #{number}\n\n{content}"));
                }
            }
        }
    }

    for key in &advisory_keys {
        if let Some((owner, repo, ghsa_id)) = parse_advisory_context_key(key) {
            let adv_repo_key = format!("{owner}-{repo}");
            let file = contexts_dir.join(format!("{adv_repo_key}-advisory-{ghsa_id}.md"));
            if file.exists() {
                if let Ok(content) = std::fs::read_to_string(&file) {
                    parts.push(format!("### Advisory {ghsa_id}\n\n{content}"));
                }
            }
        }
    }

    for key in &discussion_keys {
        if let Some((discussion_repo_key, number)) = key.rsplit_once('-') {
            if discussion_repo_key != repo_key {
                continue;
            }
            let file = contexts_dir.join(format!("{repo_key}-discussion-{number}.md"));
            if let Ok(content) = std::fs::read_to_string(&file) {
                parts.push(format!("### Discussion #{number}\n\n{content}"));
            }
        }
    }

    Ok(parts.join("\n\n"))
}

/// Remove all references for a session
/// Returns orphaned keys: (issues, prs, security, advisories, discussions)
#[allow(clippy::type_complexity)]
pub fn remove_all_session_references(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<
    (
        Vec<String>,
        Vec<String>,
        Vec<String>,
        Vec<String>,
        Vec<String>,
    ),
    String,
> {
    let mut refs = load_context_references(app)?;
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs();

    let mut orphaned_issues = Vec::new();
    let mut orphaned_prs = Vec::new();
    let mut orphaned_security = Vec::new();
    let mut orphaned_advisories = Vec::new();
    let mut orphaned_discussions = Vec::new();

    for (key, entry) in refs.issues.iter_mut() {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(now);
            orphaned_issues.push(key.clone());
        }
    }

    for (key, entry) in refs.prs.iter_mut() {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(now);
            orphaned_prs.push(key.clone());
        }
    }

    for (key, entry) in refs.security.iter_mut() {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(now);
            orphaned_security.push(key.clone());
        }
    }

    for (key, entry) in refs.advisories.iter_mut() {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(now);
            orphaned_advisories.push(key.clone());
        }
    }

    for (key, entry) in refs.discussions.iter_mut() {
        entry.sessions.retain(|s| s != session_id);
        if entry.sessions.is_empty() && entry.orphaned_at.is_none() {
            entry.orphaned_at = Some(now);
            orphaned_discussions.push(key.clone());
        }
    }

    save_context_references(app, &refs)?;
    Ok((
        orphaned_issues,
        orphaned_prs,
        orphaned_security,
        orphaned_advisories,
        orphaned_discussions,
    ))
}

/// Parse a context key into (repo_owner, repo_name, number)
/// Key format: "{owner}-{repo}-{number}"
pub(super) fn parse_context_key(key: &str) -> Option<(String, String, u32)> {
    // Split from the right to get the number first
    let (repo_key, number_str) = key.rsplit_once('-')?;
    let number = number_str.parse::<u32>().ok()?;

    // Parse repo_key as "owner-repo" - split on first dash only
    let (owner, repo) = repo_key.split_once('-')?;

    Some((owner.to_string(), repo.to_string(), number))
}

/// Clean up orphaned context files older than retention_days
/// Returns the number of files deleted
pub fn cleanup_orphaned_contexts(
    app: &tauri::AppHandle,
    retention_days: u64,
) -> Result<u32, String> {
    let mut refs = load_context_references(app)?;
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs();
    let retention_secs = retention_days * 24 * 60 * 60;

    let contexts_dir = get_github_contexts_dir(app)?;
    let mut deleted_count = 0u32;

    // Clean up orphaned issues
    let issues_to_remove: Vec<String> = refs
        .issues
        .iter()
        .filter_map(|(key, entry)| {
            if let Some(orphaned_at) = entry.orphaned_at {
                if orphaned_at + retention_secs < now {
                    return Some(key.clone());
                }
            }
            None
        })
        .collect();

    for key in &issues_to_remove {
        // File format: {repo_key}-issue-{number}.md
        // Key format: {repo_key}-{number}
        // We need to transform key to filename
        if let Some(last_dash) = key.rfind('-') {
            let repo_key = &key[..last_dash];
            let number = &key[last_dash + 1..];
            let filename = format!("{repo_key}-issue-{number}.md");
            let file_path = contexts_dir.join(&filename);
            if file_path.exists() {
                if let Err(e) = std::fs::remove_file(&file_path) {
                    log::warn!("Failed to remove orphaned issue context {filename}: {e}");
                } else {
                    deleted_count += 1;
                }
            }
        }
        refs.issues.remove(key);
    }

    // Clean up orphaned PRs
    let prs_to_remove: Vec<String> = refs
        .prs
        .iter()
        .filter_map(|(key, entry)| {
            if let Some(orphaned_at) = entry.orphaned_at {
                if orphaned_at + retention_secs < now {
                    return Some(key.clone());
                }
            }
            None
        })
        .collect();

    for key in &prs_to_remove {
        // File format: {repo_key}-pr-{number}.md
        // Key format: {repo_key}-{number}
        if let Some(last_dash) = key.rfind('-') {
            let repo_key = &key[..last_dash];
            let number = &key[last_dash + 1..];
            let filename = format!("{repo_key}-pr-{number}.md");
            let file_path = contexts_dir.join(&filename);
            if file_path.exists() {
                if let Err(e) = std::fs::remove_file(&file_path) {
                    log::warn!("Failed to remove orphaned PR context {filename}: {e}");
                } else {
                    deleted_count += 1;
                }
            }
        }
        refs.prs.remove(key);
    }

    // Clean up orphaned security alerts
    let security_to_remove: Vec<String> = refs
        .security
        .iter()
        .filter_map(|(key, entry)| {
            if let Some(orphaned_at) = entry.orphaned_at {
                if orphaned_at + retention_secs < now {
                    return Some(key.clone());
                }
            }
            None
        })
        .collect();

    for key in &security_to_remove {
        // File format: {repo_key}-security-{number}.md
        // Key format: {repo_key}-{number}
        if let Some(last_dash) = key.rfind('-') {
            let repo_key = &key[..last_dash];
            let number = &key[last_dash + 1..];
            let filename = format!("{repo_key}-security-{number}.md");
            let file_path = contexts_dir.join(&filename);
            if file_path.exists() {
                if let Err(e) = std::fs::remove_file(&file_path) {
                    log::warn!("Failed to remove orphaned security context {filename}: {e}");
                } else {
                    deleted_count += 1;
                }
            }
        }
        refs.security.remove(key);
    }

    // Clean up orphaned advisories
    let advisories_to_remove: Vec<String> = refs
        .advisories
        .iter()
        .filter_map(|(key, entry)| {
            if let Some(orphaned_at) = entry.orphaned_at {
                if orphaned_at + retention_secs < now {
                    return Some(key.clone());
                }
            }
            None
        })
        .collect();

    for key in &advisories_to_remove {
        if let Some((owner, repo, ghsa_id)) = parse_advisory_context_key(key) {
            let adv_repo_key = format!("{owner}-{repo}");
            let filename = format!("{adv_repo_key}-advisory-{ghsa_id}.md");
            let file_path = contexts_dir.join(&filename);
            if file_path.exists() {
                if let Err(e) = std::fs::remove_file(&file_path) {
                    log::warn!("Failed to remove orphaned advisory context {filename}: {e}");
                } else {
                    deleted_count += 1;
                }
            }
        }
        refs.advisories.remove(key);
    }

    let discussions_to_remove: Vec<String> = refs
        .discussions
        .iter()
        .filter(|(_, entry)| {
            entry
                .orphaned_at
                .is_some_and(|orphaned_at| orphaned_at + retention_secs < now)
        })
        .map(|(key, _)| key.clone())
        .collect();

    for key in &discussions_to_remove {
        if let Some((repo_key, number)) = key.rsplit_once('-') {
            let filename = format!("{repo_key}-discussion-{number}.md");
            let file_path = contexts_dir.join(&filename);
            if file_path.exists() {
                if let Err(e) = std::fs::remove_file(&file_path) {
                    log::warn!("Failed to remove orphaned discussion context {filename}: {e}");
                } else {
                    deleted_count += 1;
                }
            }
        }
        refs.discussions.remove(key);
    }

    save_context_references(app, &refs)?;
    Ok(deleted_count)
}

/// Scope an already-loaded issue or PR context to one session, without a
/// GitHub fetch. The session then sees only its own refs instead of every
/// worktree-level context (see `preferred_context_refs`).
pub fn attach_loaded_context_to_session(
    app: tauri::AppHandle,
    session_id: String,
    kind: String,
    number: u32,
    project_path: String,
) -> Result<(), String> {
    let repo_key = get_repo_identifier(&project_path)?.to_key();
    match kind.as_str() {
        "issue" => add_issue_reference(&app, &repo_key, number, &session_id),
        "pr" => add_pr_reference(&app, &repo_key, number, &session_id),
        other => Err(format!("Unsupported context kind: {other}")),
    }
}

/// Load/refresh issue context for a session by fetching data from GitHub
///
/// Context is stored in shared location: `git-context/{repo_key}-issue-{number}.md`
/// Multiple sessions can reference the same context file.
pub async fn load_issue_context(
    app: tauri::AppHandle,
    session_id: String,
    issue_number: u32,
    project_path: String,
) -> Result<LoadedIssueContext, String> {
    log::trace!("Loading issue #{issue_number} context for session {session_id}");

    // Fetch issue data from GitHub
    let issue = get_github_issue(app.clone(), project_path.clone(), issue_number, None).await?;

    // Create issue context
    let ctx = IssueContext {
        number: issue.number,
        title: issue.title,
        body: issue.body,
        comments: issue.comments,
        repo: None,
    };

    attach_issue_context_for_session(&app, &session_id, &project_path, &ctx)
}

/// Save an already-fetched issue on a session before its investigation is queued.
pub fn attach_issue_context_for_session(
    app: &tauri::AppHandle,
    session_id: &str,
    project_path: &str,
    ctx: &IssueContext,
) -> Result<LoadedIssueContext, String> {
    let repo_id = get_repo_identifier(project_path)?;
    let repo_key = repo_id.to_key();

    // Write to shared git-context directory
    let contexts_dir = get_github_contexts_dir(app)?;
    std::fs::create_dir_all(&contexts_dir)
        .map_err(|e| format!("Failed to create git-context directory: {e}"))?;

    // File format: {repo_key}-issue-{number}.md
    let context_file = contexts_dir.join(format!("{repo_key}-issue-{}.md", ctx.number));
    let context_content = format_issue_context_markdown(ctx);

    std::fs::write(&context_file, context_content)
        .map_err(|e| format!("Failed to write issue context file: {e}"))?;

    // Add reference tracking
    add_issue_reference(app, &repo_key, ctx.number, session_id)?;

    log::trace!(
        "Issue context loaded successfully for issue #{} ({} comments)",
        ctx.number,
        ctx.comments.len()
    );

    Ok(LoadedIssueContext {
        number: ctx.number,
        title: ctx.title.clone(),
        comment_count: ctx.comments.len(),
        repo_owner: repo_id.owner,
        repo_name: repo_id.repo,
    })
}

/// List all loaded issue contexts for a session
pub async fn list_loaded_issue_contexts(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
) -> Result<Vec<LoadedIssueContext>, String> {
    log::trace!("Listing loaded issue contexts for session {session_id}");

    let issue_keys = if let Some(ref wt_id) = worktree_id {
        get_preferred_issue_refs(&app, &session_id, wt_id)
    } else {
        get_session_issue_refs(&app, &session_id)?
    };

    if issue_keys.is_empty() {
        return Ok(vec![]);
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let mut contexts = Vec::new();

    for key in issue_keys {
        // Parse key format: "{owner}-{repo}-{number}"
        if let Some((owner, repo, number)) = parse_context_key(&key) {
            let repo_key = format!("{owner}-{repo}");
            let context_file = contexts_dir.join(format!("{repo_key}-issue-{number}.md"));

            if let Ok(content) = std::fs::read_to_string(&context_file) {
                // Parse title from first line: "# GitHub Issue #123: Title"
                let title = content
                    .lines()
                    .next()
                    .and_then(|line| {
                        line.strip_prefix("# GitHub Issue #")
                            .and_then(|rest| rest.split_once(": "))
                            .map(|(_, title)| title.to_string())
                    })
                    .unwrap_or_else(|| format!("Issue #{number}"));

                // Count comments by counting "### @" headers
                let comment_count = content.matches("### @").count();

                contexts.push(LoadedIssueContext {
                    number,
                    title,
                    comment_count,
                    repo_owner: owner,
                    repo_name: repo,
                });
            }
        }
    }

    // Sort by issue number
    contexts.sort_by_key(|c| c.number);

    log::trace!("Found {} loaded issue contexts", contexts.len());
    Ok(contexts)
}

/// Delete all context references for a session
///
/// Called during session deletion. Uses reference tracking - marks contexts as orphaned
/// but doesn't immediately delete shared files (they'll be cleaned up later by cleanup_orphaned_contexts).
pub fn cleanup_issue_contexts_for_session(
    app: &tauri::AppHandle,
    session_id: &str,
) -> Result<(), String> {
    log::trace!("Cleaning up contexts for session {session_id}");

    let (
        orphaned_issues,
        orphaned_prs,
        orphaned_security,
        orphaned_advisories,
        orphaned_discussions,
    ) = remove_all_session_references(app, session_id)?;

    log::trace!(
        "Marked {} issues, {} PRs, {} security alerts, {} advisories, and {} discussions as orphaned for session {session_id}",
        orphaned_issues.len(),
        orphaned_prs.len(),
        orphaned_security.len(),
        orphaned_advisories.len(),
        orphaned_discussions.len()
    );

    Ok(())
}

/// Remove a loaded issue context for a session
pub async fn remove_issue_context(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
    issue_number: u32,
    project_path: String,
) -> Result<(), String> {
    log::trace!("Removing issue #{issue_number} context for session {session_id}");

    // Get repo identifier
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // A session attachment must not remove the worktree's fallback reference.
    let key = format!("{repo_key}-{issue_number}");
    let session_has_ref = get_session_issue_refs(&app, &session_id)?.contains(&key);
    let mut is_orphaned = remove_issue_reference(&app, &repo_key, issue_number, &session_id)?;
    if !session_has_ref {
        if let Some(worktree_id) = worktree_id.filter(|id| id != &session_id) {
            is_orphaned = remove_issue_reference(&app, &repo_key, issue_number, &worktree_id)?;
        }
    }

    // If orphaned, delete the shared file immediately
    if is_orphaned {
        let contexts_dir = get_github_contexts_dir(&app)?;
        let context_file = contexts_dir.join(format!("{repo_key}-issue-{issue_number}.md"));

        if context_file.exists() {
            std::fs::remove_file(&context_file)
                .map_err(|e| format!("Failed to remove issue context file: {e}"))?;
            log::trace!("Deleted orphaned issue context file");
        }
    }

    log::trace!("Issue context removed successfully");
    Ok(())
}

// =============================================================================
// GitHub Pull Request Types and Commands
// =============================================================================

/// GitHub pull request from list response
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubPullRequest {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub state: String,
    pub head_ref_name: String,
    pub base_ref_name: String,
    pub is_draft: bool,
    pub created_at: String,
    pub author: GitHubAuthor,
    #[serde(default)]
    pub labels: Vec<GitHubLabel>,
    /// `owner/name` of the GitHub repository this pull request came from.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo: Option<String>,
    /// Git remote that points at `repo` (`origin`, `upstream`, …).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub remote: Option<String>,
}

/// GitHub review
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubReview {
    pub body: String,
    pub state: String,
    pub author: GitHubAuthor,
    pub submitted_at: Option<String>,
}

/// GitHub inline review comment (on specific diff lines), normalized to camelCase for frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubReviewComment {
    pub author: GitHubAuthor,
    pub body: String,
    pub created_at: String,
    pub diff_hunk: String,
    pub path: String,
    #[serde(default)]
    pub start_line: Option<u32>,
    #[serde(default)]
    pub line: Option<u32>,
    /// Whether GitHub considers the review thread outdated (line moved/changed).
    #[serde(default)]
    pub is_outdated: bool,
    /// Whether the review thread has been marked resolved on GitHub.
    #[serde(default)]
    pub is_resolved: bool,
}

/// Raw GraphQL response for PR review threads.
#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadsResponse {
    data: ReviewThreadsData,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadsData {
    repository: ReviewThreadsRepository,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadsRepository {
    pull_request: ReviewThreadsPullRequest,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadsPullRequest {
    review_threads: ReviewThreadConnection,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadConnection {
    nodes: Vec<ReviewThread>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThread {
    is_outdated: bool,
    is_resolved: bool,
    comments: ReviewThreadCommentConnection,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ReviewThreadCommentConnection {
    nodes: Vec<RawGraphqlReviewComment>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawGraphqlReviewComment {
    author: Option<RawGraphqlAuthor>,
    body: String,
    created_at: String,
    diff_hunk: String,
    path: String,
    #[serde(default)]
    start_line: Option<u32>,
    #[serde(default)]
    line: Option<u32>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawGraphqlAuthor {
    login: String,
}

impl RawGraphqlReviewComment {
    fn into_github_comment(self, is_outdated: bool, is_resolved: bool) -> GitHubReviewComment {
        GitHubReviewComment {
            author: GitHubAuthor {
                login: self
                    .author
                    .map(|author| author.login)
                    .unwrap_or_else(|| "unknown".to_string()),
            },
            body: self.body,
            created_at: self.created_at,
            diff_hunk: self.diff_hunk,
            path: self.path,
            start_line: self.start_line,
            line: self.line,
            is_outdated,
            is_resolved,
        }
    }
}

/// Map review threads to frontend comments, preserving outdated/resolved status.
///
/// Callers (UI) filter to open threads by default; resolved and outdated comments
/// remain available so users can opt in to see them.
fn review_comments_from_threads(threads: Vec<ReviewThread>) -> Vec<GitHubReviewComment> {
    threads
        .into_iter()
        .flat_map(|thread| {
            let is_outdated = thread.is_outdated;
            let is_resolved = thread.is_resolved;
            thread
                .comments
                .nodes
                .into_iter()
                .map(move |comment| comment.into_github_comment(is_outdated, is_resolved))
        })
        .collect()
}

/// GitHub PR detail with comments and reviews
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubPullRequestDetail {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub state: String,
    pub head_ref_name: String,
    pub base_ref_name: String,
    pub is_draft: bool,
    pub created_at: String,
    pub author: GitHubAuthor,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub labels: Vec<GitHubLabel>,
    #[serde(default)]
    pub comments: Vec<GitHubComment>,
    #[serde(default)]
    pub reviews: Vec<GitHubReview>,
    #[serde(default)]
    pub additions: u32,
    #[serde(default)]
    pub deletions: u32,
    /// `APPROVED`, `CHANGES_REQUESTED`, `REVIEW_REQUIRED`, or empty.
    #[serde(default, deserialize_with = "null_as_default")]
    pub review_decision: String,
    #[serde(default, deserialize_with = "null_as_default")]
    pub review_requests: Vec<GitHubReviewRequest>,
    /// CI checks: GitHub `CheckRun` and `StatusContext` entries in one list.
    #[serde(default, deserialize_with = "null_as_default")]
    pub status_check_rollup: Vec<GitHubStatusCheck>,
}

/// Requested reviewer: a user (`login`) or a team (`name`).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct GitHubReviewRequest {
    #[serde(default)]
    pub login: Option<String>,
    #[serde(default)]
    pub name: Option<String>,
}

/// One entry of `statusCheckRollup`. A `CheckRun` has `name`, `status`,
/// `conclusion`, `detailsUrl`; a `StatusContext` has `context`, `state`, `targetUrl`.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GitHubStatusCheck {
    #[serde(default)]
    pub name: Option<String>,
    #[serde(default)]
    pub workflow_name: Option<String>,
    #[serde(default)]
    pub status: Option<String>,
    #[serde(default)]
    pub conclusion: Option<String>,
    #[serde(default)]
    pub details_url: Option<String>,
    #[serde(default)]
    pub context: Option<String>,
    #[serde(default)]
    pub state: Option<String>,
    #[serde(default)]
    pub target_url: Option<String>,
}

fn null_as_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: serde::Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

/// PR context to pass when creating a worktree
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PullRequestContext {
    pub number: u32,
    pub title: String,
    pub body: Option<String>,
    pub head_ref_name: String,
    pub base_ref_name: String,
    pub comments: Vec<GitHubComment>,
    pub reviews: Vec<GitHubReview>,
    pub diff: Option<String>,
    /// `owner/name` when the pull request is not the gh-selected repository.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo: Option<String>,
}

/// Loaded PR context info returned to frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoadedPullRequestContext {
    pub number: u32,
    pub title: String,
    pub comment_count: usize,
    pub review_count: usize,
    pub repo_owner: String,
    pub repo_name: String,
}

/// List GitHub pull requests for a repository
///
/// Uses `gh pr list` to fetch PRs from the repository.
/// - state: "open", "closed", "merged", or "all" (default: "open")
/// - Returns up to 100 PRs sorted by creation date (newest first)
const PR_LIST_JSON: &str =
    "number,title,body,state,headRefName,baseRefName,isDraft,createdAt,author,labels";

fn parse_pr_list(
    stdout: &str,
    source: Option<&LinkedGitHubRepo>,
) -> Result<Vec<GitHubPullRequest>, String> {
    let prs: Vec<GitHubPullRequest> =
        serde_json::from_str(stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;
    Ok(prs.into_iter().map(|pr| stamp_pr(pr, source)).collect())
}

fn list_github_prs_once(
    gh: &std::path::Path,
    project_path: &str,
    state_arg: &str,
    source: Option<&LinkedGitHubRepo>,
) -> Result<Vec<GitHubPullRequest>, String> {
    let mut command = gh_command(gh, project_path);
    command.args([
        "pr",
        "list",
        "--json",
        PR_LIST_JSON,
        "-L",
        "1000",
        "--state",
        state_arg,
    ]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh pr list: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("Could not resolve") {
            return Err("Could not resolve repository. Is this a GitHub repository?".to_string());
        }
        return Err(format!("gh pr list failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    parse_pr_list(&stdout, source)
}

pub async fn list_github_prs(
    app: AppHandle,
    project_path: String,
    state: Option<String>,
) -> Result<Vec<GitHubPullRequest>, String> {
    log::trace!("Listing GitHub PRs for {project_path} with state: {state:?}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::list_mrs(&app, &project_path, state).await;
    }
    let gh = resolve_gh_binary(&app);
    let state_arg = state.unwrap_or_else(|| "open".to_string());
    let batches = collect_linked(&project_path, |source| {
        list_github_prs_once(&gh, &project_path, &state_arg, source)
    })?;
    let prs: Vec<GitHubPullRequest> = batches.into_iter().flatten().collect();

    log::trace!("Found {} PRs", prs.len());
    Ok(prs)
}

/// Search GitHub pull requests using GitHub's search syntax
///
/// Uses `gh pr list --search` to query GitHub's search API.
/// This finds PRs beyond the default -L 100 limit.
fn search_github_prs_once(
    gh: &std::path::Path,
    project_path: &str,
    query: &str,
    source: Option<&LinkedGitHubRepo>,
) -> Result<Vec<GitHubPullRequest>, String> {
    let mut command = gh_command(gh, project_path);
    command.args([
        "pr",
        "list",
        "--search",
        query,
        "--json",
        PR_LIST_JSON,
        "-L",
        "100",
        "--state",
        "all",
    ]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh pr list --search: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("Could not resolve") {
            return Err("Could not resolve repository. Is this a GitHub repository?".to_string());
        }
        return Err(format!("gh pr list --search failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    parse_pr_list(&stdout, source)
}

pub async fn search_github_prs(
    app: AppHandle,
    project_path: String,
    query: String,
) -> Result<Vec<GitHubPullRequest>, String> {
    log::trace!("Searching GitHub PRs for {project_path} with query: {query}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::search_mrs(&app, &project_path, query).await;
    }
    let gh = resolve_gh_binary(&app);
    let batches = collect_linked(&project_path, |source| {
        search_github_prs_once(&gh, &project_path, &query, source)
    })?;
    let prs: Vec<GitHubPullRequest> = batches.into_iter().flatten().collect();

    log::trace!("Search found {} PRs", prs.len());
    Ok(prs)
}

/// Get a GitHub PR by number, returning the same type as list_github_prs.
///
/// Uses `gh pr view` to fetch a single PR by exact number.
/// This finds any PR regardless of age or state.
fn view_github_pr_once(
    gh: &std::path::Path,
    project_path: &str,
    pr_number: u32,
    source: Option<&LinkedGitHubRepo>,
) -> Result<GitHubPullRequest, String> {
    let mut command = gh_command(gh, project_path);
    command.args(["pr", "view", &pr_number.to_string(), "--json", PR_LIST_JSON]);
    apply_repo_flag(&mut command, source.map(|source| source.repo.as_str()));
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh pr view: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if is_missing_github_item(&stderr) {
            return Err(format!("PR #{pr_number} not found"));
        }
        return Err(format!("gh pr view failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let pr: GitHubPullRequest =
        serde_json::from_str(&stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;
    Ok(stamp_pr(pr, source))
}

pub async fn get_github_pr_by_number(
    app: AppHandle,
    project_path: String,
    pr_number: u32,
) -> Result<GitHubPullRequest, String> {
    log::trace!("Getting GitHub PR #{pr_number} by number for {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::get_mr_by_number(&app, &project_path, pr_number).await;
    }
    let prs = list_github_prs_by_number(app, project_path, pr_number).await?;
    prs.into_iter()
        .next()
        .ok_or_else(|| format!("PR #{pr_number} not found"))
}

/// Exact-number lookup across every linked GitHub repository.
pub async fn list_github_prs_by_number(
    app: AppHandle,
    project_path: String,
    pr_number: u32,
) -> Result<Vec<GitHubPullRequest>, String> {
    if is_gitlab_project(&project_path) {
        return match super::gitlab_issues::get_mr_by_number(&app, &project_path, pr_number).await {
            Ok(pr) => Ok(vec![pr]),
            Err(error) if error.contains("not found") => Ok(Vec::new()),
            Err(error) => Err(error),
        };
    }
    let gh = resolve_gh_binary(&app);
    let repos = linked_github_repos_at(&project_path);
    let sources: Vec<Option<LinkedGitHubRepo>> = if repos.is_empty() {
        vec![None]
    } else {
        repos.into_iter().map(Some).collect()
    };

    let mut prs = Vec::new();
    let mut errors = Vec::new();
    for source in &sources {
        match view_github_pr_once(&gh, &project_path, pr_number, source.as_ref()) {
            Ok(pr) => prs.push(pr),
            Err(error) if is_missing_github_item(&error) || error.contains("not found") => {}
            Err(error) if is_gh_cli_auth_error(&error) => return Err(error),
            Err(error) => errors.push(error),
        }
    }
    if prs.is_empty() {
        if let Some(error) = errors.into_iter().next() {
            return Err(error);
        }
    }
    Ok(prs)
}

/// Get detailed information about a specific GitHub PR
///
/// Uses `gh pr view` to fetch the PR with comments and reviews.
/// `repo` is `owner/name` when the pull request lives on a remote other than the gh default.
pub async fn get_github_pr(
    app: AppHandle,
    project_path: String,
    pr_number: u32,
    repo: Option<String>,
) -> Result<GitHubPullRequestDetail, String> {
    log::trace!("Getting GitHub PR #{pr_number} for {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::get_mr_detail(&app, &project_path, pr_number).await;
    }
    let gh = resolve_gh_binary(&app);
    let mut command = gh_command(&gh, &project_path);
    command.args([
        "pr",
        "view",
        &pr_number.to_string(),
        "--json",
        "number,title,body,state,headRefName,baseRefName,isDraft,createdAt,author,url,labels,comments,reviews,additions,deletions,reviewDecision,reviewRequests,statusCheckRollup",
    ]);
    apply_repo_flag(&mut command, repo.as_deref());
    let output = command
        .output()
        .map_err(|e| format!("Failed to run gh pr view: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("Could not resolve") || stderr.contains("not found") {
            return Err(format!("PR #{pr_number} not found"));
        }
        return Err(format!("gh pr view failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let pr: GitHubPullRequestDetail =
        serde_json::from_str(&stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;

    log::trace!("Got PR #{}: {}", pr.number, pr.title);
    Ok(pr)
}

/// Fetch inline review comments for a PR.
///
/// Uses GitHub GraphQL review threads instead of REST review comments so GitHub
/// calculates `isOutdated` / `isResolved` for us. REST exposes line/position
/// fields, but those are not a reliable way to infer thread status. The UI
/// defaults to open (non-outdated, non-resolved) comments and can show the rest.
pub async fn get_pr_review_comments(
    app: AppHandle,
    project_path: String,
    pr_number: u32,
) -> Result<Vec<GitHubReviewComment>, String> {
    log::trace!("Getting review comments for PR #{pr_number} in {project_path}");

    if is_gitlab_project(&project_path) {
        return super::gitlab_issues::get_mr_review_comments(&app, &project_path, pr_number);
    }

    let gh = resolve_gh_binary(&app);
    let repo_id = get_repo_identifier(&project_path)?;
    let query = r#"
query($owner: String!, $repo: String!, $prNumber: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $prNumber) {
      reviewThreads(first: 100) {
        nodes {
          isOutdated
          isResolved
          comments(first: 100) {
            nodes {
              author {
                login
              }
              body
              createdAt
              diffHunk
              path
              startLine
              line
            }
          }
        }
      }
    }
  }
}
"#;
    let args = vec![
        "api".to_string(),
        "graphql".to_string(),
        "-f".to_string(),
        format!("owner={}", repo_id.owner),
        "-f".to_string(),
        format!("repo={}", repo_id.repo),
        "-F".to_string(),
        format!("prNumber={pr_number}"),
        "-f".to_string(),
        format!("query={query}"),
    ];

    let output = gh_command(&gh, &project_path)
        .args(&args)
        .output()
        .map_err(|e| format!("Failed to run gh api graphql: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("404") || stderr.contains("Not Found") {
            return Err(format!("PR #{pr_number} not found"));
        }
        return Err(format!("gh api graphql failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let response: ReviewThreadsResponse =
        serde_json::from_str(&stdout).map_err(|e| format!("Failed to parse gh response: {e}"))?;

    let threads = response.data.repository.pull_request.review_threads.nodes;
    let total_threads = threads.len();
    let open_threads = threads
        .iter()
        .filter(|thread| !thread.is_outdated && !thread.is_resolved)
        .count();
    let total_comments: usize = threads
        .iter()
        .map(|thread| thread.comments.nodes.len())
        .sum();
    let comments = review_comments_from_threads(threads);

    log::trace!(
        "Got {} review comments for PR #{pr_number} ({} total comments across {} threads, {} open)",
        comments.len(),
        total_comments,
        total_threads,
        open_threads
    );
    Ok(comments)
}

/// Generate a branch name from a PR
/// e.g., PR #123 "Fix the login bug" -> "pr-123-fix-the-login-bug"
pub fn generate_branch_name_from_pr(pr_number: u32, title: &str) -> String {
    let slug = slugify_issue_title(title);
    format!("pr-{pr_number}-{slug}")
}

/// Format PR context as markdown for the context file
pub fn format_pr_context_markdown(ctx: &PullRequestContext) -> String {
    let mut content = String::new();

    content.push_str(&format!(
        "# GitHub Pull Request #{}: {}\n\n",
        ctx.number, ctx.title
    ));

    content.push_str(&format!(
        "**Branch:** `{}` → `{}`\n\n",
        ctx.head_ref_name, ctx.base_ref_name
    ));

    content.push_str("---\n\n");

    content.push_str("## Description\n\n");
    if let Some(body) = &ctx.body {
        if !body.is_empty() {
            content.push_str(body);
        } else {
            content.push_str("*No description provided.*");
        }
    } else {
        content.push_str("*No description provided.*");
    }
    content.push_str("\n\n");

    if !ctx.reviews.is_empty() {
        content.push_str("## Reviews\n\n");
        for review in &ctx.reviews {
            let submitted = review.submitted_at.as_deref().unwrap_or("Unknown date");
            content.push_str(&format!(
                "### @{} - {} ({})\n\n",
                review.author.login, review.state, submitted
            ));
            if !review.body.is_empty() {
                content.push_str(&review.body);
                content.push_str("\n\n");
            }
            content.push_str("---\n\n");
        }
    }

    if !ctx.comments.is_empty() {
        content.push_str("## Comments\n\n");
        for comment in &ctx.comments {
            content.push_str(&format!(
                "### @{} ({})\n\n",
                comment.author.login, comment.created_at
            ));
            content.push_str(&comment.body);
            content.push_str("\n\n---\n\n");
        }
    }

    // Add diff section if available
    if let Some(diff) = &ctx.diff {
        if !diff.is_empty() {
            content.push_str("## Changes (Diff)\n\n");
            content.push_str("```diff\n");
            content.push_str(diff);
            if !diff.ends_with('\n') {
                content.push('\n');
            }
            content.push_str("```\n\n");
        }
    }

    content.push_str("---\n\n");
    content.push_str("*Review this pull request and provide feedback or make changes.*\n");

    content
}

/// Get the diff for a PR using `gh pr diff`
///
/// Returns the diff as a string, truncated to 100KB if too large.
pub fn get_pr_diff(
    app: &AppHandle,
    project_path: &str,
    pr_number: u32,
    repo: Option<&str>,
) -> Result<String, String> {
    log::debug!("Fetching diff for PR #{pr_number} in {project_path}");

    let diff = if is_gitlab_project(project_path) {
        super::gitlab_issues::get_mr_diff(app, project_path, pr_number)?
    } else {
        let gh_binary = resolve_gh_binary(app);
        let mut command = gh_command(&gh_binary, project_path);
        command.args(["pr", "diff", &pr_number.to_string(), "--color", "never"]);
        apply_repo_flag(&mut command, repo);
        let output = command
            .output()
            .map_err(|e| format!("Failed to run gh pr diff: {e}"))?;

        if !output.status.success() {
            let stderr = String::from_utf8_lossy(&output.stderr);
            log::debug!("gh pr diff failed: {stderr}");
            // Return empty string on failure (diff might not be available)
            return Ok(String::new());
        }
        String::from_utf8_lossy(&output.stdout).to_string()
    };

    log::debug!("Got diff for PR #{pr_number}: {} bytes", diff.len());

    // Truncate if > 100KB
    const MAX_DIFF_SIZE: usize = 100_000;
    if diff.len() > MAX_DIFF_SIZE {
        // Find a safe UTF-8 char boundary near MAX_DIFF_SIZE
        let end = diff
            .char_indices()
            .take_while(|(i, _)| *i < MAX_DIFF_SIZE)
            .last()
            .map(|(i, c)| i + c.len_utf8())
            .unwrap_or(MAX_DIFF_SIZE.min(diff.len()));
        Ok(format!(
            "{}...\n\n[Diff truncated at 100KB - {} bytes total.]",
            &diff[..end],
            diff.len(),
        ))
    } else {
        Ok(diff)
    }
}

/// Load/refresh PR context for a session by fetching data from GitHub
///
/// Context is stored in shared location: `git-context/{repo_key}-pr-{number}.md`
/// Multiple sessions can reference the same context file.
pub async fn load_pr_context(
    app: tauri::AppHandle,
    session_id: String,
    pr_number: u32,
    project_path: String,
) -> Result<LoadedPullRequestContext, String> {
    log::trace!("Loading PR #{pr_number} context for session {session_id}");

    // Get repo identifier for shared storage
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Fetch PR data from GitHub
    let pr = get_github_pr(app.clone(), project_path.clone(), pr_number, None).await?;

    // Fetch the diff
    let diff = get_pr_diff(&app, &project_path, pr_number, None).ok();

    // Create PR context
    let ctx = PullRequestContext {
        number: pr.number,
        title: pr.title.clone(),
        body: pr.body,
        head_ref_name: pr.head_ref_name,
        base_ref_name: pr.base_ref_name,
        comments: pr.comments,
        reviews: pr.reviews.clone(),
        diff,
        repo: None,
    };

    // Write to shared git-context directory
    let contexts_dir = get_github_contexts_dir(&app)?;
    std::fs::create_dir_all(&contexts_dir)
        .map_err(|e| format!("Failed to create git-context directory: {e}"))?;

    // File format: {repo_key}-pr-{number}.md
    let context_file = contexts_dir.join(format!("{repo_key}-pr-{pr_number}.md"));
    let context_content = format_pr_context_markdown(&ctx);

    std::fs::write(&context_file, context_content)
        .map_err(|e| format!("Failed to write PR context file: {e}"))?;

    // Add reference tracking
    add_pr_reference(&app, &repo_key, pr_number, &session_id)?;

    log::debug!(
        "PR context loaded successfully for PR #{} ({} comments, {} reviews, diff: {} bytes)",
        pr_number,
        ctx.comments.len(),
        ctx.reviews.len(),
        ctx.diff.as_ref().map(|d| d.len()).unwrap_or(0)
    );

    Ok(LoadedPullRequestContext {
        number: pr.number,
        title: pr.title,
        comment_count: ctx.comments.len(),
        review_count: pr.reviews.len(),
        repo_owner: repo_id.owner,
        repo_name: repo_id.repo,
    })
}

/// List all loaded PR contexts for a session
pub async fn list_loaded_pr_contexts(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
) -> Result<Vec<LoadedPullRequestContext>, String> {
    log::trace!("Listing loaded PR contexts for session {session_id}");

    let pr_keys = if let Some(ref wt_id) = worktree_id {
        get_preferred_pr_refs(&app, &session_id, wt_id)
    } else {
        get_session_pr_refs(&app, &session_id)?
    };

    if pr_keys.is_empty() {
        return Ok(vec![]);
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let mut contexts = Vec::new();

    for key in pr_keys {
        // Parse key format: "{owner}-{repo}-{number}"
        if let Some((owner, repo, number)) = parse_context_key(&key) {
            let repo_key = format!("{owner}-{repo}");
            let context_file = contexts_dir.join(format!("{repo_key}-pr-{number}.md"));

            if let Ok(content) = std::fs::read_to_string(&context_file) {
                // Parse title from first line: "# GitHub Pull Request #123: Title"
                let title = content
                    .lines()
                    .next()
                    .and_then(|line| {
                        line.strip_prefix("# GitHub Pull Request #")
                            .and_then(|rest| rest.split_once(": "))
                            .map(|(_, title)| title.to_string())
                    })
                    .unwrap_or_else(|| format!("PR #{number}"));

                // Count comments by counting "### @" headers in Comments section
                let comment_count = content
                    .find("## Comments")
                    .map(|start| content[start..].matches("### @").count())
                    .unwrap_or(0);

                // Count reviews by counting "### @" headers in Reviews section
                let review_count = content
                    .find("## Reviews")
                    .map(|start| {
                        let reviews_section = &content[start..];
                        let end = reviews_section
                            .find("## Comments")
                            .unwrap_or(reviews_section.len());
                        reviews_section[..end].matches("### @").count()
                    })
                    .unwrap_or(0);

                contexts.push(LoadedPullRequestContext {
                    number,
                    title,
                    comment_count,
                    review_count,
                    repo_owner: owner,
                    repo_name: repo,
                });
            }
        }
    }

    // Sort by PR number
    contexts.sort_by_key(|c| c.number);

    log::trace!("Found {} loaded PR contexts", contexts.len());
    Ok(contexts)
}

/// Remove a loaded PR context for a session
pub async fn remove_pr_context(
    app: tauri::AppHandle,
    session_id: String,
    pr_number: u32,
    project_path: String,
) -> Result<(), String> {
    log::trace!("Removing PR #{pr_number} context for session {session_id}");

    // Get repo identifier
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Remove reference
    let is_orphaned = remove_pr_reference(&app, &repo_key, pr_number, &session_id)?;

    // If orphaned, delete the shared file immediately
    if is_orphaned {
        let contexts_dir = get_github_contexts_dir(&app)?;
        let context_file = contexts_dir.join(format!("{repo_key}-pr-{pr_number}.md"));

        if context_file.exists() {
            std::fs::remove_file(&context_file)
                .map_err(|e| format!("Failed to remove PR context file: {e}"))?;
            log::trace!("Deleted orphaned PR context file");
        }
    }

    log::trace!("PR context removed successfully");
    Ok(())
}

/// Get the content of a loaded issue context file
pub async fn get_issue_context_content(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
    issue_number: u32,
    project_path: String,
) -> Result<String, String> {
    // Get repo identifier
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Verify the context is effective for this session, including fallback.
    let refs = if let Some(ref wt_id) = worktree_id {
        get_preferred_issue_refs(&app, &session_id, wt_id)
    } else {
        get_session_issue_refs(&app, &session_id)?
    };
    let expected_key = format!("{repo_key}-{issue_number}");
    if !refs.contains(&expected_key) {
        return Err(format!(
            "Session does not have issue #{issue_number} loaded"
        ));
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let context_file = contexts_dir.join(format!("{repo_key}-issue-{issue_number}.md"));

    if !context_file.exists() {
        return Err(format!(
            "Issue context file not found for issue #{issue_number}"
        ));
    }

    std::fs::read_to_string(&context_file)
        .map_err(|e| format!("Failed to read issue context file: {e}"))
}

/// Get the content of a loaded PR context file
pub async fn get_pr_context_content(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
    pr_number: u32,
    project_path: String,
) -> Result<String, String> {
    // Get repo identifier
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Verify the context is effective for this session, including fallback.
    let refs = if let Some(ref wt_id) = worktree_id {
        get_preferred_pr_refs(&app, &session_id, wt_id)
    } else {
        get_session_pr_refs(&app, &session_id)?
    };
    let expected_key = format!("{repo_key}-{pr_number}");
    if !refs.contains(&expected_key) {
        return Err(format!("Session does not have PR #{pr_number} loaded"));
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let context_file = contexts_dir.join(format!("{repo_key}-pr-{pr_number}.md"));

    if !context_file.exists() {
        return Err(format!("PR context file not found for PR #{pr_number}"));
    }

    std::fs::read_to_string(&context_file)
        .map_err(|e| format!("Failed to read PR context file: {e}"))
}

// =============================================================================
// Dependabot Alert / Security Types and Commands
// =============================================================================

/// Raw package info from GitHub Dependabot API
#[derive(Debug, Clone, Deserialize)]
pub struct DependabotPackageRaw {
    pub name: String,
    pub ecosystem: String,
}

/// Raw dependency from GitHub Dependabot API
#[derive(Debug, Clone, Deserialize)]
pub struct DependabotDependencyRaw {
    pub package: DependabotPackageRaw,
    pub manifest_path: String,
}

/// Raw security advisory from GitHub Dependabot API
#[derive(Debug, Clone, Deserialize)]
pub struct SecurityAdvisoryRaw {
    pub ghsa_id: String,
    pub cve_id: Option<String>,
    pub summary: String,
    pub description: String,
    pub severity: String,
}

/// Raw Dependabot alert from GitHub REST API
#[derive(Debug, Clone, Deserialize)]
pub struct DependabotAlertRaw {
    pub number: u32,
    pub state: String,
    pub dependency: DependabotDependencyRaw,
    pub security_advisory: SecurityAdvisoryRaw,
    pub created_at: String,
    pub html_url: String,
    pub dismissed_reason: Option<String>,
    pub dismissed_comment: Option<String>,
    pub fixed_at: Option<String>,
}

/// Dependabot alert flattened for frontend consumption
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DependabotAlert {
    pub number: u32,
    pub state: String,
    pub package_name: String,
    pub package_ecosystem: String,
    pub manifest_path: String,
    pub ghsa_id: String,
    pub cve_id: Option<String>,
    pub severity: String,
    pub summary: String,
    pub description: String,
    pub created_at: String,
    pub html_url: String,
}

/// Security alert context to pass when creating a worktree
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SecurityAlertContext {
    pub number: u32,
    pub package_name: String,
    pub package_ecosystem: String,
    pub severity: String,
    pub summary: String,
    pub description: String,
    pub ghsa_id: String,
    pub cve_id: Option<String>,
    pub manifest_path: String,
    pub html_url: Option<String>,
}

/// Loaded security alert context info returned to frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoadedSecurityAlertContext {
    pub number: u32,
    pub package_name: String,
    pub severity: String,
    pub summary: String,
    pub repo_owner: String,
    pub repo_name: String,
}

impl DependabotAlertRaw {
    pub fn into_frontend(self) -> DependabotAlert {
        DependabotAlert {
            number: self.number,
            state: self.state,
            package_name: self.dependency.package.name,
            package_ecosystem: self.dependency.package.ecosystem,
            manifest_path: self.dependency.manifest_path,
            ghsa_id: self.security_advisory.ghsa_id,
            cve_id: self.security_advisory.cve_id,
            severity: self.security_advisory.severity,
            summary: self.security_advisory.summary,
            description: self.security_advisory.description,
            created_at: self.created_at,
            html_url: self.html_url,
        }
    }
}

// =============================================================================
// Repository Security Advisory Types
// =============================================================================

/// Vulnerability package from GitHub Security Advisory API
#[derive(Debug, Clone, Deserialize)]
pub struct AdvisoryVulnerabilityPackageRaw {
    pub name: String,
    pub ecosystem: String,
}

/// Vulnerability entry from GitHub Security Advisory API
#[derive(Debug, Clone, Deserialize)]
pub struct AdvisoryVulnerabilityRaw {
    pub package: Option<AdvisoryVulnerabilityPackageRaw>,
    pub vulnerable_version_range: Option<String>,
    pub patched_versions: Option<String>,
    pub vulnerable_functions: Option<Vec<String>>,
}

/// Author from GitHub Security Advisory API
#[derive(Debug, Clone, Deserialize)]
pub struct AdvisoryAuthorRaw {
    pub login: String,
}

/// Raw repository security advisory from GitHub REST API
#[derive(Debug, Clone, Deserialize)]
pub struct RepositoryAdvisoryRaw {
    pub ghsa_id: String,
    pub cve_id: Option<String>,
    pub summary: String,
    pub description: Option<String>,
    pub severity: Option<String>,
    pub state: String,
    pub author: Option<AdvisoryAuthorRaw>,
    pub publisher: Option<AdvisoryAuthorRaw>,
    pub created_at: String,
    pub published_at: Option<String>,
    pub html_url: String,
    pub vulnerabilities: Vec<AdvisoryVulnerabilityRaw>,
}

/// Vulnerability info for frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AdvisoryVulnerability {
    pub package_name: String,
    pub package_ecosystem: String,
    pub vulnerable_version_range: Option<String>,
    pub patched_versions: Option<String>,
}

/// Repository security advisory for frontend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RepositoryAdvisory {
    pub ghsa_id: String,
    pub cve_id: Option<String>,
    pub summary: String,
    pub description: String,
    pub severity: String,
    pub state: String,
    pub author_login: Option<String>,
    pub created_at: String,
    pub published_at: Option<String>,
    pub html_url: String,
    pub vulnerabilities: Vec<AdvisoryVulnerability>,
}

/// Advisory context to pass when creating a worktree
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AdvisoryContext {
    pub ghsa_id: String,
    pub severity: String,
    pub summary: String,
    pub description: String,
    pub cve_id: Option<String>,
    pub vulnerabilities: Vec<AdvisoryVulnerability>,
    pub html_url: Option<String>,
}

/// Loaded advisory context info returned from backend
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoadedAdvisoryContext {
    pub ghsa_id: String,
    pub severity: String,
    pub summary: String,
    pub repo_owner: String,
    pub repo_name: String,
}

impl RepositoryAdvisoryRaw {
    pub fn into_frontend(self) -> RepositoryAdvisory {
        let vulnerabilities: Vec<AdvisoryVulnerability> = self
            .vulnerabilities
            .into_iter()
            .filter_map(|v| {
                v.package.map(|pkg| AdvisoryVulnerability {
                    package_name: pkg.name,
                    package_ecosystem: pkg.ecosystem,
                    vulnerable_version_range: v.vulnerable_version_range,
                    patched_versions: v.patched_versions,
                })
            })
            .collect();

        RepositoryAdvisory {
            ghsa_id: self.ghsa_id,
            cve_id: self.cve_id,
            summary: self.summary,
            description: self.description.unwrap_or_default(),
            severity: self.severity.unwrap_or_else(|| "unknown".to_string()),
            state: self.state,
            author_login: self.author.map(|a| a.login),
            created_at: self.created_at,
            published_at: self.published_at,
            html_url: self.html_url,
            vulnerabilities,
        }
    }
}

/// Generate a branch name from a security alert
pub fn generate_branch_name_from_security_alert(
    alert_number: u32,
    package_name: &str,
    summary: &str,
) -> String {
    let slug = slugify_issue_title(summary);
    // Include package name in branch, truncated
    let pkg = package_name.replace('/', "-").replace('@', "");
    let pkg_truncated;
    let pkg_short = if pkg.len() > 20 {
        pkg_truncated = pkg.chars().take(20).collect::<String>();
        &pkg_truncated
    } else {
        &pkg
    };
    format!("security-{alert_number}-{pkg_short}-{slug}")
}

/// Format security alert context as markdown
pub fn format_security_context_markdown(ctx: &SecurityAlertContext) -> String {
    let mut content = String::new();

    content.push_str(&format!(
        "# Dependabot Alert #{}: {}\n\n",
        ctx.number, ctx.summary
    ));

    content.push_str(&format!(
        "**Severity:** {} | **Package:** {} ({}) | **Manifest:** {}\n\n",
        ctx.severity, ctx.package_name, ctx.package_ecosystem, ctx.manifest_path
    ));

    content.push_str(&format!("**GHSA:** {}", ctx.ghsa_id));
    if let Some(ref cve) = ctx.cve_id {
        content.push_str(&format!(" | **CVE:** {cve}"));
    }
    content.push_str("\n\n---\n\n");

    content.push_str("## Description\n\n");
    content.push_str(&ctx.description);
    content.push_str("\n\n---\n\n");
    content.push_str("*Fix this security vulnerability.*\n");

    content
}

/// Generate branch name from advisory
pub fn generate_branch_name_from_advisory(ghsa_id: &str, summary: &str) -> String {
    let slug: String = summary
        .to_lowercase()
        .chars()
        .map(|c| if c.is_alphanumeric() { c } else { '-' })
        .collect::<String>()
        .split('-')
        .filter(|s| !s.is_empty())
        .collect::<Vec<_>>()
        .join("-");
    // Truncate on a UTF-8 char boundary so multi-byte summaries never panic.
    let slug = if slug.len() > 40 {
        &slug[..slug.floor_char_boundary(40)]
    } else {
        &slug
    };
    let slug = slug.trim_end_matches('-');
    // Use short GHSA ID (remove "GHSA-" prefix for branch name brevity)
    let ghsa_short = ghsa_id.strip_prefix("GHSA-").unwrap_or(ghsa_id);
    format!("advisory-{ghsa_short}-{slug}")
}

/// Format advisory context as markdown
pub fn format_advisory_context_markdown(ctx: &AdvisoryContext) -> String {
    let mut content = String::new();

    content.push_str(&format!(
        "# Security Advisory {}: {}\n\n",
        ctx.ghsa_id, ctx.summary
    ));

    content.push_str(&format!("**Severity:** {}", ctx.severity));
    if let Some(ref cve) = ctx.cve_id {
        content.push_str(&format!(" | **CVE:** {cve}"));
    }
    content.push_str("\n\n");

    if !ctx.vulnerabilities.is_empty() {
        content.push_str("## Affected Packages\n\n");
        for vuln in &ctx.vulnerabilities {
            content.push_str(&format!(
                "- **{}** ({})",
                vuln.package_name, vuln.package_ecosystem
            ));
            if let Some(ref range) = vuln.vulnerable_version_range {
                content.push_str(&format!(" — vulnerable: {range}"));
            }
            if let Some(ref patched) = vuln.patched_versions {
                content.push_str(&format!(", patched: {patched}"));
            }
            content.push('\n');
        }
        content.push('\n');
    }

    content.push_str("---\n\n## Description\n\n");
    content.push_str(&ctx.description);
    content.push_str("\n\n---\n\n");
    content.push_str("*Fix this security advisory.*\n");

    content
}

/// List Dependabot alerts for a repository
///
/// Uses `gh api` to fetch Dependabot alerts from the repository.
/// - state: "open", "dismissed", "fixed", "auto_dismissed" (default: "open")
/// - Returns up to 100 alerts
pub async fn list_dependabot_alerts(
    app: AppHandle,
    project_path: String,
    state: Option<String>,
) -> Result<Vec<DependabotAlert>, String> {
    log::trace!("Listing Dependabot alerts for {project_path} with state: {state:?}");

    // Dependabot is GitHub-only. The Security tab is hidden for GitLab; return
    // an empty list so badges and web access don't shell out to `gh`.
    if is_gitlab_project(&project_path) {
        return Ok(vec![]);
    }

    let gh = resolve_gh_binary(&app);
    let repo_id = get_repo_identifier(&project_path)?;
    let state_arg = state.unwrap_or_else(|| "open".to_string());

    let endpoint = format!(
        "/repos/{}/{}/dependabot/alerts?state={}&per_page=100",
        repo_id.owner, repo_id.repo, state_arg
    );

    let output = gh_command(&gh, &project_path)
        .args(["api", &endpoint])
        .output()
        .map_err(|e| format!("Failed to run gh api: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("404") || stderr.contains("Dependabot alerts are not available") {
            log::debug!("Dependabot alerts not available for this repo, returning empty list");
            return Ok(vec![]);
        }
        if stderr.contains("403") {
            return Err("Insufficient permissions to access Dependabot alerts.".to_string());
        }
        return Err(format!("gh api failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let raw_alerts: Vec<DependabotAlertRaw> = serde_json::from_str(&stdout)
        .map_err(|e| format!("Failed to parse Dependabot alerts response: {e}"))?;

    let alerts: Vec<DependabotAlert> = raw_alerts.into_iter().map(|a| a.into_frontend()).collect();

    log::trace!("Found {} Dependabot alerts", alerts.len());
    Ok(alerts)
}

/// Get a single Dependabot alert by number
pub async fn get_dependabot_alert(
    app: AppHandle,
    project_path: String,
    alert_number: u32,
) -> Result<DependabotAlert, String> {
    if is_gitlab_project(&project_path) {
        return Err("Security alerts are not available for GitLab projects.".to_string());
    }

    let gh = resolve_gh_binary(&app);
    let repo_id = get_repo_identifier(&project_path)?;

    let endpoint = format!(
        "/repos/{}/{}/dependabot/alerts/{alert_number}",
        repo_id.owner, repo_id.repo
    );

    let output = gh_command(&gh, &project_path)
        .args(["api", &endpoint])
        .output()
        .map_err(|e| format!("Failed to run gh api: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("404") {
            return Err(format!("Dependabot alert #{alert_number} not found"));
        }
        return Err(format!("gh api failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let raw: DependabotAlertRaw = serde_json::from_str(&stdout)
        .map_err(|e| format!("Failed to parse Dependabot alert response: {e}"))?;

    Ok(raw.into_frontend())
}

/// Load/refresh security alert context for a session by fetching data from GitHub
///
/// Context is stored in shared location: `git-context/{repo_key}-security-{number}.md`
/// Multiple sessions can reference the same context file.
pub async fn load_security_alert_context(
    app: tauri::AppHandle,
    session_id: String,
    alert_number: u32,
    project_path: String,
) -> Result<LoadedSecurityAlertContext, String> {
    log::trace!("Loading security alert #{alert_number} context for session {session_id}");

    if is_gitlab_project(&project_path) {
        return Err("Security alerts are not available for GitLab projects.".to_string());
    }

    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Fetch alert from GitHub
    let alert_raw = {
        let gh = resolve_gh_binary(&app);
        let endpoint = format!(
            "/repos/{}/{}/dependabot/alerts/{alert_number}",
            repo_id.owner, repo_id.repo
        );
        let output = gh_command(&gh, &project_path)
            .args(["api", &endpoint])
            .output()
            .map_err(|e| format!("Failed to run gh api: {e}"))?;

        if !output.status.success() {
            let stderr = String::from_utf8_lossy(&output.stderr);
            return Err(format!("Failed to fetch Dependabot alert: {stderr}"));
        }

        let stdout = String::from_utf8_lossy(&output.stdout);
        serde_json::from_str::<DependabotAlertRaw>(&stdout)
            .map_err(|e| format!("Failed to parse Dependabot alert: {e}"))?
    };

    let ctx = SecurityAlertContext {
        number: alert_raw.number,
        package_name: alert_raw.dependency.package.name.clone(),
        package_ecosystem: alert_raw.dependency.package.ecosystem.clone(),
        severity: alert_raw.security_advisory.severity.clone(),
        summary: alert_raw.security_advisory.summary.clone(),
        description: alert_raw.security_advisory.description.clone(),
        ghsa_id: alert_raw.security_advisory.ghsa_id.clone(),
        cve_id: alert_raw.security_advisory.cve_id.clone(),
        manifest_path: alert_raw.dependency.manifest_path.clone(),
        html_url: Some(alert_raw.html_url.clone()),
    };

    // Write to shared git-context directory
    let contexts_dir = get_github_contexts_dir(&app)?;
    std::fs::create_dir_all(&contexts_dir)
        .map_err(|e| format!("Failed to create git-context directory: {e}"))?;

    let context_file = contexts_dir.join(format!("{repo_key}-security-{alert_number}.md"));
    let context_content = format_security_context_markdown(&ctx);

    std::fs::write(&context_file, context_content)
        .map_err(|e| format!("Failed to write security context file: {e}"))?;

    add_security_reference(&app, &repo_key, alert_number, &session_id)?;

    Ok(LoadedSecurityAlertContext {
        number: alert_raw.number,
        package_name: alert_raw.dependency.package.name,
        severity: alert_raw.security_advisory.severity,
        summary: alert_raw.security_advisory.summary,
        repo_owner: repo_id.owner,
        repo_name: repo_id.repo,
    })
}

/// List all loaded security alert contexts for a session
pub async fn list_loaded_security_contexts(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
) -> Result<Vec<LoadedSecurityAlertContext>, String> {
    log::trace!("Listing loaded security contexts for session {session_id}");

    let mut security_keys = get_session_security_refs(&app, &session_id)?;

    // Also check worktree_id refs (create_worktree stores refs under worktree_id)
    if let Some(ref wt_id) = worktree_id {
        if let Ok(wt_keys) = get_session_security_refs(&app, wt_id) {
            for key in wt_keys {
                if !security_keys.contains(&key) {
                    security_keys.push(key);
                }
            }
        }
    }

    if security_keys.is_empty() {
        return Ok(vec![]);
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let mut contexts = Vec::new();

    for key in security_keys {
        if let Some((owner, repo, number)) = parse_context_key(&key) {
            let repo_key = format!("{owner}-{repo}");
            let context_file = contexts_dir.join(format!("{repo_key}-security-{number}.md"));

            if let Ok(content) = std::fs::read_to_string(&context_file) {
                // Parse from first line: "# Dependabot Alert #42: Summary text"
                let summary = content
                    .lines()
                    .next()
                    .and_then(|line| {
                        line.strip_prefix("# Dependabot Alert #")
                            .and_then(|rest| rest.split_once(": "))
                            .map(|(_, title)| title.to_string())
                    })
                    .unwrap_or_else(|| format!("Alert #{number}"));

                // Parse severity and package from third line (index 2)
                // "**Severity:** critical | **Package:** lodash (npm) | **Manifest:** package.json"
                let (severity, package_name) = content
                    .lines()
                    .nth(2)
                    .map(|line| {
                        let sev = line
                            .split("**Severity:** ")
                            .nth(1)
                            .and_then(|s| s.split(" |").next())
                            .unwrap_or("unknown")
                            .to_string();
                        let pkg = line
                            .split("**Package:** ")
                            .nth(1)
                            .and_then(|s| s.split(" (").next())
                            .unwrap_or("unknown")
                            .to_string();
                        (sev, pkg)
                    })
                    .unwrap_or_else(|| ("unknown".to_string(), "unknown".to_string()));

                contexts.push(LoadedSecurityAlertContext {
                    number,
                    package_name,
                    severity,
                    summary,
                    repo_owner: owner,
                    repo_name: repo,
                });
            }
        }
    }

    contexts.sort_by_key(|c| c.number);
    log::trace!("Found {} loaded security contexts", contexts.len());
    Ok(contexts)
}

/// Remove a loaded security alert context for a session
pub async fn remove_security_context(
    app: tauri::AppHandle,
    session_id: String,
    alert_number: u32,
    project_path: String,
) -> Result<(), String> {
    log::trace!("Removing security alert #{alert_number} context for session {session_id}");

    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    let is_orphaned = remove_security_reference(&app, &repo_key, alert_number, &session_id)?;

    if is_orphaned {
        let contexts_dir = get_github_contexts_dir(&app)?;
        let context_file = contexts_dir.join(format!("{repo_key}-security-{alert_number}.md"));

        if context_file.exists() {
            std::fs::remove_file(&context_file)
                .map_err(|e| format!("Failed to remove security context file: {e}"))?;
            log::trace!("Deleted orphaned security context file");
        }
    }

    log::trace!("Security context removed successfully");
    Ok(())
}

/// Get the content of a loaded security alert context file
pub async fn get_security_context_content(
    app: tauri::AppHandle,
    session_id: String,
    alert_number: u32,
    project_path: String,
) -> Result<String, String> {
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    let refs = get_session_security_refs(&app, &session_id)?;
    let expected_key = format!("{repo_key}-{alert_number}");
    if !refs.contains(&expected_key) {
        return Err(format!(
            "Session does not have security alert #{alert_number} loaded"
        ));
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let context_file = contexts_dir.join(format!("{repo_key}-security-{alert_number}.md"));

    if !context_file.exists() {
        return Err(format!(
            "Security context file not found for alert #{alert_number}"
        ));
    }

    std::fs::read_to_string(&context_file)
        .map_err(|e| format!("Failed to read security context file: {e}"))
}

// =============================================================================
// Repository Security Advisory Commands
// =============================================================================

/// List repository security advisories
///
/// Uses `gh api` to fetch security advisories from the repository.
/// - state: "draft", "published", "triage", "closed", or omit for all
/// - Returns up to 100 advisories
pub async fn list_repository_advisories(
    app: AppHandle,
    project_path: String,
    state: Option<String>,
) -> Result<Vec<RepositoryAdvisory>, String> {
    log::trace!("Listing repository advisories for {project_path} with state: {state:?}");

    if is_gitlab_project(&project_path) {
        return Ok(vec![]);
    }

    let gh = resolve_gh_binary(&app);
    let repo_id = get_repo_identifier(&project_path)?;

    let mut endpoint = format!(
        "/repos/{}/{}/security-advisories?per_page=100",
        repo_id.owner, repo_id.repo
    );
    if let Some(ref s) = state {
        endpoint.push_str(&format!("&state={s}"));
    }

    let output = gh_command(&gh, &project_path)
        .args(["api", &endpoint])
        .output()
        .map_err(|e| format!("Failed to run gh api: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("not a git repository") {
            return Err("Not a git repository".to_string());
        }
        if stderr.contains("404") {
            log::debug!("Repository advisories not available for this repo, returning empty list");
            return Ok(vec![]);
        }
        if stderr.contains("403") {
            return Err("Insufficient permissions to access security advisories.".to_string());
        }
        return Err(format!("gh api failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let raw: Vec<RepositoryAdvisoryRaw> = serde_json::from_str(&stdout)
        .map_err(|e| format!("Failed to parse advisories response: {e}"))?;

    let advisories: Vec<RepositoryAdvisory> = raw.into_iter().map(|a| a.into_frontend()).collect();

    log::trace!("Found {} repository advisories", advisories.len());
    Ok(advisories)
}

/// Get a single repository security advisory by GHSA ID
pub async fn get_repository_advisory(
    app: AppHandle,
    project_path: String,
    ghsa_id: String,
) -> Result<RepositoryAdvisory, String> {
    if is_gitlab_project(&project_path) {
        return Err("Security advisories are not available for GitLab projects.".to_string());
    }

    let gh = resolve_gh_binary(&app);
    let repo_id = get_repo_identifier(&project_path)?;

    let endpoint = format!(
        "/repos/{}/{}/security-advisories/{ghsa_id}",
        repo_id.owner, repo_id.repo
    );

    let output = gh_command(&gh, &project_path)
        .args(["api", &endpoint])
        .output()
        .map_err(|e| format!("Failed to run gh api: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        if is_gh_cli_auth_error(&stderr) {
            return Err("GitHub CLI not authenticated. Run 'gh auth login' first.".to_string());
        }
        if stderr.contains("404") {
            return Err(format!("Advisory {ghsa_id} not found"));
        }
        return Err(format!("gh api failed: {stderr}"));
    }

    let stdout = String::from_utf8_lossy(&output.stdout);
    let raw: RepositoryAdvisoryRaw = serde_json::from_str(&stdout)
        .map_err(|e| format!("Failed to parse advisory response: {e}"))?;

    Ok(raw.into_frontend())
}

/// Load/refresh advisory context for a session by fetching data from GitHub
///
/// Context is stored in shared location: `git-context/{repo_key}-advisory-{ghsa_id}.md`
/// Multiple sessions can reference the same context file.
pub async fn load_advisory_context(
    app: tauri::AppHandle,
    session_id: String,
    ghsa_id: String,
    project_path: String,
) -> Result<LoadedAdvisoryContext, String> {
    log::trace!("Loading advisory {ghsa_id} context for session {session_id}");

    if is_gitlab_project(&project_path) {
        return Err("Security advisories are not available for GitLab projects.".to_string());
    }

    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    // Fetch advisory from GitHub
    let advisory_raw = {
        let gh = resolve_gh_binary(&app);
        let endpoint = format!(
            "/repos/{}/{}/security-advisories/{ghsa_id}",
            repo_id.owner, repo_id.repo
        );
        let output = gh_command(&gh, &project_path)
            .args(["api", &endpoint])
            .output()
            .map_err(|e| format!("Failed to run gh api: {e}"))?;

        if !output.status.success() {
            let stderr = String::from_utf8_lossy(&output.stderr);
            return Err(format!("Failed to fetch advisory: {stderr}"));
        }

        let stdout = String::from_utf8_lossy(&output.stdout);
        serde_json::from_str::<RepositoryAdvisoryRaw>(&stdout)
            .map_err(|e| format!("Failed to parse advisory: {e}"))?
    };

    let advisory = advisory_raw.into_frontend();

    let ctx = AdvisoryContext {
        ghsa_id: advisory.ghsa_id.clone(),
        severity: advisory.severity.clone(),
        summary: advisory.summary.clone(),
        description: advisory.description.clone(),
        cve_id: advisory.cve_id.clone(),
        vulnerabilities: advisory.vulnerabilities.clone(),
        html_url: Some(advisory.html_url.clone()),
    };

    // Write to shared git-context directory
    let contexts_dir = get_github_contexts_dir(&app)?;
    std::fs::create_dir_all(&contexts_dir)
        .map_err(|e| format!("Failed to create git-context directory: {e}"))?;

    let context_file = contexts_dir.join(format!("{repo_key}-advisory-{}.md", ctx.ghsa_id));
    let context_content = format_advisory_context_markdown(&ctx);

    std::fs::write(&context_file, context_content)
        .map_err(|e| format!("Failed to write advisory context file: {e}"))?;

    add_advisory_reference(&app, &repo_key, &ctx.ghsa_id, &session_id)?;

    Ok(LoadedAdvisoryContext {
        ghsa_id: advisory.ghsa_id,
        severity: advisory.severity,
        summary: advisory.summary,
        repo_owner: repo_id.owner,
        repo_name: repo_id.repo,
    })
}

/// List all loaded advisory contexts for a session
pub async fn list_loaded_advisory_contexts(
    app: tauri::AppHandle,
    session_id: String,
    worktree_id: Option<String>,
) -> Result<Vec<LoadedAdvisoryContext>, String> {
    log::trace!("Listing loaded advisory contexts for session {session_id}");

    let mut advisory_keys = get_session_advisory_refs(&app, &session_id)?;

    // Also check worktree_id refs (create_worktree stores refs under worktree_id)
    if let Some(ref wt_id) = worktree_id {
        if let Ok(wt_keys) = get_session_advisory_refs(&app, wt_id) {
            for key in wt_keys {
                if !advisory_keys.contains(&key) {
                    advisory_keys.push(key);
                }
            }
        }
    }

    if advisory_keys.is_empty() {
        return Ok(vec![]);
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let mut contexts = Vec::new();

    for key in advisory_keys {
        if let Some((owner, repo, ghsa_id)) = parse_advisory_context_key(&key) {
            let repo_key = format!("{owner}-{repo}");
            let context_file = contexts_dir.join(format!("{repo_key}-advisory-{ghsa_id}.md"));

            if let Ok(content) = std::fs::read_to_string(&context_file) {
                // Parse from first line: "# Security Advisory GHSA-xxxx: Summary text"
                let summary = content
                    .lines()
                    .next()
                    .and_then(|line| line.strip_prefix("# Security Advisory "))
                    .and_then(|rest| rest.split_once(": "))
                    .map(|(_, title)| title.to_string())
                    .unwrap_or_else(|| format!("Advisory {ghsa_id}"));

                // Parse severity from second content line
                // "**Severity:** critical | **CVE:** CVE-2024-xxxx"
                let severity = content
                    .lines()
                    .nth(2)
                    .and_then(|line| line.split("**Severity:** ").nth(1))
                    .and_then(|s| s.split(" |").next().or(Some(s.trim())))
                    .unwrap_or("unknown")
                    .to_string();

                contexts.push(LoadedAdvisoryContext {
                    ghsa_id,
                    severity,
                    summary,
                    repo_owner: owner,
                    repo_name: repo,
                });
            }
        }
    }

    contexts.sort_by(|a, b| a.ghsa_id.cmp(&b.ghsa_id));
    log::trace!("Found {} loaded advisory contexts", contexts.len());
    Ok(contexts)
}

/// Remove a loaded advisory context for a session
pub async fn remove_advisory_context(
    app: tauri::AppHandle,
    session_id: String,
    ghsa_id: String,
    project_path: String,
) -> Result<(), String> {
    log::trace!("Removing advisory {ghsa_id} context for session {session_id}");

    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    let is_orphaned = remove_advisory_reference(&app, &repo_key, &ghsa_id, &session_id)?;

    if is_orphaned {
        let contexts_dir = get_github_contexts_dir(&app)?;
        let context_file = contexts_dir.join(format!("{repo_key}-advisory-{ghsa_id}.md"));

        if context_file.exists() {
            std::fs::remove_file(&context_file)
                .map_err(|e| format!("Failed to remove advisory context file: {e}"))?;
            log::trace!("Deleted orphaned advisory context file");
        }
    }

    log::trace!("Advisory context removed successfully");
    Ok(())
}

/// Get the content of a loaded advisory context file
pub async fn get_advisory_context_content(
    app: tauri::AppHandle,
    session_id: String,
    ghsa_id: String,
    project_path: String,
    worktree_id: Option<String>,
) -> Result<String, String> {
    let repo_id = get_repo_identifier(&project_path)?;
    let repo_key = repo_id.to_key();

    let refs = get_session_advisory_refs(&app, &session_id)?;
    let worktree_refs = worktree_id
        .as_deref()
        .map(|id| get_session_advisory_refs(&app, id))
        .transpose()?;
    let expected_key = format!("{repo_key}::{ghsa_id}");
    if !advisory_refs_contain_expected_key(&refs, worktree_refs.as_deref(), &expected_key) {
        return Err(format!("Session does not have advisory {ghsa_id} loaded"));
    }

    let contexts_dir = get_github_contexts_dir(&app)?;
    let context_file = contexts_dir.join(format!("{repo_key}-advisory-{ghsa_id}.md"));

    if !context_file.exists() {
        return Err(format!("Advisory context file not found for {ghsa_id}"));
    }

    std::fs::read_to_string(&context_file)
        .map_err(|e| format!("Failed to read advisory context file: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pr_detail_parses_checks_reviewers_and_null_fields() {
        let json = r#"{"number":7,"title":"t","body":null,"state":"OPEN","headRefName":"a","baseRefName":"main","isDraft":false,"createdAt":"2026-01-01T00:00:00Z","author":{"login":"me"},"url":"u","labels":[],"comments":[],"reviews":[],"additions":130,"deletions":36,"reviewDecision":null,"reviewRequests":[{"__typename":"User","login":"bob"},{"__typename":"Team","name":"core"}],"statusCheckRollup":[{"__typename":"CheckRun","name":"Build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://x","workflowName":"CI"},{"__typename":"StatusContext","context":"ci/legacy","state":"PENDING","targetUrl":"https://y"}]}"#;
        let pr: GitHubPullRequestDetail = serde_json::from_str(json).unwrap();
        assert_eq!((pr.additions, pr.deletions), (130, 36));
        assert_eq!(pr.review_decision, "");
        assert_eq!(pr.review_requests[0].login.as_deref(), Some("bob"));
        assert_eq!(pr.review_requests[1].name.as_deref(), Some("core"));
        assert_eq!(
            pr.status_check_rollup[0].conclusion.as_deref(),
            Some("SUCCESS")
        );
        assert_eq!(
            pr.status_check_rollup[1].context.as_deref(),
            Some("ci/legacy")
        );

        let json = r#"{"number":7,"title":"t","state":"OPEN","headRefName":"a","baseRefName":"main","isDraft":false,"createdAt":"x","author":{"login":"me"},"statusCheckRollup":null,"reviewRequests":null}"#;
        let pr: GitHubPullRequestDetail = serde_json::from_str(json).unwrap();
        assert!(pr.status_check_rollup.is_empty() && pr.review_requests.is_empty());
    }

    #[test]
    fn session_context_replaces_worktree_context_by_type() {
        let worktree = vec!["repo-1".to_string(), "repo-2".to_string()];

        assert_eq!(
            preferred_context_refs(vec!["session-3".to_string()], worktree.clone()),
            vec!["session-3"]
        );
        assert_eq!(
            preferred_context_refs(vec!["repo-1".to_string()], worktree.clone()),
            vec!["repo-1"]
        );
        assert_eq!(
            preferred_context_refs(Vec::new(), worktree.clone()),
            worktree
        );
    }

    #[test]
    fn old_copied_worktree_refs_do_not_hide_explicit_session_context() {
        let worktree = vec!["repo-1".to_string(), "repo-2".to_string()];
        assert_eq!(
            preferred_context_refs(
                vec![
                    "repo-1".to_string(),
                    "repo-2".to_string(),
                    "session-3".to_string()
                ],
                worktree.clone(),
            ),
            vec!["session-3"]
        );
        assert_eq!(
            preferred_context_refs(worktree.clone(), worktree.clone()),
            worktree
        );
    }

    fn graphql_review_comment(body: &str) -> RawGraphqlReviewComment {
        RawGraphqlReviewComment {
            author: Some(RawGraphqlAuthor {
                login: "reviewer".to_string(),
            }),
            body: body.to_string(),
            created_at: "2026-05-11T12:00:00Z".to_string(),
            diff_hunk: "@@ -1 +1 @@".to_string(),
            path: "src/main.rs".to_string(),
            start_line: Some(10),
            line: Some(12),
        }
    }

    #[test]
    fn parses_github_labels_response() {
        let labels = parse_github_labels_response(
            r##"[{"name":"bug","color":"d73a4a"},{"name":"help wanted","color":"008672"}]"##,
        )
        .expect("labels");

        assert_eq!(labels.len(), 2);
        assert_eq!(labels[0].name, "bug");
        assert_eq!(labels[1].color, "008672");
    }

    #[test]
    fn issue_list_response_excludes_pull_requests() {
        let response = r#"[
            {"number":1,"title":"Issue","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/issues/1"},
            {"number":2,"title":"Pull request","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/pull/2"}
        ]"#;

        let issues = parse_github_issues_response(response).expect("issues");

        assert_eq!(issues.len(), 1);
        assert_eq!(issues[0].number, 1);
    }

    #[test]
    fn exact_issue_response_rejects_pull_requests() {
        let response = r#"{"number":2,"title":"Pull request","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/pull/2"}"#;

        let error = parse_github_issue_response(response).expect_err("must reject pull request");

        assert_eq!(error, "GitHub item is not an issue");
    }

    #[test]
    fn test_review_comments_preserve_outdated_and_resolved_flags() {
        let comments = review_comments_from_threads(vec![
            ReviewThread {
                is_outdated: false,
                is_resolved: false,
                comments: ReviewThreadCommentConnection {
                    nodes: vec![graphql_review_comment("open")],
                },
            },
            ReviewThread {
                is_outdated: true,
                is_resolved: false,
                comments: ReviewThreadCommentConnection {
                    nodes: vec![graphql_review_comment("outdated")],
                },
            },
            ReviewThread {
                is_outdated: false,
                is_resolved: true,
                comments: ReviewThreadCommentConnection {
                    nodes: vec![graphql_review_comment("resolved")],
                },
            },
        ]);

        assert_eq!(comments.len(), 3);
        assert_eq!(comments[0].body, "open");
        assert!(!comments[0].is_outdated);
        assert!(!comments[0].is_resolved);
        assert_eq!(comments[1].body, "outdated");
        assert!(comments[1].is_outdated);
        assert!(!comments[1].is_resolved);
        assert_eq!(comments[2].body, "resolved");
        assert!(!comments[2].is_outdated);
        assert!(comments[2].is_resolved);
    }

    #[test]
    fn test_review_comment_conversion_preserves_fields() {
        let comment =
            graphql_review_comment("Please update this.").into_github_comment(false, true);

        assert_eq!(comment.author.login, "reviewer");
        assert_eq!(comment.body, "Please update this.");
        assert_eq!(comment.created_at, "2026-05-11T12:00:00Z");
        assert_eq!(comment.diff_hunk, "@@ -1 +1 @@");
        assert_eq!(comment.path, "src/main.rs");
        assert_eq!(comment.start_line, Some(10));
        assert_eq!(comment.line, Some(12));
        assert!(!comment.is_outdated);
        assert!(comment.is_resolved);
    }

    #[test]
    fn test_slugify_issue_title() {
        assert_eq!(
            slugify_issue_title("Fix the login bug"),
            "fix-the-login-bug"
        );
        // Apostrophe becomes space, so "can't" -> "can t" -> "can-t"
        assert_eq!(
            slugify_issue_title("Bug: can't save file"),
            "bug-can-t-save-file"
        );
        assert_eq!(slugify_issue_title("UPPERCASE Title"), "uppercase-title");
        assert_eq!(
            slugify_issue_title("Very long title that should be truncated to five words only"),
            "very-long-title-that-should"
        );
    }

    #[test]
    fn test_slugify_issue_title_non_ascii_does_not_panic() {
        // 15 Japanese chars → 45 bytes after lowercasing; byte 40 lands inside a char.
        // Previously paniced with "byte index 40 is not a char boundary".
        let title = "日本語のタイトルを持つ課題の例";
        let slug = slugify_issue_title(title);
        assert!(!slug.is_empty());
        assert!(slug.len() <= 40);
        assert!(slug.is_char_boundary(slug.len()));
        // Every retained character should still be valid UTF-8 (no partial sequences).
        assert!(std::str::from_utf8(slug.as_bytes()).is_ok());
    }

    #[test]
    fn test_generate_branch_name_from_issue() {
        assert_eq!(
            generate_branch_name_from_issue(123, "Fix the login bug"),
            "issue-123-fix-the-login-bug"
        );
        assert_eq!(
            generate_branch_name_from_issue(42, "Add new feature"),
            "issue-42-add-new-feature"
        );
    }

    #[test]
    fn test_generate_branch_name_from_issue_non_ascii() {
        let branch =
            generate_branch_name_from_issue(629, "日本語のタイトルを持つ課題の例と追加の文字");
        assert!(branch.starts_with("issue-629-"));
        assert!(branch.is_char_boundary(branch.len()));
        // Prefix is ASCII; slug portion must stay within the 40-byte cap.
        let slug = branch.strip_prefix("issue-629-").unwrap();
        assert!(slug.len() <= 40);
    }

    #[test]
    fn test_generate_branch_name_from_pr() {
        assert_eq!(
            generate_branch_name_from_pr(456, "Fix authentication"),
            "pr-456-fix-authentication"
        );
    }

    #[test]
    fn test_parse_context_key() {
        // Standard case: owner-repo-number
        assert_eq!(
            parse_context_key("owner-repo-123"),
            Some(("owner".to_string(), "repo".to_string(), 123))
        );

        // Repo with dash (splits on first dash for owner)
        assert_eq!(
            parse_context_key("owner-my-repo-456"),
            Some(("owner".to_string(), "my-repo".to_string(), 456))
        );

        // Invalid cases
        assert_eq!(parse_context_key("invalid"), None);
        assert_eq!(parse_context_key("repo-abc"), None);
        assert_eq!(parse_context_key("single"), None);
    }

    #[test]
    fn test_generate_branch_name_from_security_alert() {
        assert_eq!(
            generate_branch_name_from_security_alert(42, "lodash", "Prototype Pollution"),
            "security-42-lodash-prototype-pollution"
        );
        assert_eq!(
            generate_branch_name_from_security_alert(
                7,
                "@angular/core",
                "XSS vulnerability in template"
            ),
            "security-7-angular-core-xss-vulnerability-in-template"
        );
    }

    #[test]
    fn test_generate_branch_name_from_advisory() {
        let result = generate_branch_name_from_advisory(
            "GHSA-jg7v-5cqg-jvmf",
            "Prototype Pollution in lodash",
        );
        assert!(result.starts_with("advisory-jg7v-5cqg-jvmf-"));
        assert!(result.contains("prototype"));
    }

    #[test]
    fn test_generate_branch_name_from_advisory_non_ascii() {
        let result = generate_branch_name_from_advisory(
            "GHSA-jg7v-5cqg-jvmf",
            "日本語のセキュリティアドバイザリ概要の非常に長いタイトル例",
        );
        assert!(result.starts_with("advisory-jg7v-5cqg-jvmf-"));
        assert!(result.is_char_boundary(result.len()));
        let slug = result.strip_prefix("advisory-jg7v-5cqg-jvmf-").unwrap();
        assert!(slug.len() <= 40);
        assert!(!slug.ends_with('-'));
    }

    #[test]
    fn test_gh_auth_error_excludes_unknown_github_host() {
        let stderr = "none of the git remotes configured for this repository point to a known GitHub host.\nTo tell gh about a new GitHub host, please use `gh auth login`";

        assert!(is_unsupported_github_repo_error(stderr));
        assert!(!is_gh_cli_auth_error(stderr));
    }

    #[test]
    fn test_gh_auth_error_excludes_missing_remotes() {
        let stderr = "no git remotes found";

        assert!(is_unsupported_github_repo_error(stderr));
        assert!(!is_gh_cli_auth_error(stderr));
    }

    #[test]
    fn test_gh_auth_error_detects_real_auth_prompt() {
        let stderr = "To get started with GitHub CLI, please run: gh auth login";

        assert!(!is_unsupported_github_repo_error(stderr));
        assert!(is_gh_cli_auth_error(stderr));
    }

    #[test]
    fn test_linked_github_repos_keep_same_number_distinct() {
        let remotes = vec![
            GitHubRemote {
                name: "upstream".to_string(),
                url: "https://github.com/coollabsio/jean.git".to_string(),
            },
            GitHubRemote {
                name: "origin".to_string(),
                url: "git@github.com:octocat/jean.git".to_string(),
            },
            GitHubRemote {
                name: "mirror".to_string(),
                url: "https://github.com/octocat/jean".to_string(),
            },
            GitHubRemote {
                name: "gitlab".to_string(),
                url: "https://gitlab.com/octocat/jean.git".to_string(),
            },
        ];
        // get_github_remotes sorts origin first before this helper runs.
        // This test covers dedupe and slug parsing on an unsorted slice, so
        // origin is not forced to the front here.
        let linked = linked_github_repos(&remotes);
        assert_eq!(
            linked,
            vec![
                LinkedGitHubRepo {
                    remote: "upstream".to_string(),
                    repo: "coollabsio/jean".to_string(),
                },
                LinkedGitHubRepo {
                    remote: "origin".to_string(),
                    repo: "octocat/jean".to_string(),
                },
            ]
        );
        assert_eq!(
            github_item_key(Some("coollabsio/jean"), 790),
            "coollabsio/jean#790"
        );
        assert_eq!(
            github_item_key(Some("octocat/jean"), 790),
            "octocat/jean#790"
        );
        assert_ne!(
            github_item_key(Some("coollabsio/jean"), 790),
            github_item_key(Some("octocat/jean"), 790)
        );
        assert_eq!(
            github_repo_slug("https://github.com/octocat/jean.git"),
            Some("octocat/jean".to_string())
        );
        assert_eq!(
            github_repo_slug("git@github.com:octocat/jean.git"),
            Some("octocat/jean".to_string())
        );
        assert_eq!(
            github_repo_slug("https://gitlab.com/octocat/jean.git"),
            None
        );
        assert_eq!(
            context_repo_key("/not/a/repo", Some("coollabsio/jean")).unwrap(),
            "coollabsio-jean"
        );
    }

    #[test]
    fn test_context_link_usage_only_includes_current_repo() {
        let entry = |ids: &[&str]| ContextRef {
            sessions: ids.iter().map(|id| id.to_string()).collect(),
            orphaned_at: None,
        };
        let mut refs = ContextReferences::default();
        refs.issues
            .insert("owner-repo-12".into(), entry(&["s1", "wt1"]));
        refs.issues
            .insert("owner-repo-extra-5".into(), entry(&["s2"]));
        refs.issues.insert("owner-repo-13".into(), entry(&[]));
        refs.prs.insert("owner-repo-7".into(), entry(&["s3"]));
        refs.advisories
            .insert("owner-repo::GHSA-aaaa-bbbb-cccc".into(), entry(&["s4"]));
        refs.linear.insert("Jean-ENG-42".into(), entry(&["s5"]));
        refs.linear.insert("Other-ENG-1".into(), entry(&["s6"]));
        refs.discussions
            .insert("owner-repo-99".into(), entry(&["s7"]));
        refs.discussions
            .insert("other-repo-98".into(), entry(&["s8"]));

        let usage = collect_context_link_usage(&refs, Some("owner-repo"), Some("Jean"));

        assert_eq!(usage.issues.len(), 1);
        assert_eq!(usage.issues[&12], vec!["s1".to_string(), "wt1".to_string()]);
        assert_eq!(usage.prs[&7], vec!["s3".to_string()]);
        assert_eq!(
            usage.advisories["GHSA-aaaa-bbbb-cccc"],
            vec!["s4".to_string()]
        );
        assert_eq!(usage.linear.len(), 1);
        assert_eq!(usage.linear["ENG-42"], vec!["s5".to_string()]);
        assert_eq!(usage.discussions.len(), 1);
        assert_eq!(usage.discussions[&99], vec!["s7".to_string()]);
    }

    #[test]
    fn test_advisory_refs_match_session_or_worktree_ref() {
        let session_refs = vec!["owner-repo::GHSA-session-1111".to_string()];
        let worktree_refs = vec!["owner-repo::GHSA-worktree-2222".to_string()];

        assert!(advisory_refs_contain_expected_key(
            &session_refs,
            Some(&worktree_refs),
            "owner-repo::GHSA-session-1111"
        ));
        assert!(advisory_refs_contain_expected_key(
            &session_refs,
            Some(&worktree_refs),
            "owner-repo::GHSA-worktree-2222"
        ));
        assert!(!advisory_refs_contain_expected_key(
            &session_refs,
            Some(&worktree_refs),
            "owner-repo::GHSA-missing-3333"
        ));
    }

    #[test]
    fn test_parse_advisory_context_key() {
        assert_eq!(
            parse_advisory_context_key("owner-repo::GHSA-jg7v-5cqg-jvmf"),
            Some((
                "owner".to_string(),
                "repo".to_string(),
                "GHSA-jg7v-5cqg-jvmf".to_string()
            ))
        );

        // Invalid cases
        assert_eq!(parse_advisory_context_key("owner-repo-123"), None);
        assert_eq!(parse_advisory_context_key("invalid"), None);
    }
}
