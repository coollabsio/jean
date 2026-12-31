package chat

import (
	"context"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func TestInvestigationWithCodeRabbitReviewLabelsWorktree(t *testing.T) {
	investigation := func(coderabbit string) string {
		p := preferences.AppPreferences{MagicPromptOptions: preferences.MagicPromptOptions{
			InvestigateIssueOpenPR: "on", InvestigateIssueCoderabbitReview: coderabbit,
		}}
		return p.InvestigateIssueTemplate()
	}
	own := projects.LabelData{Name: "Mine", Color: "#000"}
	for name, tc := range map[string]struct {
		message string
		kind    projects.SessionType
		want    []string
	}{
		"option on":    {investigation("on"), projects.SessionWorktree, []string{"Mine", "CodeRabbit review"}},
		"option off":   {investigation("off"), projects.SessionWorktree, []string{"Mine"}},
		"base session": {investigation("on"), projects.SessionBase, []string{"Mine"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newSendHarness(t)
			session := h.createSession("")
			if err := projects.SaveProjectsData(h.rt, &projects.ProjectsData{
				Projects: []projects.Project{{ID: "p1", Name: "p", Path: h.wtPath}},
				Worktrees: []projects.Worktree{{
					ID: "wt-1", ProjectID: "p1", Name: "wt", Path: h.wtPath,
					SessionType: tc.kind, Labels: []projects.LabelData{own},
				}},
			}); err != nil {
				t.Fatal(err)
			}
			labels := func() (names []string) {
				data, err := projects.LoadProjectsData(h.rt)
				if err != nil {
					t.Fatal(err)
				}
				for _, l := range data.FindWorktree("wt-1").Labels {
					names = append(names, l.Name)
				}
				return names
			}
			var duringRun []string
			setFakeRun(t, model.BackendClaude, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
				duringRun = labels()
				return &backend.TurnResult{Content: "Done."}, nil
			})
			// The second send must not add the label again.
			for range 2 {
				if _, err := h.send(session.ID, tc.message, nil); err != nil {
					t.Fatal(err)
				}
				if len(duringRun) != len(tc.want) || duringRun[len(duringRun)-1] != tc.want[len(tc.want)-1] {
					t.Fatalf("labels during the run = %v, want %v", duringRun, tc.want)
				}
			}
		})
	}
}
