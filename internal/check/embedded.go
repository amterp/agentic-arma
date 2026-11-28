package check

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func embeddedPreprocessing(code string) string {
	var quote rune
	lineStart := true
	for len(code) > 0 {
		char, width := utf8.DecodeRuneInString(code)
		switch {
		case char == '\n':
			lineStart = true
		case char == ' ' || char == '\t' || char == '\r':
		case quote == 0 && (char == '"' || char == '\''):
			quote = char
			lineStart = false
		case char == quote:
			quote = 0
			lineStart = false
		case quote == 0 && strings.HasPrefix(code, "//"):
			return "a line comment"
		case quote == 0 && strings.HasPrefix(code, "/*"):
			return "a block comment"
		case quote != '"' && char == '#' && lineStart:
			return "a preprocessor directive"
		case quote != '"' && (unicode.IsLetter(char) || char == '_'):
			// HEMTT also expands these names inside single-quoted strings.
			width = strings.IndexFunc(code, func(r rune) bool {
				return !unicode.IsLetter(r) && r != '_' && (r < '0' || r > '9')
			})
			if width < 0 {
				width = len(code)
			}
			word := code[:width]
			switch word {
			case "__LINE__", "__FILE__", "__FILE_NAME__", "__FILE_SHORT__", "__COUNTER__", "__COUNTER_RESET__":
				return "the preprocessor macro " + word
			}
			lineStart = false
		default:
			lineStart = false
		}
		code = code[width:]
	}
	return ""
}
