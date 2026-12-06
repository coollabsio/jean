package codex

import (
	"context"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/codex/transcript"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// codexBackend implements backend.Backend, OneShotter, Steerer, Resumer and
// DefaultModelResolver for model.BackendCodex.
type codexBackend struct{}

var (
	_ backend.Backend              = codexBackend{}
	_ backend.OneShotter           = codexBackend{}
	_ backend.Steerer              = codexBackend{}
	_ backend.Resumer              = codexBackend{}
	_ backend.DefaultModelResolver = codexBackend{}
)

func init() {
	backend.Register(model.BackendCodex, codexBackend{})
	registry.SetCodexInterrupter(server.InterruptTurn)
	store.RegisterBackendLog(model.BackendCodex, store.BackendLog{
		Parse:               transcript.ParseRunToMessage,
		HasVisibleArtifacts: transcript.RunLogHasVisibleAssistantArtifacts,
	})
	projects.CodexSkillsList = codexSkillsList
	// Rust lib.rs runs the orphan cleanup on a blocking thread at startup and
	// shutdown_server on exit.
	core.OnStart(func(rt *core.Runtime) { go server.CleanupOrphanedServer(rt) })
	core.OnStop(func(*core.Runtime) { server.ShutdownServer() })
}

func (codexBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	return runTurn(ctx, rt, req)
}

func (codexBackend) OneShot(ctx context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	return oneShot(ctx, rt, req)
}

func (codexBackend) Steer(ctx context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	return steerTurn(ctx, rt, req)
}

func (codexBackend) Resume(ctx context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	return resumeRun(ctx, rt, req)
}

func (codexBackend) ResolveInheritedModel(ctx context.Context, rt *core.Runtime, preferred, customProvider *string) *string {
	return resolveInheritedModel(ctx, rt, preferred, customProvider)
}
