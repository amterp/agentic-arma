package check

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type embeddedScript struct {
	field string
	code  string
	line  int
}

type sqmClass struct {
	name    string
	parent  *sqmClass
	trigger bool
}

type candidate struct {
	script  embeddedScript
	class   *sqmClass
	trigger bool
}

func extractScripts(data []byte) ([]embeddedScript, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("mission.sqm is not UTF-8")
	}
	lexer := sqmLexer{source: strings.TrimPrefix(string(data), "\ufeff"), line: 1}
	var class *sqmClass
	var scopes []*sqmClass
	var candidates []candidate
	for {
		token := lexer.take()
		switch {
		case token.kind == endToken:
			if lexer.err != nil {
				return nil, lexer.err
			}
			if len(scopes) > 0 {
				return nil, fmt.Errorf("mission.sqm has unclosed braces")
			}
			return scriptsFromCandidates(candidates), nil
		case token.is(wordToken, "class"):
			name, opens, err := readClass(&lexer, token.line)
			if err != nil {
				return nil, err
			}
			if opens {
				scopes = append(scopes, class)
				class = &sqmClass{name: name, parent: class, trigger: strings.EqualFold(name, "Sensors")}
			}
		case token.is(symbolToken, "{"):
			scopes = append(scopes, class)
		case token.is(symbolToken, "}"):
			if len(scopes) == 0 {
				return nil, fmt.Errorf("mission.sqm:%d has an unmatched brace", token.line)
			}
			class = scopes[len(scopes)-1]
			scopes = scopes[:len(scopes)-1]
		case token.is(symbolToken, "#") && lexer.peek().is(wordToken, "include"):
			return nil, fmt.Errorf("mission.sqm:%d uses an include that may contain embedded script", token.line)
		case token.kind == wordToken:
			if err := extractAssignment(&lexer, class, token, &candidates); err != nil {
				return nil, err
			}
		}
		if len(scopes) > 128 {
			return nil, fmt.Errorf("mission.sqm:%d exceeds 128 levels of nesting", token.line)
		}
	}
}

func readClass(lexer *sqmLexer, line int) (name string, opens bool, err error) {
	identifier := lexer.take()
	if identifier.kind != wordToken {
		return "", false, fmt.Errorf("mission.sqm:%d is missing a class name", line)
	}
	next := lexer.take()
	if next.is(symbolToken, ":") {
		if lexer.take().kind != wordToken {
			return "", false, fmt.Errorf("mission.sqm:%d is missing the parent class name", line)
		}
		next = lexer.take()
	}
	if next.is(symbolToken, ";") {
		return identifier.value, false, nil
	}
	if next.is(symbolToken, "{") {
		return identifier.value, true, nil
	}
	return "", false, fmt.Errorf("mission.sqm:%d is missing a class body", line)
}

func extractAssignment(lexer *sqmLexer, class *sqmClass, key sqmToken, candidates *[]candidate) error {
	triggerField := false
	switch strings.ToLower(key.value) {
	case "datatype":
		if class != nil && lexer.peek().is(symbolToken, "=") {
			lexer.take()
			if lexer.peek().is(stringToken, "trigger") {
				class.trigger = true
			}
		}
		return nil
	case "init", "expcond", "expactiv", "expdesactiv":
	case "condition", "onactivation", "ondeactivation":
		triggerField = true
	default:
		return nil
	}
	if !lexer.peek().is(symbolToken, "=") {
		return nil
	}
	lexer.take()
	value := lexer.take()
	if value.kind != stringToken {
		return fmt.Errorf("mission.sqm:%d %s must be a string for offline checking", key.line, key.value)
	}
	var code strings.Builder
	code.WriteString(value.value)
	for lexer.peek().is(symbolToken, `\n`) || lexer.peek().kind == stringToken {
		if lexer.peek().is(symbolToken, `\n`) {
			lexer.take()
			code.WriteByte('\n')
		}
		part := lexer.take()
		if part.kind != stringToken {
			return fmt.Errorf("mission.sqm:%d %s is missing a string after the join", key.line, key.value)
		}
		code.WriteString(part.value)
	}
	if !lexer.take().is(symbolToken, ";") {
		return fmt.Errorf("mission.sqm:%d %s is missing its terminator", key.line, key.value)
	}
	if strings.TrimSpace(code.String()) != "" {
		*candidates = append(*candidates, candidate{
			script: embeddedScript{field: key.value, code: code.String(), line: key.line},
			class:  class, trigger: triggerField,
		})
	}
	return nil
}

func scriptsFromCandidates(candidates []candidate) []embeddedScript {
	var scripts []embeddedScript
	for _, item := range candidates {
		script := item.script
		trigger := false
		for class := item.class; class != nil; class = class.parent {
			script.field = class.name + "." + script.field
			trigger = trigger || class.trigger
		}
		if !item.trigger || trigger {
			scripts = append(scripts, script)
		}
	}
	return scripts
}

type sqmTokenKind uint8

const (
	endToken sqmTokenKind = iota
	wordToken
	stringToken
	symbolToken
)

type sqmToken struct {
	kind  sqmTokenKind
	value string
	line  int
}

func (token sqmToken) is(kind sqmTokenKind, value string) bool {
	return token.kind == kind && strings.EqualFold(token.value, value)
}

type sqmLexer struct {
	source  string
	line    int
	pending *sqmToken
	err     error
}

func (lexer *sqmLexer) peek() sqmToken {
	if lexer.pending == nil {
		token := lexer.next()
		lexer.pending = &token
	}
	return *lexer.pending
}

func (lexer *sqmLexer) take() sqmToken {
	token := lexer.peek()
	lexer.pending = nil
	return token
}

func (lexer *sqmLexer) next() sqmToken {
	for lexer.source != "" {
		start := lexer.line
		first := lexer.source[0]
		switch {
		case first == ' ' || first == '\t' || first == '\r' || first == '\n':
			lexer.consume(1)
		case strings.HasPrefix(lexer.source, "//"):
			end := strings.IndexByte(lexer.source, '\n')
			if end < 0 {
				end = len(lexer.source)
			}
			lexer.consume(end)
		case strings.HasPrefix(lexer.source, "/*"):
			end := strings.Index(lexer.source[2:], "*/")
			if end < 0 {
				return lexer.fail("unterminated comment")
			}
			lexer.consume(end + 4)
		case first == '"' || first == '\'':
			return lexer.readString(first)
		case isWordByte(first):
			n := 1
			for n < len(lexer.source) && isWordByte(lexer.source[n]) {
				n++
			}
			return sqmToken{wordToken, lexer.consume(n), start}
		case strings.HasPrefix(lexer.source, `\n`):
			return sqmToken{symbolToken, lexer.consume(2), start}
		default:
			return sqmToken{symbolToken, lexer.consume(1), start}
		}
	}
	return sqmToken{line: lexer.line}
}

func (lexer *sqmLexer) consume(n int) string {
	text := lexer.source[:n]
	lexer.source = lexer.source[n:]
	lexer.line += strings.Count(text, "\n")
	return text
}

func (lexer *sqmLexer) readString(quote byte) sqmToken {
	line := lexer.line
	for i := 1; i < len(lexer.source); i++ {
		if lexer.source[i] != quote {
			continue
		}
		if i+1 < len(lexer.source) && lexer.source[i+1] == quote {
			i++
			continue
		}
		text := lexer.consume(i + 1)[1:i]
		return sqmToken{stringToken, strings.ReplaceAll(text, strings.Repeat(string(quote), 2), string(quote)), line}
	}
	return lexer.fail("unterminated string")
}

func (lexer *sqmLexer) fail(message string) sqmToken {
	lexer.err = fmt.Errorf("mission.sqm:%d has an %s", lexer.line, message)
	lexer.source = ""
	return sqmToken{line: lexer.line}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= utf8.RuneSelf
}
