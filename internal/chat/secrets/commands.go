package secrets

import (
	"context"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// The dispatch arms of jean-core/src/http_server/dispatch.rs for secrets.
// save, delete and forget broadcast cache:invalidate ["secret-request"];
// no event ever carries a value or a path.

type requestArgs struct {
	SessionID  string `json:"sessionId"`
	ToolCallID string `json:"toolCallId"`
}

const cacheKey = "secret-request"

func init() {
	core.CommandRequired("save_secret_request", []string{"session_id", "tool_call_id", "label", "secret", "retention"}, func(_ context.Context, rt *core.Runtime, a struct {
		requestArgs
		Label     string    `json:"label"`
		Secret    string    `json:"secret"`
		Retention Retention `json:"retention"`
	}) (SavedSecret, error) {
		saved, err := SaveSecretRequest(rt, a.SessionID, a.ToolCallID, a.Label, a.Secret, a.Retention)
		if err != nil {
			return SavedSecret{}, err
		}
		rt.EmitCacheInvalidation(cacheKey)
		return saved, nil
	})
	core.CommandRequired("secret_request_status", []string{"session_id", "tool_call_id"}, func(_ context.Context, rt *core.Runtime, a requestArgs) (*SavedSecret, error) {
		return SecretRequestStatus(rt, a.SessionID, a.ToolCallID), nil
	})
	core.CommandRequired("list_secrets", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionID string `json:"sessionId"`
		AllOwners *bool  `json:"allOwners"`
	}) ([]SecretEntry, error) {
		return ListSecrets(rt, a.SessionID, a.AllOwners != nil && *a.AllOwners)
	})
	core.CommandRequired("delete_secret", []string{"id"}, func(_ context.Context, rt *core.Runtime, a struct {
		ID string `json:"id"`
	}) (any, error) {
		if err := DeleteSecret(rt, a.ID); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation(cacheKey)
		return nil, nil
	})
	core.CommandRequired("forget_secret_request", []string{"session_id", "tool_call_id"}, func(_ context.Context, rt *core.Runtime, a requestArgs) (any, error) {
		if err := ForgetSecretRequest(rt, a.SessionID, a.ToolCallID); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation(cacheKey)
		return nil, nil
	})

	// request_secret files live 24h: sweep at startup and then hourly.
	var stop chan struct{}
	core.OnStart(func(rt *core.Runtime) {
		stop = make(chan struct{})
		go func(stop chan struct{}) {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				SweepExpiredSecrets(rt)
				select {
				case <-stop:
					return
				case <-ticker.C:
				}
			}
		}(stop)
	})
	core.OnStop(func(*core.Runtime) {
		if stop != nil {
			close(stop)
		}
	})
}
