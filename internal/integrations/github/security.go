package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// Dependabot alerts and repository security advisories, both read through
// `gh api` (REST). Other forges have neither: lists are empty, single reads fail.

type dependabotAlertRaw struct {
	Number     uint32 `json:"number"`
	State      string `json:"state"`
	Dependency struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		ManifestPath string `json:"manifest_path"`
	} `json:"dependency"`
	SecurityAdvisory struct {
		GhsaID      string  `json:"ghsa_id"`
		CveID       *string `json:"cve_id"`
		Summary     string  `json:"summary"`
		Description string  `json:"description"`
		Severity    string  `json:"severity"`
	} `json:"security_advisory"`
	CreatedAt string `json:"created_at"`
	HTMLURL   string `json:"html_url"`
}

func (a dependabotAlertRaw) frontend() DependabotAlert {
	return DependabotAlert{
		Number: a.Number, State: a.State, PackageName: a.Dependency.Package.Name,
		PackageEcosystem: a.Dependency.Package.Ecosystem, ManifestPath: a.Dependency.ManifestPath,
		GhsaID: a.SecurityAdvisory.GhsaID, CveID: a.SecurityAdvisory.CveID, Severity: a.SecurityAdvisory.Severity,
		Summary: a.SecurityAdvisory.Summary, Description: a.SecurityAdvisory.Description,
		CreatedAt: a.CreatedAt, HTMLURL: a.HTMLURL,
	}
}

type repositoryAdvisoryRaw struct {
	GhsaID      string  `json:"ghsa_id"`
	CveID       *string `json:"cve_id"`
	Summary     string  `json:"summary"`
	Description *string `json:"description"`
	Severity    *string `json:"severity"`
	State       string  `json:"state"`
	Author      *struct {
		Login string `json:"login"`
	} `json:"author"`
	CreatedAt       string  `json:"created_at"`
	PublishedAt     *string `json:"published_at"`
	HTMLURL         string  `json:"html_url"`
	Vulnerabilities []struct {
		Package *struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		VulnerableVersionRange *string `json:"vulnerable_version_range"`
		PatchedVersions        *string `json:"patched_versions"`
	} `json:"vulnerabilities"`
}

func (a repositoryAdvisoryRaw) frontend() RepositoryAdvisory {
	vulns := []AdvisoryVulnerability{}
	for _, v := range a.Vulnerabilities {
		if v.Package != nil {
			vulns = append(vulns, AdvisoryVulnerability{
				PackageName: v.Package.Name, PackageEcosystem: v.Package.Ecosystem,
				VulnerableVersionRange: v.VulnerableVersionRange, PatchedVersions: v.PatchedVersions,
			})
		}
	}
	adv := RepositoryAdvisory{
		GhsaID: a.GhsaID, CveID: a.CveID, Summary: a.Summary, Severity: "unknown", State: a.State,
		CreatedAt: a.CreatedAt, PublishedAt: a.PublishedAt, HTMLURL: a.HTMLURL, Vulnerabilities: vulns,
	}
	if a.Description != nil {
		adv.Description = *a.Description
	}
	if a.Severity != nil {
		adv.Severity = *a.Severity
	}
	if a.Author != nil {
		adv.AuthorLogin = &a.Author.Login
	}
	return adv
}

// ghAPI runs `gh api <endpoint>` in projectPath.
func ghAPI(rt *core.Runtime, projectPath, endpoint string) (procOutput, error) {
	return runGh(rt, projectPath, "gh api", "api", endpoint)
}

// BranchNameFromSecurityAlert: alert 42 on lodash "Prototype Pollution" ->
// "security-42-lodash-prototype-pollution".
func BranchNameFromSecurityAlert(number uint32, packageName, summary string) string {
	pkg := strings.ReplaceAll(strings.ReplaceAll(packageName, "/", "-"), "@", "")
	if len(pkg) > 20 {
		runes := []rune(pkg)
		if len(runes) > 20 {
			runes = runes[:20]
		}
		pkg = string(runes)
	}
	return fmt.Sprintf("security-%d-%s-%s", number, pkg, SlugifyIssueTitle(summary))
}

// FormatSecurityContextMarkdown renders a security alert context file.
func FormatSecurityContextMarkdown(ctx SecurityAlertContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Dependabot Alert #%d: %s\n\n", ctx.Number, ctx.Summary)
	fmt.Fprintf(&b, "**Severity:** %s | **Package:** %s (%s) | **Manifest:** %s\n\n", ctx.Severity, ctx.PackageName, ctx.PackageEcosystem, ctx.ManifestPath)
	b.WriteString("**GHSA:** " + ctx.GhsaID)
	if ctx.CveID != nil {
		b.WriteString(" | **CVE:** " + *ctx.CveID)
	}
	b.WriteString("\n\n---\n\n## Description\n\n")
	b.WriteString(ctx.Description)
	b.WriteString("\n\n---\n\n*Fix this security vulnerability.*\n")
	return b.String()
}

// BranchNameFromAdvisory: "GHSA-jg7v-5cqg-jvmf" "Prototype Pollution" ->
// "advisory-jg7v-5cqg-jvmf-prototype-pollution".
func BranchNameFromAdvisory(ghsaID, summary string) string {
	mapped := strings.Map(func(r rune) rune {
		if isAlphanumeric(r) {
			return r
		}
		return '-'
	}, strings.ToLower(summary))
	var words []string
	for _, w := range strings.Split(mapped, "-") {
		if w != "" {
			words = append(words, w)
		}
	}
	slug := strings.TrimRight(floorCharBoundary(strings.Join(words, "-"), 40), "-")
	return fmt.Sprintf("advisory-%s-%s", strings.TrimPrefix(ghsaID, "GHSA-"), slug)
}

// FormatAdvisoryContextMarkdown renders an advisory context file.
func FormatAdvisoryContextMarkdown(ctx AdvisoryContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Security Advisory %s: %s\n\n", ctx.GhsaID, ctx.Summary)
	b.WriteString("**Severity:** " + ctx.Severity)
	if ctx.CveID != nil {
		b.WriteString(" | **CVE:** " + *ctx.CveID)
	}
	b.WriteString("\n\n")
	if len(ctx.Vulnerabilities) > 0 {
		b.WriteString("## Affected Packages\n\n")
		for _, v := range ctx.Vulnerabilities {
			fmt.Fprintf(&b, "- **%s** (%s)", v.PackageName, v.PackageEcosystem)
			if v.VulnerableVersionRange != nil {
				b.WriteString(" — vulnerable: " + *v.VulnerableVersionRange)
			}
			if v.PatchedVersions != nil {
				b.WriteString(", patched: " + *v.PatchedVersions)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("---\n\n## Description\n\n")
	b.WriteString(ctx.Description)
	b.WriteString("\n\n---\n\n")
	if len(ctx.Comments) > 0 {
		b.WriteString("## Comments\n\n")
		writeComments(&b, ctx.Comments)
	}
	b.WriteString("*Fix this security advisory.*\n")
	return b.String()
}

// =============================================================================
// Dependabot alerts
// =============================================================================

// ListDependabotAlerts lists Dependabot alerts. state is "open"
// (default), "dismissed", "fixed", or "auto_dismissed". A repository without
// Dependabot returns an empty list.
func ListDependabotAlerts(rt *core.Runtime, projectPath string, state *string) ([]DependabotAlert, error) {
	if ForgeFor(projectPath) != nil {
		return []DependabotAlert{}, nil
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return nil, err
	}
	stateArg := "open"
	if state != nil {
		stateArg = *state
	}
	out, err := ghAPI(rt, projectPath, fmt.Sprintf("/repos/%s/%s/dependabot/alerts?state=%s&per_page=100", id.Owner, id.Repo, stateArg))
	if err != nil {
		return nil, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return nil, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "not a git repository"):
			return nil, errors.New("Not a git repository")
		case strings.Contains(out.stderr, "404") || strings.Contains(out.stderr, "Dependabot alerts are not available"):
			return []DependabotAlert{}, nil
		case strings.Contains(out.stderr, "403"):
			return nil, errors.New("Insufficient permissions to access Dependabot alerts.")
		}
		return nil, fmt.Errorf("gh api failed: %s", out.stderr)
	}
	var raw []dependabotAlertRaw
	if err := json.Unmarshal([]byte(out.stdout), &raw); err != nil {
		return nil, fmt.Errorf("Failed to parse Dependabot alerts response: %v", err)
	}
	alerts := make([]DependabotAlert, 0, len(raw))
	for _, a := range raw {
		alerts = append(alerts, a.frontend())
	}
	return alerts, nil
}

// GetDependabotAlert returns one Dependabot alert.
func GetDependabotAlert(rt *core.Runtime, projectPath string, number uint32) (DependabotAlert, error) {
	if f := ForgeFor(projectPath); f != nil {
		return DependabotAlert{}, errors.New(unavailableOn(f, "Security alerts"))
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return DependabotAlert{}, err
	}
	out, err := ghAPI(rt, projectPath, fmt.Sprintf("/repos/%s/%s/dependabot/alerts/%d", id.Owner, id.Repo, number))
	if err != nil {
		return DependabotAlert{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return DependabotAlert{}, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "404"):
			return DependabotAlert{}, fmt.Errorf("Dependabot alert #%d not found", number)
		}
		return DependabotAlert{}, fmt.Errorf("gh api failed: %s", out.stderr)
	}
	var raw dependabotAlertRaw
	if err := json.Unmarshal([]byte(out.stdout), &raw); err != nil {
		return DependabotAlert{}, fmt.Errorf("Failed to parse Dependabot alert response: %v", err)
	}
	return raw.frontend(), nil
}

// LoadSecurityAlertContext fetches a Dependabot alert and saves it as a
// context of sessionID.
func LoadSecurityAlertContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) (LoadedSecurityAlertContext, error) {
	if f := ForgeFor(projectPath); f != nil {
		return LoadedSecurityAlertContext{}, errors.New(unavailableOn(f, "Security alerts"))
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return LoadedSecurityAlertContext{}, err
	}
	out, err := ghAPI(rt, projectPath, fmt.Sprintf("/repos/%s/%s/dependabot/alerts/%d", id.Owner, id.Repo, number))
	if err != nil {
		return LoadedSecurityAlertContext{}, err
	}
	if !out.ok {
		return LoadedSecurityAlertContext{}, fmt.Errorf("Failed to fetch Dependabot alert: %s", out.stderr)
	}
	var raw dependabotAlertRaw
	if err := json.Unmarshal([]byte(out.stdout), &raw); err != nil {
		return LoadedSecurityAlertContext{}, fmt.Errorf("Failed to parse Dependabot alert: %v", err)
	}
	alert := raw.frontend()
	ctx := SecurityAlertContext{
		Number: alert.Number, PackageName: alert.PackageName, PackageEcosystem: alert.PackageEcosystem,
		Severity: alert.Severity, Summary: alert.Summary, Description: alert.Description, GhsaID: alert.GhsaID,
		CveID: alert.CveID, ManifestPath: alert.ManifestPath, HTMLURL: &alert.HTMLURL,
	}
	repoKey := id.Key()
	if err := writeContextFile(rt, securityFileName(repoKey, number), FormatSecurityContextMarkdown(ctx), "security"); err != nil {
		return LoadedSecurityAlertContext{}, err
	}
	if err := AddReference(rt, RefSecurity, NumberedKey(repoKey, number), sessionID); err != nil {
		return LoadedSecurityAlertContext{}, err
	}
	return LoadedSecurityAlertContext{
		Number: alert.Number, PackageName: alert.PackageName, Severity: alert.Severity, Summary: alert.Summary,
		RepoOwner: id.Owner, RepoName: id.Repo,
	}, nil
}

// fieldBetween returns the text after the first marker, up to the next end.
func fieldBetween(line, marker, end string) (string, bool) {
	parts := strings.Split(line, marker)
	if len(parts) < 2 {
		return "", false
	}
	value, _, _ := strings.Cut(parts[1], end)
	return value, true
}

// thirdLine returns the third line of content.
func thirdLine(content string) (string, bool) {
	lines := splitLines(content)
	if len(lines) < 3 {
		return "", false
	}
	return lines[2], true
}

// orUnknown returns value, or "unknown" when ok is false.
func orUnknown(value string, ok bool) string {
	if !ok {
		return "unknown"
	}
	return value
}

// ListLoadedSecurityContexts lists the security alert contexts of a session
// and its worktree, by number.
func ListLoadedSecurityContexts(rt *core.Runtime, sessionID string, worktreeID *string) ([]LoadedSecurityAlertContext, error) {
	keys, err := sessionPlusWorktreeRefs(rt, RefSecurity, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contexts := []LoadedSecurityAlertContext{}
	for _, key := range keys {
		owner, repo, number, ok := parseContextKey(key)
		if !ok {
			continue
		}
		raw, err := os.ReadFile(contextFile(rt, securityFileName(owner+"-"+repo, number)))
		if err != nil {
			continue
		}
		content := string(raw)
		summary, ok := titleFromFirstLine(content, "# Dependabot Alert #")
		if !ok {
			summary = fmt.Sprintf("Alert #%d", number)
		}
		severity, pkg := "unknown", "unknown"
		if line, ok := thirdLine(content); ok {
			severity = orUnknown(fieldBetween(line, "**Severity:** ", " |"))
			pkg = orUnknown(fieldBetween(line, "**Package:** ", " ("))
		}
		contexts = append(contexts, LoadedSecurityAlertContext{
			Number: number, PackageName: pkg, Severity: severity, Summary: summary, RepoOwner: owner, RepoName: repo,
		})
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].Number < contexts[j].Number })
	return contexts, nil
}

// sessionPlusWorktreeRefs is the session's refs plus the worktree's; an
// unreadable worktree lookup is ignored (create_worktree stores refs under
// the worktree ID).
func sessionPlusWorktreeRefs(rt *core.Runtime, kind RefKind, sessionID string, worktreeID *string) ([]string, error) {
	keys, err := SessionRefs(rt, kind, sessionID)
	if err != nil {
		return nil, err
	}
	if worktreeID != nil {
		if more, err := SessionRefs(rt, kind, *worktreeID); err == nil {
			for _, key := range more {
				if !slices.Contains(keys, key) {
					keys = append(keys, key)
				}
			}
		}
	}
	return keys, nil
}

// RemoveSecurityContext drops a session's security alert context, deleting
// the file when no session uses it any more.
func RemoveSecurityContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) error {
	return removeNumberedContext(rt, RefSecurity, sessionID, number, projectPath, securityFileName, "security")
}

// SecurityContextContent returns a security alert context file the session loaded.
func SecurityContextContent(rt *core.Runtime, sessionID string, number uint32, projectPath string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	keys, err := SessionRefs(rt, RefSecurity, sessionID)
	if err != nil {
		return "", err
	}
	return readLoadedContext(rt, keys, NumberedKey(id.Key(), number), securityFileName(id.Key(), number),
		fmt.Sprintf("Session does not have security alert #%d loaded", number),
		fmt.Sprintf("Security context file not found for alert #%d", number), "security")
}

// =============================================================================
// Repository advisories
// =============================================================================

// ListRepositoryAdvisories lists repository security advisories. state is
// "draft", "published", "triage", "closed", or nil for all.
func ListRepositoryAdvisories(rt *core.Runtime, projectPath string, state *string) ([]RepositoryAdvisory, error) {
	if ForgeFor(projectPath) != nil {
		return []RepositoryAdvisory{}, nil
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("/repos/%s/%s/security-advisories?per_page=100", id.Owner, id.Repo)
	if state != nil {
		endpoint += "&state=" + *state
	}
	out, err := ghAPI(rt, projectPath, endpoint)
	if err != nil {
		return nil, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return nil, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "not a git repository"):
			return nil, errors.New("Not a git repository")
		case strings.Contains(out.stderr, "404"):
			return []RepositoryAdvisory{}, nil
		case strings.Contains(out.stderr, "403"):
			return nil, errors.New("Insufficient permissions to access security advisories.")
		}
		return nil, fmt.Errorf("gh api failed: %s", out.stderr)
	}
	var raw []repositoryAdvisoryRaw
	if err := json.Unmarshal([]byte(out.stdout), &raw); err != nil {
		return nil, fmt.Errorf("Failed to parse advisories response: %v", err)
	}
	advisories := make([]RepositoryAdvisory, 0, len(raw))
	for _, a := range raw {
		advisories = append(advisories, a.frontend())
	}
	return advisories, nil
}

// GetRepositoryAdvisory returns one repository security advisory.
func GetRepositoryAdvisory(rt *core.Runtime, projectPath, ghsaID string) (RepositoryAdvisory, error) {
	if f := ForgeFor(projectPath); f != nil {
		return RepositoryAdvisory{}, errors.New(unavailableOn(f, "Security advisories"))
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return RepositoryAdvisory{}, err
	}
	out, err := ghAPI(rt, projectPath, fmt.Sprintf("/repos/%s/%s/security-advisories/%s", id.Owner, id.Repo, ghsaID))
	if err != nil {
		return RepositoryAdvisory{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return RepositoryAdvisory{}, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "404"):
			return RepositoryAdvisory{}, fmt.Errorf("Advisory %s not found", ghsaID)
		}
		return RepositoryAdvisory{}, fmt.Errorf("gh api failed: %s", out.stderr)
	}
	var raw repositoryAdvisoryRaw
	if err := json.Unmarshal([]byte(out.stdout), &raw); err != nil {
		return RepositoryAdvisory{}, fmt.Errorf("Failed to parse advisory response: %v", err)
	}
	adv := raw.frontend()
	adv.Comments = advisoryComments(rt, projectPath, id, ghsaID)
	return adv, nil
}

// advisoryComments returns the comments of an advisory, oldest first. GitHub
// shows them only to collaborators, so a failed read gives no comments, not an
// error: the advisory itself stays readable.
func advisoryComments(rt *core.Runtime, projectPath string, id RepoIdentifier, ghsaID string) []Comment {
	out, err := ghAPI(rt, projectPath, fmt.Sprintf("/repos/%s/%s/security-advisories/%s/comments?per_page=100", id.Owner, id.Repo, ghsaID))
	if err != nil || !out.ok {
		return nil
	}
	var raw []struct {
		Body string `json:"body"`
		User *struct {
			Login string `json:"login"`
		} `json:"user"`
		CreatedAt string `json:"created_at"`
	}
	if json.Unmarshal([]byte(out.stdout), &raw) != nil {
		return nil
	}
	comments := make([]Comment, 0, len(raw))
	for _, c := range raw {
		author := Author{Login: "ghost"}
		if c.User != nil {
			author.Login = c.User.Login
		}
		comments = append(comments, Comment{Body: c.Body, Author: author, CreatedAt: c.CreatedAt})
	}
	return comments
}

// LoadAdvisoryContext fetches an advisory and saves it as a context of sessionID.
func LoadAdvisoryContext(rt *core.Runtime, sessionID, ghsaID, projectPath string) (LoadedAdvisoryContext, error) {
	if f := ForgeFor(projectPath); f != nil {
		return LoadedAdvisoryContext{}, errors.New(unavailableOn(f, "Security advisories"))
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return LoadedAdvisoryContext{}, err
	}
	adv, err := GetRepositoryAdvisory(rt, projectPath, ghsaID)
	if err != nil {
		return LoadedAdvisoryContext{}, err
	}
	ctx := AdvisoryContext{
		GhsaID: adv.GhsaID, Severity: adv.Severity, Summary: adv.Summary, Description: adv.Description,
		CveID: adv.CveID, Vulnerabilities: adv.Vulnerabilities, HTMLURL: &adv.HTMLURL, Comments: adv.Comments,
	}
	repoKey := id.Key()
	if err := writeContextFile(rt, advisoryFileName(repoKey, ctx.GhsaID), FormatAdvisoryContextMarkdown(ctx), "advisory"); err != nil {
		return LoadedAdvisoryContext{}, err
	}
	if err := AddReference(rt, RefAdvisories, AdvisoryKey(repoKey, ctx.GhsaID), sessionID); err != nil {
		return LoadedAdvisoryContext{}, err
	}
	return LoadedAdvisoryContext{GhsaID: adv.GhsaID, Severity: adv.Severity, Summary: adv.Summary, RepoOwner: id.Owner, RepoName: id.Repo}, nil
}

// ListLoadedAdvisoryContexts lists the advisory contexts of a session and
// its worktree, by GHSA ID.
func ListLoadedAdvisoryContexts(rt *core.Runtime, sessionID string, worktreeID *string) ([]LoadedAdvisoryContext, error) {
	keys, err := sessionPlusWorktreeRefs(rt, RefAdvisories, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contexts := []LoadedAdvisoryContext{}
	for _, key := range keys {
		owner, repo, ghsaID, ok := parseAdvisoryContextKey(key)
		if !ok {
			continue
		}
		raw, err := os.ReadFile(contextFile(rt, advisoryFileName(owner+"-"+repo, ghsaID)))
		if err != nil {
			continue
		}
		content := string(raw)
		summary, ok := titleFromFirstLine(content, "# Security Advisory ")
		if !ok {
			summary = "Advisory " + ghsaID
		}
		severity := "unknown"
		if line, ok := thirdLine(content); ok {
			severity = orUnknown(fieldBetween(line, "**Severity:** ", " |"))
		}
		contexts = append(contexts, LoadedAdvisoryContext{GhsaID: ghsaID, Severity: severity, Summary: summary, RepoOwner: owner, RepoName: repo})
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].GhsaID < contexts[j].GhsaID })
	return contexts, nil
}

// RemoveAdvisoryContext drops a session's advisory context, deleting the
// file when no session uses it any more.
func RemoveAdvisoryContext(rt *core.Runtime, sessionID, ghsaID, projectPath string) error {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return err
	}
	orphaned, err := RemoveReference(rt, RefAdvisories, AdvisoryKey(id.Key(), ghsaID), sessionID)
	if err != nil {
		return err
	}
	if orphaned {
		return removeContextFile(rt, advisoryFileName(id.Key(), ghsaID), "advisory")
	}
	return nil
}

// AdvisoryContextContent returns an advisory context file that the session
// or its worktree loaded.
func AdvisoryContextContent(rt *core.Runtime, sessionID, ghsaID, projectPath string, worktreeID *string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	keys, err := SessionRefs(rt, RefAdvisories, sessionID)
	if err != nil {
		return "", err
	}
	if worktreeID != nil {
		more, err := SessionRefs(rt, RefAdvisories, *worktreeID)
		if err != nil {
			return "", err
		}
		keys = append(keys, more...)
	}
	return readLoadedContext(rt, keys, AdvisoryKey(id.Key(), ghsaID), advisoryFileName(id.Key(), ghsaID),
		fmt.Sprintf("Session does not have advisory %s loaded", ghsaID),
		fmt.Sprintf("Advisory context file not found for %s", ghsaID), "advisory")
}
