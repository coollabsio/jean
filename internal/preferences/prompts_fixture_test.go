package preferences

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
)

var updatePrompts = flag.Bool("update", false, "rewrite testdata/default_prompts.json")

// defaultPrompts holds every exported Default*Prompt, by Go name.
var defaultPrompts = map[string]string{
	"DefaultInvestigateIssuePrompt":           DefaultInvestigateIssuePrompt,
	"DefaultInvestigateIssueOpenPRPrompt":     DefaultInvestigateIssueOpenPRPrompt,
	"DefaultInvestigateIssueCoderabbitPrompt": DefaultInvestigateIssueCoderabbitPrompt,
	"DefaultInvestigatePRPrompt":              DefaultInvestigatePRPrompt,
	"DefaultPRContentPrompt":                  DefaultPRContentPrompt,
	"DefaultCommitMessagePrompt":              DefaultCommitMessagePrompt,
	"DefaultCodeReviewPrompt":                 DefaultCodeReviewPrompt,
	"DefaultContextSummaryPrompt":             DefaultContextSummaryPrompt,
	"DefaultResolveConflictsPrompt":           DefaultResolveConflictsPrompt,
	"DefaultInvestigateWorkflowRunPrompt":     DefaultInvestigateWorkflowRunPrompt,
	"DefaultInvestigateSecurityAlertPrompt":   DefaultInvestigateSecurityAlertPrompt,
	"DefaultInvestigateAdvisoryPrompt":        DefaultInvestigateAdvisoryPrompt,
	"DefaultInvestigateLinearIssuePrompt":     DefaultInvestigateLinearIssuePrompt,
	"DefaultInvestigateSentryIssuePrompt":     DefaultInvestigateSentryIssuePrompt,
	"DefaultInvestigateOrbitTaskPrompt":       DefaultInvestigateOrbitTaskPrompt,
	"DefaultReleaseNotesPrompt":               DefaultReleaseNotesPrompt,
	"DefaultSessionNamingPrompt":              DefaultSessionNamingPrompt,
	"DefaultReviewCommentsPrompt":             DefaultReviewCommentsPrompt,
	"DefaultGlobalSystemPrompt":               DefaultGlobalSystemPrompt,
	"DefaultProviderSwitchHandoffPrompt":      DefaultProviderSwitchHandoffPrompt,
	"DefaultServerSystemPrompt":               DefaultServerSystemPrompt,
	"DefaultParallelExecutionPrompt":          DefaultParallelExecutionPrompt(),
}

// default_prompts.json maps snake_case names (DefaultInvestigatePRPrompt is
// "investigate_pr") to the default prompt text.
// src/types/preferences-prompt-parity.test.ts compares it to the
// DEFAULT_<NAME>_PROMPT exports, so vitest needs no Go toolchain.
const promptsFixture = "testdata/default_prompts.json"

func TestDefaultPromptsFixtureIsCurrent(t *testing.T) {
	byKey := map[string]string{}
	for name, prompt := range defaultPrompts {
		byKey[promptKey(name)] = prompt
	}
	got, err := json.MarshalIndent(byKey, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updatePrompts {
		if err := os.WriteFile(promptsFixture, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(promptsFixture)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s is stale. Refresh it: go test ./internal/preferences/ -run TestDefaultPromptsFixtureIsCurrent -update", promptsFixture)
	}
}

// TestDefaultPromptsListsEveryExportedPrompt keeps defaultPrompts complete:
// a new exported Default*Prompt must reach the fixture.
func TestDefaultPromptsListsEveryExportedPrompt(t *testing.T) {
	var declared []string
	fset := token.NewFileSet()
	for _, file := range []string{"prompts_gen.go", "prompts.go"} {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					declared = appendPromptName(declared, d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						for _, ident := range v.Names {
							declared = appendPromptName(declared, ident.Name)
						}
					}
				}
			}
		}
	}
	listed := make([]string, 0, len(defaultPrompts))
	for name := range defaultPrompts {
		listed = append(listed, name)
	}
	slices.Sort(declared)
	slices.Sort(listed)
	if !slices.Equal(declared, listed) {
		t.Fatalf("defaultPrompts lists %v, prompts declare %v", listed, declared)
	}
}

func appendPromptName(names []string, name string) []string {
	if strings.HasPrefix(name, "Default") && strings.HasSuffix(name, "Prompt") {
		return append(names, name)
	}
	return names
}

// promptKey turns DefaultInvestigatePRPrompt into "investigate_pr".
func promptKey(name string) string {
	runes := []rune(strings.TrimSuffix(strings.TrimPrefix(name, "Default"), "Prompt"))
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) &&
			(unicode.IsLower(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
