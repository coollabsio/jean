package terminal

import (
	"testing"
)

func TestDecodeStreamCarriesASplitCharacterIntoTheNextRead(t *testing.T) {
	euro := []byte("€") // e2 82 ac
	text, carry := decodeStream(append([]byte("price "), euro[:2]...))
	if text != "price " || string(carry) != string(euro[:2]) {
		t.Fatalf("first read: %q carry %x", text, carry)
	}
	text, carry = decodeStream(append(carry, append(euro[2:], " 5"...)...))
	if text != "€ 5" || carry != nil {
		t.Fatalf("second read: %q carry %x", text, carry)
	}
}

// Invalid bytes become one U+FFFD per maximal invalid subpart, as in Rust's
// String::from_utf8_lossy.
func TestDecodeStreamReplacesInvalidSequencesLikeRust(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		want string
	}{
		{[]byte{'a', 0xff, 'b'}, "a\uFFFDb"},
		{[]byte{0xe2, 0x82, 'A'}, "\uFFFDA"},             // truncated 3-byte prefix: one
		{[]byte{0xc0, 0x80}, "\uFFFD\uFFFD"},             // overlong lead: one per byte
		{[]byte{0xed, 0xa0, 0x80}, "\uFFFD\uFFFD\uFFFD"}, // surrogate
		{[]byte{0xf0, 0x9f, 0x98, 0x80, 0x80}, "😀\uFFFD"},
	} {
		text, carry := decodeStream(c.in)
		if text != c.want || carry != nil {
			t.Errorf("decodeStream(%x) = %q carry %x, want %q", c.in, text, carry, c.want)
		}
	}
}
