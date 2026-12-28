package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/opencodeserver"
)

// HTTP client for the OpenCode 2.x API (/api/*).

// v2Transport skips proxies: the server is local.
var v2Transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}()

type v2Client struct {
	server opencodeserver.Server
	http   *http.Client
}

func newV2Client(server opencodeserver.Server, timeout time.Duration) *v2Client {
	return &v2Client{server: server, http: &http.Client{Timeout: timeout, Transport: v2Transport}}
}

// v2Path joins literal path pieces and ids, which alternate starting with a
// literal; each id is path-escaped.
func v2Path(segments ...string) string {
	var sb strings.Builder
	for i, s := range segments {
		if i%2 == 1 {
			s = url.PathEscape(s)
		}
		sb.WriteString(s)
	}
	return sb.String()
}

// parseV2Response reads a 2.x response. Success bodies are {"data": ...} or
// empty (204); errors are {"_tag": "SessionNotFoundError", "message": "..."}.
func parseV2Response(status int, body string) (any, error) {
	parsed, parseErr := parseJSON([]byte(body))
	if status >= 200 && status < 300 {
		if parseErr != nil {
			return nil, nil
		}
		data, _ := jsonGet(parsed, "data")
		return data, nil
	}
	var detail string
	if message, ok := jsonStr(parsed, "message"); parseErr == nil && ok {
		detail = message
		if tag, ok := jsonStr(parsed, "_tag"); ok {
			detail = tag + ": " + message
		}
	} else {
		detail = truncateChars(body, 500)
	}
	return nil, fmt.Errorf("status=%d, %s", status, detail)
}

func truncateChars(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// compactJSON is the compact JSON text of a value (sorted keys).
func compactJSON(v any) string { return string(toValue(v)) }

func (c *v2Client) newRequest(method, path string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.server.URL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.server.Authorize(req)
	return req, nil
}

// send performs the request and parses the reply.
func (c *v2Client) send(req *http.Request) (any, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(resp.Body)
	return parseV2Response(resp.StatusCode, string(text))
}

func (c *v2Client) call(method, path string, body any) (any, error) {
	req, err := c.newRequest(method, path, body)
	if err == nil {
		var data any
		if data, err = c.send(req); err == nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("OpenCode %s %s failed: %w", method, path, err)
}

func (c *v2Client) list(path string) ([]any, error) {
	data, err := c.call(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	items, ok := data.([]any)
	if !ok {
		return nil, fmt.Errorf("OpenCode %s is not a list: %s", path, compactJSON(data))
	}
	return items, nil
}

// createSession returns the new session id.
func (c *v2Client) createSession(body map[string]any) (string, error) {
	data, err := c.call(http.MethodPost, "/api/session", body)
	if err != nil {
		return "", err
	}
	id, ok := jsonStr(data, "id")
	if !ok {
		return "", fmt.Errorf("OpenCode session create response has no data.id: %s", compactJSON(data))
	}
	return id, nil
}

func (c *v2Client) setModel(sessionID string, m map[string]any) error {
	_, err := c.call(http.MethodPost, v2Path("/api/session/", sessionID, "/model"), map[string]any{"model": m})
	return err
}

func (c *v2Client) setAgent(sessionID, agent string) error {
	_, err := c.call(http.MethodPost, v2Path("/api/session/", sessionID, "/agent"), map[string]any{"agent": agent})
	return err
}

func (c *v2Client) setPermissions(sessionID string, rules []v2PermissionRule) error {
	_, err := c.call(http.MethodPatch, v2Path("/api/session/", sessionID), map[string]any{"permissions": rules})
	return err
}

// setInstructions stores text as a per-session instruction entry (the 2.x
// system prompt).
func (c *v2Client) setInstructions(sessionID, key, text string) error {
	path := v2Path("/api/experimental/session/", sessionID, "/instructions/entries/", key)
	_, err := c.call(http.MethodPut, path, map[string]any{"value": text})
	return err
}

// prompt queues a user message and returns its inbox id (msg_...). Jean's
// image, skill and text-file annotations become attachments or inlined
// text, as on 1.x.
func (c *v2Client) prompt(sessionID, text, delivery string) (string, error) {
	data, err := c.call(http.MethodPost, v2Path("/api/session/", sessionID, "/prompt"), v2PromptBody(prepareParts(text), delivery))
	if err != nil {
		return "", err
	}
	id, ok := jsonStr(data, "id")
	if !ok {
		return "", fmt.Errorf("OpenCode prompt response has no data.id: %s", compactJSON(data))
	}
	return id, nil
}

// history is the newest limit history items, newest first.
func (c *v2Client) history(sessionID string, limit int) ([]any, error) {
	data, err := c.call(http.MethodGet, v2Path("/api/session/", sessionID, fmt.Sprintf("/message?limit=%d", limit)), nil)
	if err != nil {
		return nil, err
	}
	items, ok := data.([]any)
	if !ok {
		return nil, fmt.Errorf("OpenCode message list is not an array: %s", compactJSON(data))
	}
	return items, nil
}

// messages is the session history, newest first.
func (c *v2Client) messages(sessionID string) ([]any, error) { return c.history(sessionID, 50) }

// inbox lists prompts queued in the session and not delivered yet.
func (c *v2Client) inbox(sessionID string) ([]any, error) {
	return c.list(v2Path("/api/session/", sessionID, "/inbox"))
}

// anyActive reports whether the server runs an execution for one of the
// sessions.
func (c *v2Client) anyActive(sessions map[string]bool) (bool, error) {
	data, err := c.call(http.MethodGet, "/api/session/active", nil)
	if err != nil {
		return false, err
	}
	active, ok := data.(map[string]any)
	if !ok {
		return false, fmt.Errorf("OpenCode active session list is not an object: %s", compactJSON(data))
	}
	for session := range sessions {
		if _, running := active[session]; running {
			return true, nil
		}
	}
	return false, nil
}

// stopShell stops a background shell. The server ignores the call without
// the location of the shell.
func (c *v2Client) stopShell(shellID, directory string) error {
	query := url.Values{"location[directory]": {directory}}
	_, err := c.call(http.MethodDelete, v2Path("/api/shell/", shellID)+"?"+query.Encode(), nil)
	return err
}

// pendingPermissions lists the session's permission requests that wait for
// a reply.
func (c *v2Client) pendingPermissions(sessionID string) ([]any, error) {
	return c.list(v2Path("/api/session/", sessionID, "/permission"))
}

// sessionForms lists the session's forms that wait for a reply.
func (c *v2Client) sessionForms(sessionID string) ([]any, error) {
	return c.list(v2Path("/api/session/", sessionID, "/form"))
}

// isIdle reports whether the server runs no execution for the session. The
// wait call returns at once for an idle session and blocks for a busy one,
// so a client timeout means busy. Use a client with a short timeout.
func (c *v2Client) isIdle(sessionID string) (bool, error) {
	path := v2Path("/api/experimental/session/", sessionID, "/wait")
	req, err := c.newRequest(http.MethodPost, path, nil)
	if err == nil {
		if _, err = c.send(req); err == nil {
			return true, nil
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return false, nil
		}
	}
	return false, fmt.Errorf("OpenCode POST %s failed: %v", path, err)
}

func (c *v2Client) interrupt(sessionID string) error {
	_, err := c.call(http.MethodPost, v2Path("/api/session/", sessionID, "/interrupt"), nil)
	return err
}

// replyPermission answers a permission request; message "" sends null.
func (c *v2Client) replyPermission(sessionID, requestID, decision, message string) error {
	var msg any
	if message != "" {
		msg = message
	}
	path := v2Path("/api/session/", sessionID, "/permission/", requestID, "/reply")
	_, err := c.call(http.MethodPost, path, map[string]any{"decision": decision, "message": msg})
	return err
}

// variantsByModel maps each `provider/model` to its variant ids.
func (c *v2Client) variantsByModel(directory string) (map[string][]string, error) {
	models, err := c.list("/api/model?" + url.Values{"location[directory]": {directory}}.Encode())
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(models))
	for _, m := range models {
		ids := []string{}
		items, _ := jsonGet(m, "variants")
		variants, _ := items.([]any)
		for _, v := range variants {
			ids = append(ids, str(v, "id"))
		}
		out[str(m, "providerID")+"/"+str(m, "id")] = ids
	}
	return out, nil
}

// forms lists the pending forms of every session in directory.
func (c *v2Client) forms(directory string) ([]any, error) {
	path := "/api/form?" + url.Values{"location[directory]": {directory}}.Encode()
	req, err := c.newRequest(http.MethodGet, path, nil)
	var data any
	if err == nil {
		data, err = c.send(req)
	}
	if err != nil {
		return nil, fmt.Errorf("OpenCode GET /api/form failed: %v", err)
	}
	items, ok := data.([]any)
	if !ok {
		return nil, fmt.Errorf("OpenCode form list is not an array: %s", compactJSON(data))
	}
	return items, nil
}

func (c *v2Client) replyForm(sessionID, formID string, answer map[string]any) error {
	path := v2Path("/api/session/", sessionID, "/form/", formID, "/reply")
	_, err := c.call(http.MethodPost, path, map[string]any{"answer": answer})
	return err
}

func (c *v2Client) deleteSession(sessionID string) error {
	_, err := c.call(http.MethodDelete, v2Path("/api/session/", sessionID), nil)
	return err
}

func (c *v2Client) cancelForm(sessionID, formID string) error {
	_, err := c.call(http.MethodDelete, v2Path("/api/session/", sessionID, "/form/", formID), nil)
	return err
}

// v2PromptBody is the 2.x prompt body from the 1.x message parts: the text
// part, and file parts as files with their data URI (2.x reads file: and
// data: URIs).
func v2PromptBody(parts []map[string]any, delivery string) map[string]any {
	text := ""
	for _, part := range parts {
		if part["type"] == "text" {
			text, _ = part["text"].(string)
			break
		}
	}
	var files []any
	for _, part := range parts {
		if part["type"] == "file" {
			files = append(files, map[string]any{"uri": part["url"], "name": part["filename"]})
		}
	}
	body := map[string]any{"text": text, "delivery": delivery}
	if len(files) > 0 {
		body["files"] = files
	}
	return body
}
