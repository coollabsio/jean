package backend

import (
	"context"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// DefaultModelForBackend is the preferences model of a backend, nil when it
// is blank.
func DefaultModelForBackend(b model.Backend, prefs *preferences.AppPreferences) *string {
	if prefs == nil {
		return nil
	}
	m := map[model.Backend]string{
		model.BackendClaude:      prefs.SelectedModel,
		model.BackendCodex:       prefs.SelectedCodexModel,
		model.BackendOpencode:    prefs.SelectedOpencodeModel,
		model.BackendCursor:      prefs.SelectedCursorModel,
		model.BackendPi:          prefs.SelectedPiModel,
		model.BackendCommandcode: prefs.SelectedCommandcodeModel,
		model.BackendGrok:        prefs.SelectedGrokModel,
		model.BackendKimi:        prefs.SelectedKimiModel,
		model.BackendDevin:       prefs.SelectedDevinModel,
		model.BackendAntigravity: prefs.SelectedAntigravityModel,
		model.BackendMuse:        prefs.SelectedMuseModel,
		model.BackendKiro:        prefs.SelectedKiroModel,
		model.BackendCopilot:     prefs.SelectedCopilotModel,
	}[b]
	if strings.TrimSpace(m) == "" {
		return nil
	}
	return &m
}

// ResolveDefaultModelForBackend is the model a new session inherits: the
// preferences model, which Codex checks against the CLI account (with the
// default Codex provider).
func ResolveDefaultModelForBackend(ctx context.Context, rt *core.Runtime, b model.Backend, prefs *preferences.AppPreferences) *string {
	preferred := DefaultModelForBackend(b, prefs)
	if b != model.BackendCodex {
		return preferred
	}
	resolver, err := Capability[DefaultModelResolver](b)
	if err != nil {
		log.Printf("Could not resolve inherited Codex model: %v", err)
		return preferred
	}
	var provider *string
	if prefs != nil {
		provider = prefs.DefaultCodexProvider
	}
	return resolver.ResolveInheritedModel(ctx, rt, preferred, provider)
}
