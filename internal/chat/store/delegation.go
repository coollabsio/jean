package store

import (
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// IsReadOnlyChild reports whether the session's current run answers a lead
// that asked for read-only work.
func IsReadOnlyChild(rt *core.Runtime, sessionID string) bool {
	m, err := LoadMetadata(rt, sessionID)
	return err == nil && m != nil && m.DelegatedBy != nil && m.DelegatedBy.Armed && m.DelegatedBy.ReadOnly
}

// IsStoppedChild reports whether the session was stopped together with its
// lead and nobody started it again.
func IsStoppedChild(rt *core.Runtime, sessionID string) bool {
	m, err := LoadMetadata(rt, sessionID)
	return err == nil && m != nil && m.DelegatedBy != nil && m.DelegatedBy.Stopped
}

// ReleaseStoppedChild records that the user started the session again.
func ReleaseStoppedChild(rt *core.Runtime, sessionID string) error {
	if !IsStoppedChild(rt, sessionID) {
		return nil
	}
	return WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		if m.DelegatedBy != nil {
			m.DelegatedBy.Stopped = false
		}
	})
}
