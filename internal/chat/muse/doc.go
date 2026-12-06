// Package muse is the Muse Code chat backend: `muse serve` over the Muse
// Session Protocol (JSON-RPC 2.0 on stdio). On Unix each turn runs through a
// detached MSP host (HostArg) so Muse keeps running while Jean is closed;
// Windows runs `muse serve` attached. Magic prompts use `muse exec --json`.
// Rust: jean-core/src/chat/muse.rs and the Muse arm and resume_session branch
// of chat/commands.rs. See internal/chat/backend/doc.go for the contract.
package muse

import (
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	cli "github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/core"
)

func init() {
	backend.Register(model.BackendMuse, museBackend{})
	core.RegisterHostMode(HostArg, runHostFromArgs)
	registry.RegisterHostAborter(model.BackendMuse.String(), abortHost)
	store.RegisterBackendLog(model.BackendMuse, store.BackendLog{Parse: parseRunToMessage})
	cli.SetModelLister(listModels)
}
