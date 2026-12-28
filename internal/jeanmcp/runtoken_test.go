package jeanmcp

import "testing"

func TestRunTokenRoundTrip(t *testing.T) {
	secret, hash := NewRunSecret()
	if len(secret) != 43 || hash != RunSecretHash(secret) || len(hash) != 64 {
		t.Fatalf("secret %q hash %q", secret, hash)
	}
	sessionID, runID, got, ok := ParseRunToken(RunToken("sess.with.dots", "run-1", secret))
	if !ok || sessionID != "sess.with.dots" || runID != "run-1" || got != secret {
		t.Fatalf("parse = %q %q %q %v", sessionID, runID, got, ok)
	}
	for _, token := range []string{"", secret, "jr1.", "jr1.s.r.", "jr1..r.x", "jr1.s..x", "jr1.r.x", "jr2.s.r.x"} {
		if _, _, _, ok := ParseRunToken(token); ok {
			t.Errorf("%q parsed as a run token", token)
		}
	}
}
