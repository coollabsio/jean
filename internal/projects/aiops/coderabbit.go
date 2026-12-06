package aiops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/coollabsio/jean/internal/cli/coderabbit"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// CodeRabbit reviews: a local `coderabbit review --agent` run whose JSONL
// findings become a ReviewResponse, and a PR comment that asks the CodeRabbit
// GitHub app to review the PR.

func init() {
	core.CommandRequired("run_coderabbit_review", []string{"worktree_path"}, runCodeRabbitReviewCmd)
	core.CommandRequired("trigger_coderabbit_pr_review", []string{"worktree_path"}, triggerCodeRabbitPRReview)
}

func mapCoderabbitSeverity(severity string) string {
	switch severity {
	case "critical":
		return "critical"
	case "major", "minor":
		return "warning"
	default:
		return "suggestion"
	}
}

// coderabbitTitle is the first sentence of the first non-empty line, at most
// 80 characters.
func coderabbitTitle(instructions string) string {
	first := "CodeRabbit finding"
	for _, line := range rustLines(instructions) {
		if strings.TrimSpace(line) != "" {
			first = line
			break
		}
	}
	first = strings.TrimSpace(first)
	sentence := strings.TrimSpace(strings.SplitN(first, ".", 2)[0])
	title := []rune(sentence)
	if len(title) > 80 {
		title = title[:80]
	}
	if len(title) == 0 {
		return "CodeRabbit finding"
	}
	return string(title)
}

// decodeJSONValue decodes one JSON value, keeping numbers exact.
func decodeJSONValue(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	// Like serde_json::from_str, only whitespace may follow the value.
	if _, err := dec.Token(); err == nil {
		return nil, false
	}
	return v, true
}

// stringField is value.get(key).and_then(as_str) over the first key present.
func stringField(obj map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := obj[k]; ok {
			s, isString := v.(string)
			return s, isString
		}
	}
	return "", false
}

func stringOr(obj map[string]any, fallback string, keys ...string) string {
	if s, ok := stringField(obj, keys...); ok {
		return s
	}
	return fallback
}

// coderabbitSuggestion joins a finding's suggestions; nil when blank.
func coderabbitSuggestion(obj map[string]any) *string {
	items, ok := obj["suggestions"].([]any)
	if !ok {
		return nil
	}
	var parts []string
	for _, item := range items {
		switch v := item.(type) {
		case nil:
		case string:
			parts = append(parts, v)
		default:
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(v)
			parts = append(parts, strings.TrimSuffix(buf.String(), "\n"))
		}
	}
	joined := strings.Join(parts, "\n\n")
	if strings.TrimSpace(joined) == "" {
		return nil
	}
	return &joined
}

// parseCoderabbitReviewOutput turns `coderabbit review --agent` JSONL into a
// review. Error events fail the review only when there are no findings.
func parseCoderabbitReviewOutput(output string) (*ReviewResponse, error) {
	findings := []ReviewFinding{}
	var errs []string
	for _, line := range rustLines(output) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		v, ok := decodeJSONValue(line)
		if !ok {
			continue
		}
		obj, _ := v.(map[string]any)
		switch stringOr(obj, "", "type") {
		case "finding":
			severity := stringOr(obj, "info", "severity")
			file := stringOr(obj, "", "fileName", "file")
			instructions := stringOr(obj, "CodeRabbit reported a finding.", "codegenInstructions", "description")
			suggestion := coderabbitSuggestion(obj)
			if suggestion == nil {
				suggestion = &instructions
			}
			mapped := mapCoderabbitSeverity(severity)
			lower := strings.ToLower(severity) + " " + strings.ToLower(instructions)
			category := "maintainability"
			for _, word := range []string{"security", "secret", "vulnerab", "injection", "auth"} {
				if strings.Contains(lower, word) {
					category = "security"
					break
				}
			}
			findings = append(findings, ReviewFinding{
				Severity:         mapped,
				Category:         &category,
				Confidence:       core.Ptr("high"),
				Blocking:         core.Ptr(mapped == "critical" || mapped == "warning"),
				IntroducedByDiff: core.Ptr(true),
				File:             file,
				Title:            coderabbitTitle(instructions),
				Description:      instructions,
				FailureScenario:  core.Ptr(instructions),
				Suggestion:       suggestion,
			})
		case "error":
			errs = append(errs, stringOr(obj, "Unknown CodeRabbit error", "message", "error"))
		}
	}
	if len(findings) == 0 && len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}

	counts := map[string]int{}
	for _, f := range findings {
		counts[f.Severity]++
	}
	response := &ReviewResponse{Findings: findings}
	switch {
	case counts["critical"]+counts["warning"] > 0:
		response.ApprovalStatus = "changes_requested"
	case len(findings) == 0:
		response.ApprovalStatus = "approved"
	default:
		response.ApprovalStatus = "needs_discussion"
	}
	if len(findings) == 0 {
		response.Summary = "CodeRabbit review completed with no findings."
	} else {
		response.Summary = fmt.Sprintf("CodeRabbit review completed with %d finding(s): %d critical, %d warning, %d suggestion.",
			len(findings), counts["critical"], counts["warning"], counts["suggestion"])
	}
	response.normalize()
	return response, nil
}

// parseCoderabbitJSONLine parses the JSON object that starts at the line's
// first '{' (CodeRabbit may prefix log lines).
func parseCoderabbitJSONLine(line string) (any, bool) {
	trimmed := strings.TrimSpace(line)
	start := strings.IndexByte(trimmed, '{')
	if start < 0 {
		return nil, false
	}
	return decodeJSONValue(trimmed[start:])
}

// coderabbitEventMessage is the trimmed message of an error event.
func coderabbitEventMessage(v any) (string, bool) {
	obj, _ := v.(map[string]any)
	if stringOr(obj, "", "type") != "error" {
		return "", false
	}
	message, ok := stringField(obj, "message", "error")
	message = strings.TrimSpace(message)
	return message, ok && message != ""
}

var coderabbitTooManyFiles = regexp.MustCompile(`(?is)this\s+PR\s+contains\s+(\d+)\s+files,\s+which\s+is\s+(\d+)\s+over\s+the\s+limit\s+of\s+(\d+)`)

func normalizeCoderabbitErrorMessage(message string) string {
	message = strings.TrimSpace(message)
	if m := coderabbitTooManyFiles.FindStringSubmatch(message); m != nil {
		return fmt.Sprintf("CodeRabbit can review up to %s files; this PR has %s (%s over). Split the PR or reduce changed files.", m[3], m[1], m[2])
	}
	return strings.Join(strings.Fields(strings.TrimPrefix(message, "Review failed:")), " ")
}

func nonJSONCoderabbitFailureLines(output string) []string {
	var out []string
	for _, line := range rustLines(output) {
		line = strings.TrimSpace(line)
		if line == "" || line == "[error] stopping cli" {
			continue
		}
		if _, ok := parseCoderabbitJSONLine(line); ok {
			continue
		}
		out = append(out, line)
	}
	return out
}

// formatCoderabbitReviewFailure prefers the first structured error event
// (stderr first), else the non-JSON output lines.
func formatCoderabbitReviewFailure(exitStatus, stderr, stdout string) string {
	for _, line := range append(rustLines(stderr), rustLines(stdout)...) {
		if v, ok := parseCoderabbitJSONLine(line); ok {
			if message, ok := coderabbitEventMessage(v); ok {
				return normalizeCoderabbitErrorMessage(message)
			}
		}
	}
	fallback := strings.TrimSpace(strings.Join(append(nonJSONCoderabbitFailureLines(stderr), nonJSONCoderabbitFailureLines(stdout)...), "\n"))
	if fallback == "" {
		return fmt.Sprintf("CodeRabbit CLI failed (%s)", exitStatus)
	}
	return fmt.Sprintf("CodeRabbit CLI failed (%s): %s", exitStatus, fallback)
}

type codeRabbitArgs struct {
	WorktreePath string  `json:"worktreePath"`
	ReviewRunID  *string `json:"reviewRunId"`
	ReviewType   *string `json:"reviewType"`
}

func runCodeRabbitReviewCmd(ctx context.Context, rt *core.Runtime, a codeRabbitArgs) (*ReviewResponse, error) {
	return runCodeRabbitReview(context.WithoutCancel(ctx), rt, a)
}

// runCodeRabbitReview runs `coderabbit review --agent` on the worktree;
// cancel_review_with_ai with the run id kills it.
func runCodeRabbitReview(ctx context.Context, rt *core.Runtime, a codeRabbitArgs) (*ReviewResponse, error) {
	log.Printf("Running CodeRabbit review for: %s", a.WorktreePath)
	binary := coderabbit.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(binary) {
		return nil, errors.New("CodeRabbit CLI not installed")
	}
	args := []string{"review", "--agent", "--dir", a.WorktreePath}
	if a.ReviewType != nil && strings.TrimSpace(*a.ReviewType) != "" {
		args = append(args, "--type", *a.ReviewType)
	}
	runCtx, finish := startReviewRun(ctx, deref(a.ReviewRunID))
	r, err := runProcess(commandWithContext(runCtx, platform.CLICommand(binary, a.WorktreePath, args...)), "")
	cancelled := finish()
	if err != nil {
		if cancelled {
			return nil, errReviewCancelled
		}
		return nil, fmt.Errorf("Failed to spawn CodeRabbit CLI: %v", err)
	}
	if !r.ok {
		if cancelled {
			return nil, errReviewCancelled
		}
		return nil, errors.New(formatCoderabbitReviewFailure(r.status, r.stderr, r.stdout))
	}
	return parseCoderabbitReviewOutput(r.stdout)
}

// TriggerCodeRabbitPRReviewResponse is the result of trigger_coderabbit_pr_review.
type TriggerCodeRabbitPRReviewResponse struct {
	PRNumber    uint32 `json:"pr_number"`
	PRURL       string `json:"pr_url"`
	CommentBody string `json:"comment_body"`
}

const (
	coderabbitReviewLabelName  = "CodeRabbit review"
	coderabbitReviewLabelColor = "#ff6a00"
	coderabbitTriggerComment   = "@coderabbitai review"
)

func appendCoderabbitReviewLabel(labels []projects.LabelData) []projects.LabelData {
	for _, l := range labels {
		if strings.EqualFold(l.Name, coderabbitReviewLabelName) {
			return labels
		}
	}
	return append(labels, projects.LabelData{Name: coderabbitReviewLabelName, Color: coderabbitReviewLabelColor})
}

type triggerCodeRabbitArgs struct {
	WorktreeID   *string `json:"worktreeId"`
	WorktreePath string  `json:"worktreePath"`
	PRNumber     *uint32 `json:"prNumber"`
}

// triggerCodeRabbitPRReview posts "@coderabbitai review" on the linked PR and
// labels the worktree.
func triggerCodeRabbitPRReview(_ context.Context, rt *core.Runtime, a triggerCodeRabbitArgs) (*TriggerCodeRabbitPRReviewResponse, error) {
	path := a.WorktreePath
	if provider, _ := projects.ResolveGitProvider(path); provider == projects.ProviderGitLab {
		return nil, errors.New("Triggering a CodeRabbit review from Jean isn't supported on GitLab yet.")
	}
	if a.PRNumber == nil {
		return nil, errors.New("Open or link a PR in Jean first")
	}
	number := *a.PRNumber
	numberArg := fmt.Sprint(number)
	r, err := runGh(rt, path, "pr", "view", numberArg, "--json", "number,url")
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr view: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to load PR #%d: %s", number, r.stderr)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &view); err != nil {
		return nil, fmt.Errorf("Failed to parse PR #%d: %v", number, err)
	}
	prURL := stringOr(view, "", "url")

	r, err = runGh(rt, path, "pr", "comment", numberArg, "--body", coderabbitTriggerComment)
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr comment: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to add CodeRabbit trigger comment to PR #%d: %s", number, r.stderr)
	}

	if a.WorktreeID != nil {
		if data, err := projects.LoadProjectsData(rt); err == nil {
			if wt := data.FindWorktree(*a.WorktreeID); wt != nil {
				wt.PRNumber = &number
				if prURL != "" {
					wt.PRURL = &prURL
				}
				wt.Labels = appendCoderabbitReviewLabel(wt.Labels)
				wt.Label = nil
				_ = projects.SaveProjectsData(rt, data)
			}
		}
	}
	rt.EmitCacheInvalidation("projects")
	return &TriggerCodeRabbitPRReviewResponse{PRNumber: number, PRURL: prURL, CommentBody: coderabbitTriggerComment}, nil
}
