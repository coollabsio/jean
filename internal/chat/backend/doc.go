// Package backend is the contract between the chat orchestrator and the chat
// backends. Both sides build against this package only, so neither imports
// the other.
//
// # What is here
//
//   - Backend, the per-turn interface every backend implements, and the
//     capabilities some backends add: OneShotter, NamingOneShotter, Steerer,
//     Resumer, DefaultModelResolver, CodexApprovalResponder, PermissionAsker.
//   - The registry: Register from a backend's init(), Lookup and Capability
//     from the orchestrator. An unregistered backend is an *UnavailableError
//     with the "<name> CLI not installed" text.
//   - TurnRequest and TurnResult, SteerRequest, ResumeRequest, OneShotRequest.
//   - RunOneShot (backend or Claude fallback) and ResolveMagicPromptBackend.
//   - The seams between orchestrator slices: Queue (SetQueue/QueueService),
//     Send (SetSender), SpawnNaming (SetNamer).
//   - The shared chat events (events.go, byte-checked against
//     testdata/events.golden) and the Events emitter.
//   - Detached-host socket helpers (hostsock.go), ExtractJSONObject,
//     PersistCodexGoal, and the Codex helpers other owners need (codex.go).
//
// # Rules
//
//   - A backend package imports this package, model, store, registry, proc,
//     mcp, core, platform, preferences, projects, integrations, and its own
//     internal/cli package. It never imports another backend or an
//     orchestrator package. Calls up go through QueueService.
//   - An orchestrator package never imports a backend package. It reaches
//     backends through Lookup, Capability, and RunOneShot.
//   - Orchestrator slices never import each other, except internal/chat
//     (the root), which may import every slice and is merged last. A slice
//     that needs another one uses a seam.
//   - Backend-specific policy that needs no backend code stays in the
//     orchestrator as a switch on model.Backend (which backends get
//     synthetic history, which get chat:done from send_chat_message, which
//     get a cancel flag, which resume ids are salvaged).
//   - Every backend package registers its commands with core.Command in
//     init() and gets a blank import in internal/modules.
package backend
