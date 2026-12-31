package projects

import (
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

const (
	codeRabbitReviewLabelName  = "CodeRabbit review"
	codeRabbitReviewLabelColor = "#ff6a00"
)

// AppendCodeRabbitReviewLabel adds the CodeRabbit label unless a label with
// that name exists.
func AppendCodeRabbitReviewLabel(labels []LabelData) []LabelData {
	if hasCodeRabbitReviewLabel(labels) {
		return labels
	}
	return append(labels, LabelData{Name: codeRabbitReviewLabelName, Color: codeRabbitReviewLabelColor})
}

func hasCodeRabbitReviewLabel(labels []LabelData) bool {
	return slices.ContainsFunc(labels, func(l LabelData) bool {
		return strings.EqualFold(l.Name, codeRabbitReviewLabelName)
	})
}

// LabelCodeRabbitReview labels a worktree whose run will request a CodeRabbit
// review. Base sessions get no label: they have no pull request of their own.
func LabelCodeRabbitReview(rt *core.Runtime, worktreeID string) error {
	changed := false
	err := UpdateProjectsData(rt, func(data *ProjectsData) error {
		w := data.FindWorktree(worktreeID)
		if w == nil || w.SessionType == SessionBase || hasCodeRabbitReviewLabel(w.Labels) {
			return nil
		}
		w.Labels = AppendCodeRabbitReviewLabel(w.Labels)
		w.Label = nil
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		rt.EmitCacheInvalidation("projects")
	}
	return nil
}
