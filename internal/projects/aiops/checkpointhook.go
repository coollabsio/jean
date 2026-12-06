package aiops

import (
	"context"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	projects.GenerateCheckpointRestoreJSON = generateCheckpointRestoreJSON
}

// generateCheckpointRestoreJSON runs the AI restore one-shot of
// propose_ai_checkpoint_restore. It has no per-operation backend preference:
// the project or global default backend answers. Rust:
// checkpoints::generate_checkpoint_restore_json.
func generateCheckpointRestoreJSON(rt *core.Runtime, req projects.CheckpointRestoreRequest) (string, error) {
	worktreeID := req.WorktreeID
	return runMagicJSON(context.Background(), rt, magicRequest{
		backend: backend.ResolveMagicPromptBackend(rt, "", &worktreeID),
		prompt:  req.Prompt,
		model:   req.Model,
		schema:  req.Schema,
		dir:     req.WorkingDir,
		effort:  deref(req.ReasoningEffort),
		claude:  backend.ClaudeOneShotOptions{Tools: noTools(), MaxTurns: 3},
	})
}
