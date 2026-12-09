package projects

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"
)

// The digest must give the same answers as the whole-file compare it
// replaced, wherever a read cuts a multi-byte rune.
func TestCheckpointDigestMatchesWholeFileChecks(t *testing.T) {
	for _, content := range []string{
		"",
		"plain\n",
		"héllo wörld €uro 😀\n",
		strings.Repeat("😀", 40_000),
		"cut rune \xe2\x82",
		"bad \xff byte",
		"\x80 lone continuation",
		strings.Repeat("a", 64*1024-1) + "€",
	} {
		for name, r := range map[string]func() ckptDigest{
			"whole":   func() ckptDigest { d, _ := ckptDigestOf(strings.NewReader(content)); return d },
			"by byte": func() ckptDigest { d, _ := ckptDigestOf(iotest.OneByteReader(strings.NewReader(content))); return d },
		} {
			got := r()
			if got.text != utf8.ValidString(content) || got.sum != sha256.Sum256([]byte(content)) {
				t.Errorf("%s read of %.20q: text=%v, want %v; sum match=%v", name, content, got.text, utf8.ValidString(content), got.sum == sha256.Sum256([]byte(content)))
			}
		}
	}
}

func TestCheckpointPrefixKeepsWholeRunes(t *testing.T) {
	// One byte, then 3-byte runes: the limit falls inside a rune.
	long := "a" + strings.Repeat("€", ckptAIReadBytes)
	got, err := ckptPrefix(strings.NewReader(long))
	if err != nil || !utf8.Valid(got) || !bytes.HasPrefix([]byte(long), got) {
		t.Fatalf("prefix is not whole runes of the input: err=%v len=%d", err, len(got))
	}
	if utf8.RuneCount(got) <= ckptAIMaxFileChars {
		t.Fatalf("prefix has %d runes: ckptTruncateForAI would not mark it truncated", utf8.RuneCount(got))
	}
	if short, _ := ckptPrefix(strings.NewReader("short")); string(short) != "short" {
		t.Fatalf("got %q", short)
	}
}
