package terminal

import "strings"

// customShellArgv is the argv of the user's terminal_shell preference, or nil
// when it is unset. Environment variables in the path and args expand
// (%NAME%, $NAME, ${NAME}); unset variables stay as typed. Args split on
// whitespace; single or double quotes group words. Backslashes are literal,
// so Windows paths need no escaping.
func customShellArgv(shell, args *string, lookup func(string) (string, bool)) []string {
	if shell == nil || strings.TrimSpace(*shell) == "" {
		return nil
	}
	argv := []string{expandEnv(strings.TrimSpace(*shell), lookup)}
	if args != nil {
		for _, arg := range splitShellArgs(*args) {
			argv = append(argv, expandEnv(arg, lookup))
		}
	}
	return argv
}

// splitShellArgs splits s on whitespace. Quotes group words and are removed.
func splitShellArgs(s string) []string {
	var out []string
	var cur strings.Builder
	inWord := false
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
}

// expandEnv replaces %NAME%, ${NAME} and $NAME with their values. A
// variable that lookup does not find stays as typed.
func expandEnv(s string, lookup func(string) (string, bool)) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '%':
			if end := strings.IndexByte(s[i+1:], '%'); end > 0 {
				// Windows names may hold "(", as in %ProgramFiles(x86)%.
				name := s[i+1 : i+1+end]
				if v, ok := lookup(name); ok && !strings.ContainsAny(name, " \t") {
					b.WriteString(v)
					i += end + 2
					continue
				}
			}
		case '$':
			if strings.HasPrefix(s[i+1:], "{") {
				if end := strings.IndexByte(s[i+2:], '}'); end > 0 {
					if v, ok := lookupName(s[i+2:i+2+end], lookup); ok {
						b.WriteString(v)
						i += end + 3
						continue
					}
				}
			} else if n := envNameLen(s[i+1:]); n > 0 {
				if v, ok := lookupName(s[i+1:i+1+n], lookup); ok {
					b.WriteString(v)
					i += n + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func lookupName(name string, lookup func(string) (string, bool)) (string, bool) {
	if envNameLen(name) != len(name) {
		return "", false
	}
	return lookup(name)
}

// envNameLen is the length of the variable name ([A-Za-z_][A-Za-z0-9_]*)
// at the start of s.
func envNameLen(s string) int {
	for i, c := range []byte(s) {
		letter := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (i == 0 || c < '0' || c > '9') {
			return i
		}
	}
	return len(s)
}
