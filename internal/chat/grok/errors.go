package grok

import (
	"fmt"
	"strings"
)

// Host markers and error text. The detached host ends every turn with one
// terminal line: {"type":"result",...} or {"type":"error",...}, never both
// (writing both left empty completed runs, #580).

func lineType(line string) string {
	value, ok := decodeJSON(line)
	if !ok {
		return ""
	}
	t, _ := getString(value, "type")
	return t
}

// grokResultMarkerIsCancelled: a result/complete line with cancelled:true.
func grokResultMarkerIsCancelled(line string) bool {
	value, ok := decodeJSON(line)
	if !ok {
		return false
	}
	cancelled, _ := get(value, "cancelled").(bool)
	t, _ := getString(value, "type")
	return cancelled && (t == "result" || t == "complete")
}

func grokLineIsCompletionResult(line string) bool {
	t := lineType(line)
	return t == "result" || t == "complete"
}

func grokLineIsErrorMarker(line string) bool { return lineType(line) == "error" }

// extractGrokErrorMessage reads a human message from a Grok/ACP error: a
// string, a JSON-RPC object {code, message, data}, or a nested {error: ...}.
// Rust: extract_grok_error_message.
func extractGrokErrorMessage(errValue any) string {
	if s, ok := errValue.(string); ok {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	if inner, ok := lookup(errValue, "error"); ok {
		_, isObject := inner.(map[string]any)
		_, isString := inner.(string)
		if isObject || isString {
			if nested := extractGrokErrorMessage(inner); nested != "" && nested != "null" {
				return nested
			}
		}
	}
	if message, ok := getString(errValue, "message"); ok {
		if message = strings.TrimSpace(message); message != "" {
			if data, ok := lookup(errValue, "data"); ok {
				var dataText string
				if s, ok := data.(string); ok {
					dataText = strings.TrimSpace(s)
				} else if s, ok := getString(data, "message"); ok {
					dataText = strings.TrimSpace(s)
				} else if data != nil {
					dataText = jsonText(data)
				}
				if dataText != "" && dataText != "null" {
					message = message + ": " + dataText
				}
			}
			if code, ok := asI64(get(errValue, "code")); ok {
				return fmt.Sprintf("[%d] %s", code, message)
			}
			return message
		}
	}
	if rendered := jsonText(errValue); rendered != "null" && rendered != "" {
		return rendered
	}
	return "Unknown Grok error"
}

// formatGrokUserError turns a raw Grok error into the text users see, with
// guidance for rate limits and auth. Idempotent. Rust: format_grok_user_error.
func formatGrokUserError(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "Grok error: unknown failure"
	}
	if strings.HasPrefix(trimmed, "Grok rate/usage limit reached") ||
		strings.HasPrefix(trimmed, "Grok authentication failed") ||
		strings.HasPrefix(trimmed, "Grok error:") {
		return trimmed
	}
	lower := asciiLower(trimmed)
	containsAny := func(needles ...string) bool {
		for _, n := range needles {
			if strings.Contains(lower, n) {
				return true
			}
		}
		return false
	}
	if containsAny("rate limit", "ratelimit", "rate_limit", "too many requests", "resource_exhausted",
		"resource exhausted", "quota", "usage limit", "limit exceeded", "limit reached", `"code":429`,
		"status code 429", " http 429", " 429 ") ||
		strings.HasPrefix(lower, "[429]") || strings.HasPrefix(lower, "429 ") {
		return "Grok rate/usage limit reached. Wait for the limit to reset or check usage in Settings, then try again.\n\nDetails: " + trimmed
	}
	if containsAny("not authenticated", "unauthenticated", "unauthorized", "401 unauthorized", "invalid api key",
		"invalid_api_key", "xai_api_key", "run `grok login`", "run grok login", "please log in", "please login") {
		return "Grok authentication failed. Run `grok login` or set XAI_API_KEY in Settings.\n\nDetails: " + trimmed
	}
	if strings.HasPrefix(trimmed, "Grok ") {
		return trimmed
	}
	return "Grok error: " + trimmed
}

// asciiLower is Rust's to_ascii_lowercase.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// grokHostTerminalMarker is the host's last line: an error marker when the
// prompt failed (promptError non-nil), else the result marker.
func grokHostTerminalMarker(sessionID string, promptError any, failed bool) map[string]any {
	if failed {
		return map[string]any{"type": "error", "error": promptError, "session_id": sessionID}
	}
	return map[string]any{"type": "result", "session_id": sessionID}
}

func grokHostCancelledMarker(sessionID string) map[string]any {
	return map[string]any{"type": "result", "session_id": sessionID, "cancelled": true}
}
