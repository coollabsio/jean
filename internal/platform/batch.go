package platform

import (
	"errors"
	"strings"
	"unicode"
)

var errBatchArgs = errors.New("batch file arguments are invalid")

// makeBatCommandLine builds the cmd.exe command line that runs the batch file
// script with args, escaped the way Rust's std does for .bat/.cmd programs:
// `cmd.exe /e:ON /v:OFF /d /c ""<script>" args..."`. Go's os/exec has no
// batch escaping, so without this `1.0.0&calc` in an argument would run calc.
func makeBatCommandLine(script string, args []string) (string, error) {
	if strings.Contains(script, `"`) || strings.HasSuffix(script, `\`) {
		return "", errors.New("Windows file names may not contain `\"` or end with `\\`")
	}
	var b strings.Builder
	b.WriteString(`cmd.exe /e:ON /v:OFF /d /c ""`)
	b.WriteString(script)
	b.WriteByte('"')
	for _, arg := range args {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return "", errBatchArgs
		}
		b.WriteByte(' ')
		appendBatArg(&b, arg)
	}
	b.WriteByte('"')
	return b.String(), nil
}

func appendBatArg(b *strings.Builder, arg string) {
	// Empty arguments must be quoted to survive; a trailing backslash would
	// escape the closing quote of usage such as "%~2".
	quote := arg == "" || strings.HasSuffix(arg, `\`)
	for _, r := range arg {
		asciiNeedsQuotes := r < 0x80 && !isASCIIAlnum(r) && !strings.ContainsRune(`#$*+-./:?@\_`, r)
		if asciiNeedsQuotes || unicode.IsControl(r) {
			quote = true
		}
	}
	if quote {
		b.WriteByte('"')
	}
	backslashes := 0
	for _, r := range arg {
		if r == '\\' {
			backslashes++
		} else {
			switch r {
			case '"':
				// Double the backslashes before an internal quote, then
				// double the quote.
				b.WriteString(strings.Repeat(`\`, backslashes))
				b.WriteByte('"')
			case '%':
				// %%cd:~,% expands to nothing and stops %VAR% expansion.
				b.WriteString("%%cd:~,")
			}
			backslashes = 0
		}
		b.WriteRune(r)
	}
	if quote {
		b.WriteString(strings.Repeat(`\`, backslashes))
		b.WriteByte('"')
	}
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
