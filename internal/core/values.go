package core

import "time"

// Ptr returns a pointer to a copy of v.
func Ptr[T any](v T) *T { return &v }

// OptionalString is nil for "" and &s otherwise (Rust Option<String>).
func OptionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// NowSecs is the current Unix time in seconds.
func NowSecs() uint64 { return uint64(time.Now().Unix()) }
