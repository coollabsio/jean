package github

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// Ported from the tests in jean-core/src/projects/github_issues.rs,
// github_discussions.rs, github_actions.rs and pr_status.rs.

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPRDetailParsesChecksReviewersAndNullFields(t *testing.T) {
	pr, err := ParsePRDetail(`{"number":7,"title":"t","body":null,"state":"OPEN","headRefName":"a","baseRefName":"main","isDraft":false,"createdAt":"2026-01-01T00:00:00Z","author":{"login":"me"},"url":"u","labels":[],"comments":[],"reviews":[],"additions":130,"deletions":36,"reviewDecision":null,"reviewRequests":[{"__typename":"User","login":"bob"},{"__typename":"Team","name":"core"}],"statusCheckRollup":[{"__typename":"CheckRun","name":"Build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://x","workflowName":"CI"},{"__typename":"StatusContext","context":"ci/legacy","state":"PENDING","targetUrl":"https://y"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Additions != 130 || pr.Deletions != 36 || pr.ReviewDecision != "" {
		t.Fatalf("got %+v", pr)
	}
	if *pr.ReviewRequests[0].Login != "bob" || *pr.ReviewRequests[1].Name != "core" {
		t.Fatalf("review requests %+v", pr.ReviewRequests)
	}
	if *pr.StatusCheckRollup[0].Conclusion != "SUCCESS" || *pr.StatusCheckRollup[1].Context != "ci/legacy" {
		t.Fatalf("checks %+v", pr.StatusCheckRollup)
	}

	pr, err = ParsePRDetail(`{"number":7,"title":"t","state":"OPEN","headRefName":"a","baseRefName":"main","isDraft":false,"createdAt":"x","author":{"login":"me"},"statusCheckRollup":null,"reviewRequests":null}`)
	if err != nil {
		t.Fatal(err)
	}
	got := mustJSON(t, pr)
	for _, want := range []string{`"statusCheckRollup":[]`, `"reviewRequests":[]`, `"comments":[]`, `"labels":[]`, `"body":null`, `"url":""`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing %s", got, want)
		}
	}
}

func TestSessionContextReplacesWorktreeContextByType(t *testing.T) {
	worktree := []string{"repo-1", "repo-2"}
	cases := []struct{ session, want []string }{
		{[]string{"session-3"}, []string{"session-3"}},
		{[]string{"repo-1"}, []string{"repo-1"}},
		{nil, worktree},
		// Old copies of worktree refs do not hide an explicit session context.
		{[]string{"repo-1", "repo-2", "session-3"}, []string{"session-3"}},
		{worktree, worktree},
	}
	for _, c := range cases {
		if got := preferredContextRefs(c.session, worktree); !reflect.DeepEqual(got, c.want) {
			t.Errorf("session %v: got %v want %v", c.session, got, c.want)
		}
	}
}

func TestReviewCommentsPreserveThreadFlagsAndFields(t *testing.T) {
	threads, err := parseReviewThreads(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[
		{"isOutdated":false,"isResolved":false,"comments":{"nodes":[{"author":{"login":"reviewer"},"body":"open","createdAt":"2026-05-11T12:00:00Z","diffHunk":"@@ -1 +1 @@","path":"src/main.rs","startLine":10,"line":12}]}},
		{"isOutdated":true,"isResolved":false,"comments":{"nodes":[{"author":null,"body":"outdated","createdAt":"c","diffHunk":"d","path":"p","startLine":null,"line":null}]}},
		{"isOutdated":false,"isResolved":true,"comments":{"nodes":[{"author":{"login":"r"},"body":"resolved","createdAt":"c","diffHunk":"d","path":"p"}]}}
	]}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	comments := reviewCommentsFromThreads(threads)
	if len(comments) != 3 {
		t.Fatalf("got %d comments", len(comments))
	}
	first := comments[0]
	if first.Author.Login != "reviewer" || first.Body != "open" || first.DiffHunk != "@@ -1 +1 @@" || first.Path != "src/main.rs" ||
		*first.StartLine != 10 || *first.Line != 12 || first.IsOutdated || first.IsResolved {
		t.Errorf("first %+v", first)
	}
	if !comments[1].IsOutdated || comments[1].IsResolved || comments[1].Author.Login != "unknown" {
		t.Errorf("second %+v", comments[1])
	}
	if comments[2].IsOutdated || !comments[2].IsResolved {
		t.Errorf("third %+v", comments[2])
	}
}

func TestParsesGitHubLabelsResponse(t *testing.T) {
	labels, err := ParseLabelsResponse(`[{"name":"bug","color":"d73a4a"},{"name":"help wanted","color":"008672"}]`)
	if err != nil || len(labels) != 2 || labels[0].Name != "bug" || labels[1].Color != "008672" {
		t.Fatalf("%v %v", labels, err)
	}
}

func TestIssueListResponseExcludesPullRequests(t *testing.T) {
	issues, err := parseIssuesResponse(`[
		{"number":1,"title":"Issue","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/issues/1"},
		{"number":2,"title":"Pull request","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/pull/2"}
	]`)
	if err != nil || len(issues) != 1 || issues[0].Number != 1 {
		t.Fatalf("%v %v", issues, err)
	}
	// An issue without a source repository omits repo/remote, like Rust.
	if got := mustJSON(t, issues[0]); strings.Contains(got, "repo") || strings.Contains(got, "remote") {
		t.Errorf("unexpected repo fields: %s", got)
	}
}

func TestExactIssueResponseRejectsPullRequests(t *testing.T) {
	var issue Issue
	err := parseIssueObject(`{"number":2,"title":"Pull request","body":null,"state":"OPEN","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"user"},"url":"https://github.com/acme/repo/pull/2"}`, &issue)
	if err == nil || err.Error() != "GitHub item is not an issue" {
		t.Fatalf("got %v", err)
	}
}

func TestSlugifyIssueTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Fix the login bug":    "fix-the-login-bug",
		"Bug: can't save file": "bug-can-t-save-file",
		"UPPERCASE Title":      "uppercase-title",
		"Very long title that should be truncated to five words only": "very-long-title-that-should",
	} {
		if got := SlugifyIssueTitle(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	// 15 Japanese characters are 45 bytes; byte 40 is inside a character.
	slug := SlugifyIssueTitle("日本語のタイトルを持つ課題の例")
	if slug == "" || len(slug) > 40 || !utf8.ValidString(slug) {
		t.Errorf("non-ascii slug %q", slug)
	}
}

func TestBranchNames(t *testing.T) {
	for got, want := range map[string]string{
		BranchNameFromIssue(123, "Fix the login bug"):                                    "issue-123-fix-the-login-bug",
		BranchNameFromIssue(42, "Add new feature"):                                       "issue-42-add-new-feature",
		BranchNameFromPR(456, "Fix authentication"):                                      "pr-456-fix-authentication",
		BranchNameFromSecurityAlert(42, "lodash", "Prototype Pollution"):                 "security-42-lodash-prototype-pollution",
		BranchNameFromSecurityAlert(7, "@angular/core", "XSS vulnerability in template"): "security-7-angular-core-xss-vulnerability-in-template",
		BranchNameFromDiscussion(42, "How do I deploy?"):                                 "discussion-42-how-do-i-deploy",
	} {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	branch := BranchNameFromIssue(629, "日本語のタイトルを持つ課題の例と追加の文字")
	if slug, ok := strings.CutPrefix(branch, "issue-629-"); !ok || len(slug) > 40 || !utf8.ValidString(branch) {
		t.Errorf("non-ascii issue branch %q", branch)
	}
	adv := BranchNameFromAdvisory("GHSA-jg7v-5cqg-jvmf", "Prototype Pollution in lodash")
	if !strings.HasPrefix(adv, "advisory-jg7v-5cqg-jvmf-") || !strings.Contains(adv, "prototype") {
		t.Errorf("advisory branch %q", adv)
	}
	adv = BranchNameFromAdvisory("GHSA-jg7v-5cqg-jvmf", "日本語のセキュリティアドバイザリ概要の非常に長いタイトル例")
	slug, ok := strings.CutPrefix(adv, "advisory-jg7v-5cqg-jvmf-")
	if !ok || len(slug) > 40 || strings.HasSuffix(slug, "-") || !utf8.ValidString(adv) {
		t.Errorf("non-ascii advisory branch %q", adv)
	}
}

func TestParseContextKeys(t *testing.T) {
	type parsed struct {
		owner, repo string
		n           uint32
		ok          bool
	}
	for key, want := range map[string]parsed{
		"owner-repo-123":    {"owner", "repo", 123, true},
		"owner-my-repo-456": {"owner", "my-repo", 456, true},
		"invalid":           {},
		"repo-abc":          {},
		"single":            {},
	} {
		o, r, n, ok := parseContextKey(key)
		if (parsed{o, r, n, ok}) != want {
			t.Errorf("%q: got %v %v %v %v", key, o, r, n, ok)
		}
	}
	if o, r, g, ok := parseAdvisoryContextKey("owner-repo::GHSA-jg7v-5cqg-jvmf"); !ok || o != "owner" || r != "repo" || g != "GHSA-jg7v-5cqg-jvmf" {
		t.Errorf("advisory key: %v %v %v %v", o, r, g, ok)
	}
	for _, bad := range []string{"owner-repo-123", "invalid"} {
		if _, _, _, ok := parseAdvisoryContextKey(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestGhAuthErrorClassification(t *testing.T) {
	notAuth := []string{
		"none of the git remotes configured for this repository point to a known GitHub host.\nTo tell gh about a new GitHub host, please use `gh auth login`",
		"no git remotes found",
	}
	for _, s := range notAuth {
		if !isUnsupportedGitHubRepoError(s) || IsGhCLIAuthError(s) {
			t.Errorf("%q misclassified", s)
		}
	}
	auth := "To get started with GitHub CLI, please run: gh auth login"
	if isUnsupportedGitHubRepoError(auth) || !IsGhCLIAuthError(auth) {
		t.Errorf("auth prompt misclassified")
	}
}

func TestLinkedReposKeepSameNumberDistinct(t *testing.T) {
	linked := linkedRepos([]Remote{
		{"upstream", "https://github.com/coollabsio/jean.git"},
		{"origin", "git@github.com:octocat/jean.git"},
		{"mirror", "https://github.com/octocat/jean"},
		{"gitlab", "https://gitlab.com/octocat/jean.git"},
	})
	want := []LinkedRepo{{"upstream", "coollabsio/jean"}, {"origin", "octocat/jean"}}
	if !reflect.DeepEqual(linked, want) {
		t.Fatalf("got %v", linked)
	}
	if ItemKey("coollabsio/jean", 790) != "coollabsio/jean#790" || ItemKey("", 790) != "#790" {
		t.Error("item key")
	}
	if s, _ := RepoSlug("git@github.com:octocat/jean.git"); s != "octocat/jean" {
		t.Errorf("ssh slug %q", s)
	}
	if _, ok := RepoSlug("https://gitlab.com/octocat/jean.git"); ok {
		t.Error("gitlab slug accepted")
	}
	if key, err := ContextRepoKey("/not/a/repo", "coollabsio/jean"); err != nil || key != "coollabsio-jean" {
		t.Errorf("context repo key %q %v", key, err)
	}
}

func TestForgeWebBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:acme/app.git":            "https://github.com/acme/app",
		"https://user@github.com/acme/app.git/":  "https://github.com/acme/app",
		"ssh://git@gitlab.example.com/g/sub/app": "https://gitlab.example.com/g/sub/app",
		"http://gitlab.local:8080/team/app.git":  "http://gitlab.local:8080/team/app",
	} {
		if got, ok := forgeWebBaseURL(in, false); !ok || got != want {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
	if _, ok := forgeWebBaseURL("git@bitbucket.org:acme/app.git", false); ok {
		t.Error("bitbucket accepted")
	}
	if got, ok := forgeWebBaseURL("git@git.acme.dev:team/app.git", true); !ok || got != "https://git.acme.dev/team/app" {
		t.Errorf("self-hosted gitlab: %q %v", got, ok)
	}
}

func TestContextLinkUsageOnlyIncludesCurrentRepo(t *testing.T) {
	entry := func(ids ...string) ContextRef { return ContextRef{Sessions: append([]string{}, ids...)} }
	refs := &ContextReferences{
		Issues:      map[string]ContextRef{"owner-repo-12": entry("s1", "wt1"), "owner-repo-extra-5": entry("s2"), "owner-repo-13": entry()},
		PRs:         map[string]ContextRef{"owner-repo-7": entry("s3")},
		Advisories:  map[string]ContextRef{"owner-repo::GHSA-aaaa-bbbb-cccc": entry("s4")},
		Linear:      map[string]ContextRef{"Jean-ENG-42": entry("s5"), "Other-ENG-1": entry("s6")},
		Discussions: map[string]ContextRef{"owner-repo-99": entry("s7"), "other-repo-98": entry("s8")},
	}
	repoKey, linear := "owner-repo", "Jean"
	usage := collectContextLinkUsage(refs, &repoKey, &linear)
	if len(usage.Issues) != 1 || !reflect.DeepEqual(usage.Issues[12], []string{"s1", "wt1"}) {
		t.Errorf("issues %v", usage.Issues)
	}
	if !reflect.DeepEqual(usage.PRs[7], []string{"s3"}) || !reflect.DeepEqual(usage.Advisories["GHSA-aaaa-bbbb-cccc"], []string{"s4"}) {
		t.Errorf("prs %v advisories %v", usage.PRs, usage.Advisories)
	}
	if len(usage.Linear) != 1 || !reflect.DeepEqual(usage.Linear["ENG-42"], []string{"s5"}) {
		t.Errorf("linear %v", usage.Linear)
	}
	if len(usage.Discussions) != 1 || !reflect.DeepEqual(usage.Discussions[99], []string{"s7"}) {
		t.Errorf("discussions %v", usage.Discussions)
	}
	// Empty maps encode as {} and numbers become string keys, like serde.
	empty := collectContextLinkUsage(&ContextReferences{}, nil, nil)
	if got := mustJSON(t, empty); got != `{"issues":{},"prs":{},"security":{},"advisories":{},"linear":{},"discussions":{}}` {
		t.Errorf("empty usage %s", got)
	}
	if got := mustJSON(t, usage.Issues); got != `{"12":["s1","wt1"]}` {
		t.Errorf("issues json %s", got)
	}
}

func TestTruncateDiff(t *testing.T) {
	if truncateDiff("small") != "small" {
		t.Error("small diff changed")
	}
	// A 3-byte character straddles the 100KB limit: it is kept whole.
	diff := strings.Repeat("a", maxDiffSize-1) + "€" + strings.Repeat("b", 10)
	got := truncateDiff(diff)
	want := strings.Repeat("a", maxDiffSize-1) + "€...\n\n[Diff truncated at 100KB - 100012 bytes total.]"
	if got != want {
		t.Errorf("got tail %q", got[len(got)-60:])
	}
}

func TestFormatPRContextMarkdown(t *testing.T) {
	body, submitted, diff := "Adds X.", "2026-01-02", "+a"
	got := FormatPRContextMarkdown(PullRequestContext{
		Number: 5, Title: "Add X", Body: &body, HeadRefName: "feat", BaseRefName: "main",
		Reviews:  []Review{{Body: "LGTM", State: "APPROVED", Author: Author{"bob"}, SubmittedAt: &submitted}, {State: "COMMENTED", Author: Author{"amy"}}},
		Comments: []Comment{{Body: "nice", Author: Author{"cat"}, CreatedAt: "2026-01-03"}},
		Diff:     &diff,
	})
	want := "# GitHub Pull Request #5: Add X\n\n**Branch:** `feat` → `main`\n\n---\n\n## Description\n\nAdds X.\n\n" +
		"## Reviews\n\n### @bob - APPROVED (2026-01-02)\n\nLGTM\n\n---\n\n### @amy - COMMENTED (Unknown date)\n\n---\n\n" +
		"## Comments\n\n### @cat (2026-01-03)\n\nnice\n\n---\n\n" +
		"## Changes (Diff)\n\n```diff\n+a\n```\n\n---\n\n*Review this pull request and provide feedback or make changes.*\n"
	if got != want {
		t.Errorf("got\n%s", got)
	}
	comments, reviews := countPRSections(got)
	if comments != 1 || reviews != 2 {
		t.Errorf("counted %d comments, %d reviews", comments, reviews)
	}
}

func TestFormatAdvisoryAndSecurityMarkdown(t *testing.T) {
	cve, rng, patched := "CVE-1", "< 2.0", "2.0"
	adv := FormatAdvisoryContextMarkdown(AdvisoryContext{
		GhsaID: "GHSA-x", Severity: "high", Summary: "Bad", Description: "Details", CveID: &cve,
		Vulnerabilities: []AdvisoryVulnerability{{PackageName: "lib", PackageEcosystem: "npm", VulnerableVersionRange: &rng, PatchedVersions: &patched}},
	})
	want := "# Security Advisory GHSA-x: Bad\n\n**Severity:** high | **CVE:** CVE-1\n\n## Affected Packages\n\n" +
		"- **lib** (npm) — vulnerable: < 2.0, patched: 2.0\n\n---\n\n## Description\n\nDetails\n\n---\n\n*Fix this security advisory.*\n"
	if adv != want {
		t.Errorf("advisory\n%s", adv)
	}
	sec := FormatSecurityContextMarkdown(SecurityAlertContext{Number: 3, PackageName: "lodash", PackageEcosystem: "npm", Severity: "critical", Summary: "Proto", Description: "D", GhsaID: "GHSA-y", ManifestPath: "package.json"})
	want = "# Dependabot Alert #3: Proto\n\n**Severity:** critical | **Package:** lodash (npm) | **Manifest:** package.json\n\n**GHSA:** GHSA-y\n\n---\n\n## Description\n\nD\n\n---\n\n*Fix this security vulnerability.*\n"
	if sec != want {
		t.Errorf("security\n%s", sec)
	}
}

func TestRepositoryAdvisoryDefaults(t *testing.T) {
	var raw repositoryAdvisoryRaw
	if err := json.Unmarshal([]byte(`{"ghsa_id":"GHSA-1","cve_id":null,"summary":"s","description":null,"severity":null,"state":"draft","author":{"login":"me"},"publisher":null,"created_at":"c","published_at":null,"html_url":"h","vulnerabilities":[{"package":null},{"package":{"name":"p","ecosystem":"npm"},"vulnerable_version_range":"<1"}]}`), &raw); err != nil {
		t.Fatal(err)
	}
	adv := raw.frontend()
	if adv.Severity != "unknown" || adv.Description != "" || *adv.AuthorLogin != "me" || len(adv.Vulnerabilities) != 1 || adv.Vulnerabilities[0].PackageName != "p" {
		t.Errorf("%+v", adv)
	}
}

// =============================================================================
// Discussions
// =============================================================================

func TestDiscussionListParsesNullFields(t *testing.T) {
	page, err := parseDiscussionListResponse(`{"data":{"repository":{"hasDiscussionsEnabled":true,"discussions":{"totalCount":120,"pageInfo":{"endCursor":"Y3Vyc29yOjUw","hasNextPage":true},"nodes":[
		{"number":7,"title":"Q","body":"b","url":"https://github.com/o/r/discussions/7","closed":false,"isAnswered":true,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","author":{"login":"alice"},"category":{"name":"Q&A","emoji":":pray:"},"comments":{"totalCount":4}},
		{"number":8,"title":"Idea","body":"","url":"https://github.com/o/r/discussions/8","closed":true,"isAnswered":null,"createdAt":"2026-01-03T00:00:00Z","updatedAt":"2026-01-04T00:00:00Z","author":null,"category":null,"comments":{"totalCount":0}}
	]}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := DiscussionPage{
		TotalCount: 120, EndCursor: ptr("Y3Vyc29yOjUw"), HasNextPage: true,
		Discussions: []Discussion{
			{Number: 7, Title: "Q", Body: "b", URL: "https://github.com/o/r/discussions/7", IsAnswered: true, Author: &DiscussionAuthor{"alice"},
				Category: &DiscussionCategory{"Q&A", ":pray:"}, CommentCount: 4, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z"},
			{Number: 8, Title: "Idea", URL: "https://github.com/o/r/discussions/8", Closed: true, CreatedAt: "2026-01-03T00:00:00Z", UpdatedAt: "2026-01-04T00:00:00Z"},
		},
	}
	if !reflect.DeepEqual(page, want) {
		t.Errorf("got %+v", page)
	}
}

func ptr[T any](v T) *T { return &v }

func TestDiscussionListDisabledAndErrors(t *testing.T) {
	page, err := parseDiscussionListResponse(`{"data":{"repository":{"hasDiscussionsEnabled":false,"discussions":{"nodes":[]}}}}`)
	if err != nil || mustJSON(t, page) != `{"discussions":[],"totalCount":0,"endCursor":null,"hasNextPage":false}` {
		t.Errorf("disabled: %s %v", mustJSON(t, page), err)
	}
	_, err = parseDiscussionListResponse(`{"data":null,"errors":[{"message":"Could not resolve to a Repository"}]}`)
	if err == nil || err.Error() != "GitHub GraphQL error: Could not resolve to a Repository" {
		t.Errorf("graphql error: %v", err)
	}
}

func TestDiscussionSearchSkipsNonDiscussionNodes(t *testing.T) {
	ds, err := parseDiscussionSearchResponse(`{"data":{"search":{"nodes":[{},
		{"number":3,"title":"T","body":"x","url":"u","closed":false,"isAnswered":null,"createdAt":"c","updatedAt":"d","author":{"login":"bob"},"category":{"name":"General","emoji":":speech_balloon:"},"comments":{"totalCount":1}}]}}}`)
	if err != nil || len(ds) != 1 || ds[0].Number != 3 || ds[0].IsAnswered || ds[0].CommentCount != 1 {
		t.Fatalf("%+v %v", ds, err)
	}
}

func TestDiscussionDetailFormatsAnswerAndReplies(t *testing.T) {
	detail, err := parseDiscussionDetailResponse(`{"data":{"repository":{"discussion":{
		"number":42,"title":"How to deploy?","body":"Steps please.\r\n","url":"https://github.com/o/r/discussions/42",
		"closed":false,"isAnswered":true,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-05T00:00:00Z",
		"author":{"login":"asker"},"category":{"name":"Q&A","emoji":":pray:"},
		"comments":{"totalCount":2,"nodes":[
			{"author":{"login":"helper"},"body":"Use docker.","createdAt":"2026-01-02T00:00:00Z","isAnswer":true,
			 "replies":{"nodes":[{"author":{"login":"asker"},"body":"Thanks!","createdAt":"2026-01-03T00:00:00Z"}]}},
			{"author":null,"body":"Me too","createdAt":"2026-01-04T00:00:00Z","isAnswer":false,"replies":{"nodes":[]}}
		]}}}}}`, 42)
	if err != nil {
		t.Fatal(err)
	}
	want := "# GitHub Discussion #42: How to deploy?\n\n" +
		"**Category:** :pray: Q&A\n**Author:** @asker\n**Status:** Open, Answered\n**URL:** https://github.com/o/r/discussions/42\n\n" +
		"## Description\n\nSteps please.\n\n## Comments\n\n" +
		"### @helper (2026-01-02T00:00:00Z) [Accepted answer]\n\nUse docker.\n\n" +
		"#### Reply from @asker (2026-01-03T00:00:00Z)\n\nThanks!\n\n" +
		"### @ghost (2026-01-04T00:00:00Z)\n\nMe too\n\n" +
		"---\n\n*Investigate this discussion and propose a solution.*\n"
	if detail.Content != want || detail.CommentCount != 2 || !detail.IsAnswered {
		t.Errorf("got\n%s", detail.Content)
	}
	loaded := loadedDiscussionFromFile(detail.Content, 42, "o", "r")
	if loaded.Title != "How to deploy?" || loaded.CommentCount != 2 {
		t.Errorf("loaded %+v", loaded)
	}
	if _, err := parseDiscussionDetailResponse(`{"data":{"repository":{"discussion":null}}}`, 9); err == nil || err.Error() != "Discussion #9 not found" {
		t.Errorf("missing: %v", err)
	}
}

func TestDiscussionDetailSerializesFlattenedCamelCase(t *testing.T) {
	detail, err := parseDiscussionDetailResponse(`{"data":{"repository":{"discussion":{"number":1,"title":"t","body":"","url":"u","closed":false,"isAnswered":null,"createdAt":"c","updatedAt":"d","author":null,"category":null,"comments":{"totalCount":0,"nodes":[]}}}}}`, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal([]byte(mustJSON(t, detail)), &got)
	if got["number"] != 1.0 || got["isAnswered"] != false || got["commentCount"] != 0.0 || !strings.HasPrefix(got["content"].(string), "# GitHub Discussion #1: t") {
		t.Errorf("got %v", got)
	}
}

// =============================================================================
// Workflow runs
// =============================================================================

func run(id uint64, workflow string, conclusion *string) WorkflowRun {
	return WorkflowRun{DatabaseID: id, Name: "job", Status: "completed", Conclusion: conclusion, WorkflowName: workflow}
}

func TestWorkflowRunsFailedCountUsesLatestRunPerWorkflow(t *testing.T) {
	fail, ok, start := ptr("failure"), ptr("success"), ptr("startup_failure")
	cases := []struct {
		runs []WorkflowRun
		want uint32
	}{
		{[]WorkflowRun{run(2, "CI", ok), run(1, "CI", fail)}, 0},
		{[]WorkflowRun{run(4, "CI", fail), run(3, "Deploy", ok), run(2, "CI", ok), run(1, "Deploy", fail)}, 1},
		{[]WorkflowRun{run(2, "CI", nil), run(1, "CI", fail)}, 0},
		{[]WorkflowRun{run(3, "CI", fail), run(2, "Deploy", start), run(1, "CI", ok)}, 2},
	}
	for i, c := range cases {
		if got := countFailedWorkflows(c.runs); got != c.want {
			t.Errorf("case %d: got %d want %d", i, got, c.want)
		}
	}
	var runs []WorkflowRun
	_ = json.Unmarshal([]byte(`[{"databaseId":123,"name":"build","displayTitle":"Fix bug","status":"completed","conclusion":"failure","event":"push","headBranch":"main","createdAt":"2025-01-01T00:00:00Z","url":"u","workflowName":"CI"}]`), &runs)
	if runs[0].DatabaseID != 123 || *runs[0].Conclusion != "failure" || runs[0].WorkflowName != "CI" {
		t.Errorf("%+v", runs)
	}
	if got := mustJSON(t, WorkflowRunsResult{Runs: []WorkflowRun{}, FailedCount: 3}); got != `{"runs":[],"failedCount":3}` {
		t.Errorf("%s", got)
	}
}

// =============================================================================
// PR status
// =============================================================================

func review(login, state string) restReview {
	r := restReview{State: state}
	r.User = &struct {
		Login string `json:"login"`
	}{login}
	return r
}

func TestPRStatusComputation(t *testing.T) {
	for in, want := range map[string]PRState{"OPEN": PRStateOpen, "CLOSED": PRStateClosed, "MERGED": PRStateMerged, "open": PRStateOpen, "locked": PRStateOpen} {
		if got := parsePRState(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
	decision := func(reviews []restReview, requested bool) string {
		if d := computeReviewDecision(reviews, requested); d != nil {
			return string(*d)
		}
		return ""
	}
	if decision(nil, false) != "" || decision(nil, true) != "review_required" ||
		decision([]restReview{review("a", "CHANGES_REQUESTED"), review("a", "COMMENTED"), review("a", "APPROVED")}, false) != "approved" ||
		decision([]restReview{review("a", "APPROVED"), review("b", "CHANGES_REQUESTED")}, false) != "changes_requested" ||
		decision([]restReview{review("a", "APPROVED"), review("a", "DISMISSED")}, true) != "review_required" {
		t.Error("review decision")
	}

	passing := statusCheck{Conclusion: ptr("success"), Status: ptr("completed")}
	check := func(checks ...statusCheck) string {
		if c := computeCheckStatus(checks); c != nil {
			return string(*c)
		}
		return ""
	}
	if check() != "" || check(passing) != "success" || check(passing, commitStatusAsCheck("pending")) != "pending" ||
		check(passing, commitStatusAsCheck("failure")) != "failure" {
		t.Error("check status")
	}

	if h, r, ok := parsePRURL("https://github.com/coollabsio/jean/pull/882"); !ok || h != "github.com" || r != "coollabsio/jean" {
		t.Error("github url")
	}
	if h, r, ok := parsePRURL("https://ghe.example.com/team/app/pull/7"); !ok || h != "ghe.example.com" || r != "team/app" {
		t.Error("ghe url")
	}
	for _, bad := range []string{"https://github.com/coollabsio/jean/issues/1", "not a url"} {
		if _, _, ok := parsePRURL(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}

	approved := ReviewApproved
	for _, c := range []struct {
		state PRState
		draft bool
		dec   *ReviewDecision
		want  PRDisplayStatus
	}{
		{PRStateMerged, false, nil, DisplayMerged}, {PRStateClosed, false, nil, DisplayClosed}, {PRStateOpen, true, nil, DisplayDraft},
		{PRStateOpen, false, &approved, DisplayReview}, {PRStateOpen, false, nil, DisplayOpen},
	} {
		if got := computeDisplayStatus(c.state, c.draft, c.dec); got != c.want {
			t.Errorf("%v: got %v", c, got)
		}
	}

	success, mergeable := CheckSuccess, Mergeable
	got := mustJSON(t, PRStatus{WorktreeID: "test-id", PRNumber: 123, BaseBranch: "main", State: PRStateOpen, ReviewDecision: &approved, CheckStatus: &success, DisplayStatus: DisplayReview, Mergeable: &mergeable})
	for _, want := range []string{`"display_status":"review"`, `"check_status":"success"`, `"mergeable":"mergeable"`, `"base_branch":"main"`, `"review_decision":"approved"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing %s", got, want)
		}
	}
}

func TestGitLabStatusMapping(t *testing.T) {
	if c := parseGitLabPipelineStatus("manual"); c == nil || *c != CheckPending {
		t.Error("manual pipeline")
	}
	if parseGitLabPipelineStatus("canceled") != nil {
		t.Error("canceled pipeline")
	}
	if parseGitLabMergeStatus("conflict") != Conflicting || parseGitLabMergeStatus("can_be_merged") != Mergeable || parseGitLabMergeStatus("checking") != Unknown {
		t.Error("merge status")
	}
}
