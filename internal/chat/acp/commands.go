package acp

import (
	"context"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandRequired("get_acp_permission_requests", []string{"session_id"},
		func(_ context.Context, rt *core.Runtime, args struct {
			SessionID string `json:"sessionId"`
		}) ([]model.AcpPermissionRequest, error) {
			return GetRequests(rt, args.SessionID)
		})
	core.CommandRequired("respond_acp_permission", []string{"session_id", "request_id", "option_id"},
		func(_ context.Context, rt *core.Runtime, args struct {
			SessionID string `json:"sessionId"`
			RequestID string `json:"requestId"`
			OptionID  string `json:"optionId"`
		}) (any, error) {
			return nil, Respond(rt, args.SessionID, args.RequestID, args.OptionID)
		})
}
