package proc

import (
	"errors"
	"strings"
)

var errMissingClosingQuote = errors.New("missing closing quote")

// splitShellWords is shell_words::split (crate shell-words 1.1): POSIX-like
// word splitting with single quotes, double quotes, backslash escapes and
// `#` comments. Delimiters are space, tab and newline.
func splitShellWords(s string) ([]string, error) {
	const (
		delimiter = iota
		backslash
		unquoted
		unquotedBackslash
		singleQuoted
		doubleQuoted
		doubleQuotedBackslash
		comment
	)
	var (
		words []string
		word  strings.Builder
		state = delimiter
	)
	flush := func() {
		words = append(words, word.String())
		word.Reset()
	}
	for _, c := range s {
		switch state {
		case delimiter:
			switch c {
			case '\'':
				state = singleQuoted
			case '"':
				state = doubleQuoted
			case '\\':
				state = backslash
			case '\t', ' ', '\n':
			case '#':
				state = comment
			default:
				word.WriteRune(c)
				state = unquoted
			}
		case backslash:
			if c == '\n' {
				state = delimiter
			} else {
				word.WriteRune(c)
				state = unquoted
			}
		case unquoted:
			switch c {
			case '\'':
				state = singleQuoted
			case '"':
				state = doubleQuoted
			case '\\':
				state = unquotedBackslash
			case '\t', ' ', '\n':
				flush()
				state = delimiter
			default:
				word.WriteRune(c)
			}
		case unquotedBackslash:
			if c != '\n' {
				word.WriteRune(c)
			}
			state = unquoted
		case singleQuoted:
			if c == '\'' {
				state = unquoted
			} else {
				word.WriteRune(c)
			}
		case doubleQuoted:
			switch c {
			case '"':
				state = unquoted
			case '\\':
				state = doubleQuotedBackslash
			default:
				word.WriteRune(c)
			}
		case doubleQuotedBackslash:
			switch c {
			case '\n':
			case '$', '`', '"', '\\':
				word.WriteRune(c)
			default:
				word.WriteRune('\\')
				word.WriteRune(c)
			}
			state = doubleQuoted
		case comment:
			if c == '\n' {
				state = delimiter
			}
		}
	}
	switch state {
	case backslash, unquotedBackslash:
		word.WriteRune('\\')
		flush()
	case unquoted:
		flush()
	case singleQuoted, doubleQuoted, doubleQuotedBackslash:
		return nil, errMissingClosingQuote
	}
	return words, nil
}
