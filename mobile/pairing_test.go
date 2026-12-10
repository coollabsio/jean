package main

import "testing"

func TestPairingKeepsOnlyPairLinksUntilTaken(t *testing.T) {
	var p pairing
	if p.offer("https://example.com/?token=x") {
		t.Fatal("offer accepted a link that is not a pairing link")
	}
	if got := p.take(); got != "" {
		t.Fatalf("take = %q, want empty", got)
	}
	link := "jean://pair?url=http%3A%2F%2F100.64.0.2%3A3456&token=abc"
	if !p.offer("  " + link + "\n") {
		t.Fatal("offer refused a pairing link")
	}
	if got := p.take(); got != link {
		t.Fatalf("take = %q, want %q", got, link)
	}
	if got := p.take(); got != "" {
		t.Fatalf("second take = %q, want empty", got)
	}
}
