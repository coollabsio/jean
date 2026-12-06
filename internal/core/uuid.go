package core

import (
	"crypto/rand"
	"fmt"
)

// NewUUID returns a random version 4 UUID in lowercase hyphenated form, as
// Rust's uuid::Uuid::new_v4().to_string().
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24; it panics instead
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
