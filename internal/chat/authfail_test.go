package chat

import "testing"

// Rust: chat/auth_failure.rs tests.

func TestDetectsCLIAuthErrors(t *testing.T) {
	for _, message := range []string{
		"Not logged in · Please run /login",
		"Claude is not authenticated.",
		"/login isn't available in this environment",
	} {
		if !isCLIAuthError(message) {
			t.Errorf("isCLIAuthError(%q) = false, want true", message)
		}
	}
}

func TestIgnoresOtherProviderErrors(t *testing.T) {
	for _, message := range []string{
		"Claude AI usage limit reached",
		"API Error: 529 overloaded",
	} {
		if isCLIAuthError(message) {
			t.Errorf("isCLIAuthError(%q) = true, want false", message)
		}
	}
}

func TestTakeAuthFailureClearsTheEntry(t *testing.T) {
	authFailedMu.Lock()
	authFailedSessions["s-take"] = true
	authFailedMu.Unlock()

	if !takeAuthFailure("s-take") {
		t.Fatal("first take = false, want true")
	}
	if takeAuthFailure("s-take") {
		t.Fatal("second take = true, want false")
	}
}
