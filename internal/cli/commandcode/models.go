package commandcode

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Parsing of `cmd --list-models`, which prints a human table, not JSON.

type ModelInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

const modelTokenTrim = "`\"',|*"

func isModelToken(token string) bool {
	token = strings.Trim(token, modelTokenTrim)
	if token == "" ||
		strings.HasPrefix(token, "-") ||
		strings.HasPrefix(token, "http://") ||
		strings.HasPrefix(token, "https://") ||
		strings.Contains(token, ":") ||
		strings.Count(token, "/") > 1 ||
		token == "cmd" {
		return false
	}
	for _, word := range []string{"model", "id", "name", "provider", "best", "for", "default"} {
		if strings.EqualFold(token, word) {
			return false
		}
	}
	provider, model, hasSlash := strings.Cut(token, "/")
	return (hasSlash && provider != "" && model != "") ||
		strings.HasPrefix(token, "claude-") ||
		strings.HasPrefix(token, "gpt-") ||
		strings.HasPrefix(token, "antigravity-") ||
		strings.Contains(asciiLower(token), "kimi-")
}

var modelWordNames = map[string]string{
	"claude": "Claude", "gpt": "GPT", "glm": "GLM", "kimi": "Kimi", "codex": "Codex",
	"sonnet": "Sonnet", "haiku": "Haiku", "opus": "Opus", "minimax": "MiniMax",
	"qwen": "Qwen", "nvidia": "NVIDIA",
}

func formatModelWord(word string) string {
	lower := asciiLower(word)
	if name, ok := modelWordNames[lower]; ok {
		return name
	}
	switch {
	case strings.HasPrefix(lower, "qwen"):
		return "Qwen" + word[4:]
	case strings.HasPrefix(lower, "kimi"):
		return "Kimi" + word[4:]
	case len(word) <= 3 || strings.ContainsAny(word, "0123456789"):
		return asciiUpper(word)
	}
	first, size := utf8.DecodeRuneInString(word)
	return string(unicode.ToUpper(first)) + strings.ToLower(word[size:])
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func asciiUpper(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, s)
}

func isSingleDigit(s string) bool { return len(s) == 1 && s[0] >= '0' && s[0] <= '9' }

// labelFromModelID turns "provider/claude-sonnet-4-6" into "Claude Sonnet 4.6".
func labelFromModelID(id string) string {
	name := id[strings.LastIndex(id, "/")+1:]
	tokens := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(name))
	var words []string
	for i := 0; i < len(tokens); i++ {
		if isSingleDigit(tokens[i]) && i+1 < len(tokens) && isSingleDigit(tokens[i+1]) {
			words = append(words, tokens[i]+"."+tokens[i+1])
			i++
			continue
		}
		words = append(words, tokens[i])
	}
	for i, word := range words {
		words[i] = formatModelWord(word)
	}
	return strings.Join(words, " ")
}

func parseModelsOutput(output string) []ModelInfo {
	seen := map[string]bool{}
	models := []ModelInfo{}
	for _, rawLine := range strings.Split(stripANSI(output), "\n") {
		line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rawLine), "|-*•"))
		if line == "" {
			continue
		}
		tokens := strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == '|' })
		for _, token := range tokens {
			if !isModelToken(token) {
				continue
			}
			id := strings.Trim(token, modelTokenTrim)
			if key := asciiLower(id); !seen[key] {
				seen[key] = true
				models = append(models, ModelInfo{ID: id, Label: labelFromModelID(id)})
			}
			break
		}
	}
	return models
}
