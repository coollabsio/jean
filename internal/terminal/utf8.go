package terminal

import (
	"strings"
	"unicode/utf8"
)

// decodeStream decodes one PTY read. A read can split a multi-byte character
// at the buffer boundary, so an incomplete character at the end comes back
// as carry for the next read instead of turning into U+FFFD. Invalid bytes
// become one U+FFFD per maximal invalid subpart, like Rust's
// String::from_utf8_lossy (Go's per-byte replacement differs).
func decodeStream(buf []byte) (text string, carry []byte) {
	if utf8.Valid(buf) {
		return string(buf), nil
	}
	var out strings.Builder
	out.Grow(len(buf))
	for i := 0; i < len(buf); {
		if buf[i] < utf8.RuneSelf {
			out.WriteByte(buf[i])
			i++
			continue
		}
		size, status := sequenceAt(buf[i:])
		switch status {
		case seqValid:
			out.Write(buf[i : i+size])
		case seqTruncated:
			return out.String(), buf[i:]
		case seqInvalid:
			out.WriteRune(utf8.RuneError)
		}
		i += size
	}
	return out.String(), nil
}

// expectedLength is the encoded length a lead byte announces, or 0 when it
// cannot start a character.
func expectedLength(b byte) int {
	switch {
	case b >= 0xC2 && b <= 0xDF:
		return 2
	case b >= 0xE0 && b <= 0xEF:
		return 3
	case b >= 0xF0 && b <= 0xF4:
		return 4
	}
	return 0
}

type seqStatus int

const (
	seqValid     seqStatus = iota
	seqInvalid             // size is the maximal invalid subpart (>= 1)
	seqTruncated           // a valid prefix that runs to the end of the input
)

// sequenceAt checks the character starting at b[0], a non-ASCII byte.
func sequenceAt(b []byte) (int, seqStatus) {
	n := expectedLength(b[0])
	if n == 0 {
		return 1, seqInvalid
	}
	// Allowed range of the second byte (Unicode Table 3-7).
	lo, hi := byte(0x80), byte(0xBF)
	switch b[0] {
	case 0xE0:
		lo = 0xA0
	case 0xED:
		hi = 0x9F
	case 0xF0:
		lo = 0x90
	case 0xF4:
		hi = 0x8F
	}
	for k := 1; k < n; k++ {
		if k >= len(b) {
			return k, seqTruncated
		}
		if k > 1 {
			lo, hi = 0x80, 0xBF
		}
		if b[k] < lo || b[k] > hi {
			return k, seqInvalid
		}
	}
	return n, seqValid
}
