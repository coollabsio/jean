package mcpserver

import (
	"crypto/rand"
	"encoding/json"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/linear"
	"github.com/coollabsio/jean/internal/integrations/plane"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// Project and worktree tools. Rust: the matching run_tool arms.

const defaultLabelColor = "#eab308"

func init() {
	registerTools(map[string]toolFunc{
		"list_projects": func(c *call) (any, error) {
			return dispatch(c.ctx, c.rt, "list_projects", map[string]any{})
		},
		"add_project":   projectPathTool("add_project", false),
		"clone_project": projectPathTool("clone_project", true),
		"init_project":  projectPathTool("init_project", false),
		"list_worktrees": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "list_worktrees", map[string]any{"projectId": id})
		},
		"get_worktree": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "get_worktree", map[string]any{"worktreeId": id})
		},
		"get_project_context": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			return getProjectContext(c.rt, id)
		},
		"list_github_issues": projectStateTool("list_github_issues", "open", func(s string) any { return s }),
		"list_github_prs":    projectStateTool("list_github_prs", "open", func(s string) any { return s }),
		"list_security_issues": projectStateTool("list_dependabot_alerts", "open", func(s string) any {
			if s == "all" {
				return "open,dismissed,fixed,auto_dismissed"
			}
			return s
		}),
		"list_security_advisories": projectStateTool("list_repository_advisories", "all", func(s string) any {
			if s == "all" {
				return nil
			}
			return s
		}),
		"list_linear_issues": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "list_linear_issues", map[string]any{"projectId": id})
		},
		"create_worktree_from_existing_branch": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			branch, err := c.args.requireNonEmptyStr("branchName")
			if err != nil {
				if branch, err = c.args.requireNonEmptyStr("branch_name"); err != nil {
					return nil, err
				}
			}
			return dispatch(c.ctx, c.rt, "create_worktree_from_existing_branch", map[string]any{
				"projectId":      id,
				"branchName":     branch,
				"autoOpenInJean": false,
			})
		},
		"import_worktree": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			path, err := c.args.requireNonEmptyStr("path")
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "import_worktree", map[string]any{"projectId": id, "path": path})
		},
		"rename_worktree": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			name, err := c.args.requireNonEmptyStr("newName")
			if err != nil {
				if name, err = c.args.requireNonEmptyStr("new_name"); err != nil {
					return nil, err
				}
			}
			return dispatch(c.ctx, c.rt, "rename_worktree", map[string]any{"worktreeId": id, "newName": name})
		},
		"remove_project": func(c *call) (any, error) {
			id, err := c.args.requireStr("projectId")
			if err != nil {
				return nil, err
			}
			if _, err := dispatch(c.ctx, c.rt, "remove_project", map[string]any{"projectId": id}); err != nil {
				return nil, err
			}
			return map[string]any{"projectId": id, "removed": true}, nil
		},
		"delete_worktree": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			if _, err := dispatch(c.ctx, c.rt, "delete_worktree", map[string]any{"worktreeId": id}); err != nil {
				return nil, err
			}
			return deletionStartedResult(id, "delete"), nil
		},
		"create_worktree":        createWorktree,
		"update_worktree_labels": updateWorktreeLabels,
	})
}

// projectPathTool is add_project, clone_project and init_project: a path
// (and url) plus an optional parent folder.
func projectPathTool(command string, withURL bool) toolFunc {
	return func(c *call) (any, error) {
		payload := map[string]any{}
		if withURL {
			url, err := c.args.requireNonEmptyStr("url")
			if err != nil {
				return nil, err
			}
			payload["url"] = url
		}
		path, err := c.args.requireNonEmptyStr("path")
		if err != nil {
			return nil, err
		}
		payload["path"] = path
		parentID := c.args.optionalStr("parentId")
		if parentID == "" {
			parentID = c.args.optionalStr("parent_id")
		}
		if parentID != "" {
			payload["parentId"] = parentID
		}
		return dispatch(c.ctx, c.rt, command, payload)
	}
}

// projectStateTool lists a project's GitHub items by state. The server
// resolves the repository path from projectId.
func projectStateTool(command, defaultState string, mapState func(string) any) toolFunc {
	return func(c *call) (any, error) {
		id, err := c.args.requireStr("projectId")
		if err != nil {
			return nil, err
		}
		state := mapState(c.args.strOr("state", defaultState))
		path, err := resolveProjectPath(c.rt, id)
		if err != nil {
			return nil, err
		}
		return dispatch(c.ctx, c.rt, command, map[string]any{"projectPath": path, "state": state})
	}
}

func deletionStartedResult(worktreeID, action string) map[string]any {
	return map[string]any{"worktreeId": worktreeID, "action": action, "started": true}
}

// getProjectContext: Rust get_project_context.
func getProjectContext(rt *core.Runtime, projectID string) (any, error) {
	data, err := loadProjects(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return nil, invalidParams("Unknown projectId: %s", projectID)
	}
	worktrees := data.WorktreesForProject(projectID)
	linked := []any{}
	for _, id := range project.LinkedProjectIDs {
		if p := data.FindProject(id); p != nil {
			linked = append(linked, map[string]any{
				"id":             p.ID,
				"name":           p.Name,
				"path":           p.Path,
				"defaultBranch":  p.DefaultBranch,
				"defaultBackend": p.DefaultBackend,
			})
		}
	}
	active := 0
	for _, w := range worktrees {
		if w.ArchivedAt == nil {
			active++
		}
	}
	enabledMCP := project.EnabledMCPServers
	if enabledMCP == nil {
		enabledMCP = []string{}
	}
	return map[string]any{
		"id":                        project.ID,
		"name":                      project.Name,
		"path":                      project.Path,
		"defaultBranch":             project.DefaultBranch,
		"defaultBackend":            project.DefaultBackend,
		"defaultProvider":           project.DefaultProvider,
		"enabledMcpServers":         enabledMCP,
		"customSystemPromptPresent": project.CustomSystemPrompt != nil && strings.TrimSpace(*project.CustomSystemPrompt) != "",
		"worktreesDir":              project.WorktreesDir,
		"linkedProjects":            linked,
		"counts": map[string]any{
			"worktrees":       len(worktrees),
			"activeWorktrees": active,
		},
	}, nil
}

// valueOr is detail.get(key).cloned().unwrap_or(def): a present key keeps
// its value, even null.
func valueOr(detail any, key string, def any) any {
	m, _ := detail.(map[string]any)
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

func createWorktree(c *call) (any, error) {
	projectID, err := c.args.requireStr("projectId")
	if err != nil {
		return nil, err
	}
	action, hasAction := c.args.str("action")
	if hasAction && action != "start_autoinvestigating" {
		return nil, invalidParams("Unsupported create_worktree action: %s", action)
	}
	autoinvestigate := hasAction && action == "start_autoinvestigating"

	issueNumber, hasIssue := c.args.u64("issueNumber")
	prNumber, hasPR := c.args.u64("prNumber")
	linearID := firstTrimmed(c.args, "linearIssueIdentifier", "linear_issue_identifier")
	ghsaID := firstTrimmed(c.args, "ghsaId", "ghsa_id")
	planeID := firstTrimmed(c.args, "planeWorkItemIdentifier", "plane_work_item_identifier")
	if err := validateCreateWorktreeInputs(hasIssue, hasPR, linearID != "", ghsaID != "", autoinvestigate); err != nil {
		return nil, err
	}
	if err := validatePlaneCreateWorktreeInput(planeID != "", hasIssue || hasPR || linearID != "" || ghsaID != "", autoinvestigate); err != nil {
		return nil, err
	}

	payload := map[string]any{"projectId": projectID}
	if base, ok := c.args.str("baseBranch"); ok {
		payload["baseBranch"] = base
	}
	customName, hasCustomName := c.args.str("customName")
	if hasCustomName {
		resolved, err := resolveNonConflictingWorktreeName(c.rt, projectID, customName)
		if err != nil {
			return nil, err
		}
		payload["customName"] = resolved
	}
	// Jean MCP must never auto-open/switch the Jean UI. Opening the worktree
	// makes the normal UI path create its default session in addition to the
	// autoinvestigation session, so MCP-created worktrees stay background-only.
	payload["autoOpenInJean"] = false
	// useResolvedName sets customName when the generated branch name is taken.
	useResolvedName := func(branch string) error {
		if hasCustomName {
			return nil
		}
		resolved, err := resolveNonConflictingWorktreeName(c.rt, projectID, branch)
		if err != nil {
			return err
		}
		if resolved != branch {
			payload["customName"] = resolved
		}
		return nil
	}

	projectPath := ""
	if hasIssue || hasPR || ghsaID != "" {
		if projectPath, err = resolveProjectPath(c.rt, projectID); err != nil {
			return nil, err
		}
	}
	if hasIssue {
		detail, err := dispatch(c.ctx, c.rt, "get_github_issue", map[string]any{"projectPath": projectPath, "issueNumber": issueNumber})
		if err != nil {
			return nil, err
		}
		title, _ := field(detail, "title").(string)
		if err := useResolvedName(github.BranchNameFromIssue(uint32(issueNumber), title)); err != nil {
			return nil, err
		}
		payload["issueContext"] = map[string]any{
			"number":   valueOr(detail, "number", issueNumber),
			"title":    valueOr(detail, "title", nil),
			"body":     valueOr(detail, "body", nil),
			"comments": valueOr(detail, "comments", []any{}),
		}
	}
	if hasPR {
		detail, err := dispatch(c.ctx, c.rt, "get_github_pr", map[string]any{"projectPath": projectPath, "prNumber": prNumber})
		if err != nil {
			return nil, err
		}
		payload["prContext"] = map[string]any{
			"number":      valueOr(detail, "number", prNumber),
			"title":       valueOr(detail, "title", nil),
			"body":        valueOr(detail, "body", nil),
			"headRefName": valueOr(detail, "headRefName", nil),
			"baseRefName": valueOr(detail, "baseRefName", nil),
			"comments":    valueOr(detail, "comments", []any{}),
			"reviews":     valueOr(detail, "reviews", []any{}),
			"diff":        nil,
		}
	}
	if linearID != "" {
		number, ok := parseLinearIssueNumber(linearID)
		if !ok {
			return nil, invalidParams("Invalid Linear issue identifier: %s", linearID)
		}
		resolved, err := dispatch(c.ctx, c.rt, "get_linear_issue_by_number", map[string]any{"projectId": projectID, "issueNumber": number})
		if err != nil {
			return nil, err
		}
		// get_linear_issue_by_number returns null when the issue is missing.
		if resolved == nil {
			return nil, internalErr("Linear issue %s not found", linearID)
		}
		// A bare number lookup can resolve to another team's issue (ABC-215
		// resolving to PLA-215). Check the identifier matches.
		resolvedID, _ := field(resolved, "identifier").(string)
		if !asciiEqualFold(resolvedID, linearID) {
			return nil, invalidParams("Linear issue %s not found (resolved to %s)", linearID, resolvedID)
		}
		issueID, ok := field(resolved, "id").(string)
		if !ok {
			return nil, internalErr("Linear issue missing id")
		}
		detail, err := dispatch(c.ctx, c.rt, "get_linear_issue", map[string]any{"projectId": projectID, "issueId": issueID})
		if err != nil {
			return nil, err
		}
		title, _ := field(detail, "title").(string)
		if err := useResolvedName(linear.GenerateBranchName(resolvedID, title)); err != nil {
			return nil, err
		}
		payload["linearContext"] = map[string]any{
			"id":          valueOr(detail, "id", nil),
			"identifier":  valueOr(detail, "identifier", resolvedID),
			"title":       valueOr(detail, "title", nil),
			"description": valueOr(detail, "description", nil),
			"comments":    valueOr(detail, "comments", []any{}),
		}
	}
	if planeID != "" {
		detail, err := dispatch(c.ctx, c.rt, "get_plane_work_item", map[string]any{"projectId": projectID, "identifier": planeID})
		if err != nil {
			return nil, err
		}
		resolvedID, ok := field(detail, "identifier").(string)
		if !ok {
			resolvedID = planeID
		}
		title, _ := field(detail, "title").(string)
		if err := useResolvedName(plane.GenerateBranchName(resolvedID, title)); err != nil {
			return nil, err
		}
		payload["planeContext"] = detail
	}
	if ghsaID != "" {
		detail, err := dispatch(c.ctx, c.rt, "get_repository_advisory", map[string]any{"projectPath": projectPath, "ghsaId": ghsaID})
		if err != nil {
			return nil, err
		}
		summary, _ := field(detail, "summary").(string)
		if err := useResolvedName(github.BranchNameFromAdvisory(ghsaID, summary)); err != nil {
			return nil, err
		}
		payload["advisoryContext"] = map[string]any{
			"ghsaId":          valueOr(detail, "ghsaId", ghsaID),
			"severity":        valueOr(detail, "severity", "unknown"),
			"summary":         valueOr(detail, "summary", nil),
			"description":     valueOr(detail, "description", ""),
			"cveId":           valueOr(detail, "cveId", nil),
			"vulnerabilities": valueOr(detail, "vulnerabilities", []any{}),
			"htmlUrl":         valueOr(detail, "htmlUrl", nil),
		}
	}

	worktree, err := dispatch(c.ctx, c.rt, "create_worktree", payload)
	if err != nil {
		return nil, err
	}
	if !autoinvestigate {
		return worktree, nil
	}
	kind := InvestigationPR
	switch {
	case hasIssue:
		kind = InvestigationIssue
	case linearID != "":
		kind = InvestigationLinear
	case ghsaID != "":
		kind = InvestigationAdvisory
	}
	return startAutoinvestigating(c, worktree, kind)
}

// firstTrimmed is args.get(a).or_else(|| args.get(b)).as_str() trimmed,
// "" when blank. A present non-string first key hides the second, as in
// Rust.
func firstTrimmed(a args, key, alt string) string {
	v, ok := a[key]
	if !ok {
		v = a[alt]
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// validateCreateWorktreeInputs checks the mutually exclusive context inputs
// of create_worktree: GitHub issueNumber/prNumber, Linear
// linearIssueIdentifier and advisory ghsaId; start_autoinvestigating needs
// one of them.
func validateCreateWorktreeInputs(hasIssue, hasPR, hasLinear, hasAdvisory, autoinvestigate bool) error {
	if hasIssue && hasPR {
		return invalidParams("Pass either issueNumber or prNumber, not both")
	}
	if hasLinear && (hasIssue || hasPR) {
		return invalidParams("Pass a GitHub issueNumber/prNumber or a linearIssueIdentifier, not both")
	}
	if hasAdvisory && (hasIssue || hasPR || hasLinear) {
		return invalidParams("Pass a GitHub issueNumber/prNumber, linearIssueIdentifier, or ghsaId, not both")
	}
	if autoinvestigate && !hasIssue && !hasPR && !hasLinear && !hasAdvisory {
		return invalidParams("action=start_autoinvestigating requires issueNumber, prNumber, linearIssueIdentifier, or ghsaId")
	}
	return nil
}

// validatePlaneCreateWorktreeInput: planeWorkItemIdentifier excludes the
// other context inputs, and Plane has no investigation prompt.
func validatePlaneCreateWorktreeInput(hasPlane, hasOtherContext, autoinvestigate bool) error {
	if !hasPlane {
		return nil
	}
	if hasOtherContext {
		return invalidParams("Pass planeWorkItemIdentifier alone, not with issueNumber, prNumber, linearIssueIdentifier, or ghsaId")
	}
	if autoinvestigate {
		return invalidParams("action=start_autoinvestigating is not supported for Plane work items")
	}
	return nil
}

// parseLinearIssueNumber reads the number of a Linear identifier ("PLA-215"
// is 215). The caller checks the resolved issue's identifier.
func parseLinearIssueNumber(identifier string) (int64, bool) {
	t := strings.TrimSpace(identifier)
	digits := strings.TrimSpace(t[strings.LastIndex(t, "-")+1:])
	if digits == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil && n > 0
}

// resolveNonConflictingWorktreeName adds a random suffix to requested when
// its folder, worktree name or branch already exists. Rust:
// resolve_non_conflicting_worktree_name.
func resolveNonConflictingWorktreeName(rt *core.Runtime, projectID, requested string) (string, error) {
	data, err := loadProjects(rt)
	if err != nil {
		return "", err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return "", invalidParams("Unknown projectId: %s", projectID)
	}
	custom := ""
	if project.WorktreesDir != nil {
		custom = *project.WorktreesDir
	}
	dir, err := projects.ProjectWorktreesDir(project.Name, custom)
	if err != nil {
		return "", err
	}
	_, statErr := os.Stat(filepath.Join(dir, projects.SanitizeFolderName(requested)))
	pathExists := statErr == nil
	nameExists := data.WorktreeNameExists(projectID, requested)
	branchExists := gitBranchExists(project.Path, requested)
	if !pathExists && !nameExists && !branchExists {
		return requested, nil
	}
	resolved := uniqueSuffixName(requested, project.Path, projectID, data)
	log.Printf("Jean MCP resolved worktree name conflict: requested=%s, resolved=%s, path_exists=%t, name_exists=%t, branch_exists=%t",
		requested, resolved, pathExists, nameExists, branchExists)
	return resolved, nil
}

// gitBranchExists: Rust projects::git::branch_exists.
func gitBranchExists(repoPath, branch string) bool {
	return platform.WSLAwareCommand("git", repoPath, "rev-parse", "--verify", "refs/heads/"+branch).Run() == nil
}

// uniqueSuffixName: Rust projects::generate_unique_suffix_name.
func uniqueSuffixName(name, projectPath, projectID string, data *projects.ProjectsData) string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for {
		suffix := make([]byte, 4)
		for i := range suffix {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
			if err != nil {
				panic(err)
			}
			suffix[i] = charset[n.Int64()]
		}
		candidate := name + "-" + string(suffix)
		if !data.WorktreeNameExists(projectID, candidate) && !gitBranchExists(projectPath, candidate) {
			return candidate
		}
	}
}

func updateWorktreeLabels(c *call) (any, error) {
	worktreeID, err := c.args.requireStr("worktreeId")
	if err != nil {
		return nil, err
	}
	action, err := c.args.requireStr("action")
	if err != nil {
		return nil, err
	}
	worktree, err := dispatch(c.ctx, c.rt, "get_worktree", map[string]any{"worktreeId": worktreeID})
	if err != nil {
		return nil, err
	}
	var current []projects.LabelData
	if raw, ok := field(worktree, "labels").([]any); ok {
		encoded, _ := json.Marshal(raw)
		if err := json.Unmarshal(encoded, &current); err != nil {
			return nil, internalErr("parse current worktree labels: %s", err.Error())
		}
	}

	var next []projects.LabelData
	switch action {
	case "add":
		label, err := parseLabelArg(c.args)
		if err != nil {
			return nil, err
		}
		next = addOrUpdateLabel(current, label)
	case "remove":
		label, err := parseLabelArg(c.args)
		if err != nil {
			return nil, err
		}
		next = removeLabelByName(current, label.Name)
	case "set":
		if next, err = parseLabelsArg(c.args); err != nil {
			return nil, err
		}
	case "clear":
		next = []projects.LabelData{}
	default:
		return nil, invalidParams("Unsupported update_worktree_labels action: %s", action)
	}
	if next == nil {
		next = []projects.LabelData{}
	}
	if _, err := dispatch(c.ctx, c.rt, "update_worktree_labels", map[string]any{"worktreeId": worktreeID, "labels": next}); err != nil {
		return nil, err
	}
	return dispatch(c.ctx, c.rt, "get_worktree", map[string]any{"worktreeId": worktreeID})
}

func parseLabelArg(a args) (projects.LabelData, error) {
	raw, ok := a["label"]
	if !ok {
		return projects.LabelData{}, invalidParams("missing 'label'")
	}
	label := args{}
	if m, ok := raw.(map[string]any); ok {
		label = m
	}
	name, _ := label.str("name")
	name = strings.TrimSpace(name)
	if name == "" {
		return projects.LabelData{}, invalidParams("label.name must be a non-empty string")
	}
	color := strings.TrimSpace(label.strOr("color", defaultLabelColor))
	if err := validateLabelColor(color, "label.color"); err != nil {
		return projects.LabelData{}, err
	}
	pinned, _ := label.boolean("pinned")
	return projects.LabelData{Name: name, Color: color, Pinned: pinned}, nil
}

func parseLabelsArg(a args) ([]projects.LabelData, error) {
	raw, ok := a["labels"]
	if !ok {
		return nil, invalidParams("missing 'labels'")
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, invalidParams("'labels' must be an array")
	}
	parsed := make([]projects.LabelData, 0, len(list))
	for i, item := range list {
		label := args{}
		if m, ok := item.(map[string]any); ok {
			label = m
		}
		name, _ := label.str("name")
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, invalidParams("labels[%d].name must be a non-empty string", i)
		}
		color, ok := label.str("color")
		if !ok {
			return nil, invalidParams("missing labels[%d].color", i)
		}
		color = strings.TrimSpace(color)
		if err := validateLabelColor(color, "labels["+strconv.Itoa(i)+"].color"); err != nil {
			return nil, err
		}
		pinned, _ := label.boolean("pinned")
		parsed = append(parsed, projects.LabelData{Name: name, Color: color, Pinned: pinned})
	}
	return projects.DedupeLabelsByName(parsed), nil
}

// addOrUpdateLabel recolors a label with the same name (any case), else
// appends it.
func addOrUpdateLabel(labels []projects.LabelData, label projects.LabelData) []projects.LabelData {
	for i := range labels {
		if asciiEqualFold(labels[i].Name, label.Name) {
			labels[i].Color = label.Color
			return labels
		}
	}
	return append(labels, label)
}

func removeLabelByName(labels []projects.LabelData, name string) []projects.LabelData {
	out := []projects.LabelData{}
	for _, l := range labels {
		if !asciiEqualFold(l.Name, name) {
			out = append(out, l)
		}
	}
	return out
}

// validateLabelColor accepts #rgb and #rrggbb.
func validateLabelColor(color, fieldName string) error {
	hex, ok := strings.CutPrefix(color, "#")
	if ok && (len(hex) == 3 || len(hex) == 6) && strings.Trim(hex, "0123456789abcdefABCDEF") == "" {
		return nil
	}
	return invalidParams("%s must be a hex color like #eab308", fieldName)
}

// asciiEqualFold is Rust's eq_ignore_ascii_case.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
