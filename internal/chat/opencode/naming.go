package opencode

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Naming has its own request on 1.x, unlike the magic-prompt one-shot: a
// per-session title, the prompt as one text part (attachment markers stay
// text, nothing is uploaded), reply parts joined with "", and no retry
// inside the request. Rust: naming.rs generate_names_opencode.

const v1NamingTimeout = 300 * time.Second

// namingRetryDelay is the pause before the one naming retry; tests shorten it.
var namingRetryDelay = 2 * time.Second

// NamingOneShot runs the naming prompt and returns the reply text. It makes
// at most 2 attempts: the second only when the first could not reach the
// server. Rust: generate_names_opencode.
func (openCode) NamingOneShot(ctx context.Context, rt *core.Runtime, req backend.NamingRequest, prompt string) (string, error) {
	text, err := namingAttempt(ctx, rt, req, prompt)
	if err == nil || !isConnectionError(err) {
		return text, err
	}
	log.Printf("OpenCode naming connection error, will retry: %v", err)
	select {
	case <-time.After(namingRetryDelay):
	case <-ctx.Done():
		return "", ctx.Err()
	}
	log.Printf("Retrying OpenCode naming request (attempt 1)")
	return namingAttempt(ctx, rt, req, prompt)
}

// isConnectionError: a request got no HTTP answer (refused, reset, timed
// out). Rust matches reqwest's "error sending request", which every such
// failure prints; Go's http.Client returns them as *url.Error.
func isConnectionError(err error) bool {
	var transport *url.Error
	return errors.As(err, &transport)
}

// namingAttempt is one naming request. 2.x uses the plain one-shot. Rust:
// generate_names_opencode_inner.
func namingAttempt(ctx context.Context, rt *core.Runtime, req backend.NamingRequest, prompt string) (string, error) {
	server, err := acquireServer(rt)
	if err != nil {
		return "", err
	}
	defer releaseServer(rt)
	if server.API == opencodeserver.APIV2 {
		effort := ""
		if req.ReasoningEffort != nil {
			effort = *req.ReasoningEffort
		}
		return oneShotV2(ctx, server, prompt, req.Model, "", req.WorktreePath, effort)
	}
	return namingV1(ctx, server, req, prompt)
}

func namingV1(ctx context.Context, server opencodeserver.Server, req backend.NamingRequest, prompt string) (string, error) {
	baseURL, dir := server.URL, req.WorktreePath
	sessionID, err := v1CreateSession(ctx, v1NamingTimeout, baseURL, dir, "Jean naming "+req.SessionID,
		"OpenCode naming session", "Failed to parse OpenCode naming session response")
	if err != nil {
		return "", err
	}
	provider, modelID, err := v1ResolveSelectedModel(ctx, v1NamingTimeout, baseURL, dir, req.Model)
	if err != nil {
		return "", err
	}

	payload := map[string]any{
		"agent": "plan",
		"model": map[string]any{"providerID": provider, "modelID": modelID},
		"parts": []map[string]any{{"type": "text", "text": prompt}},
	}
	if req.ReasoningEffort != nil {
		payload["reasoning_effort"] = *req.ReasoningEffort
	}
	msgURL := v1Query(v1URL(baseURL, "session", sessionID, "message"), dir, true)
	resp, err := v1Send(ctx, v1NamingTimeout, http.MethodPost, msgURL, payload)
	if err != nil {
		return "", fmt.Errorf("Failed to send OpenCode naming request: %w", err)
	}
	if !resp.ok() {
		return "", fmt.Errorf("OpenCode naming message failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	responseJSON, err := resp.decode()
	if err != nil {
		return "", fmt.Errorf("Failed to parse OpenCode naming response: %v", err)
	}

	// An empty reply is not an error here: the naming parser rejects it.
	var text strings.Builder
	parts, _ := jsonGet(responseJSON, "parts")
	partList, _ := parts.([]any)
	for _, part := range partList {
		if t, _ := jsonStr(part, "type"); t != "text" {
			continue
		}
		if s, ok := jsonStr(part, "text"); ok {
			text.WriteString(s)
		}
	}
	return text.String(), nil
}
