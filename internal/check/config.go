package check

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

type config struct {
	entries   []configEntry
	hasDelete bool
}

type configEntry struct {
	name   configToken
	class  *config
	parent string
	value  configValue
}

type configValue struct {
	kind configTokenKind
	text string
	// strings are an array's own string items, in order.
	strings []string
}

type configError struct {
	line      int
	message   string
	directive bool
}

var configNumber = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]+|(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)`)

func parseConfig(data []byte) (*config, *configError) {
	if !utf8.Valid(data) {
		return nil, &configError{message: "file is not UTF-8"}
	}
	parser := configParser{configLexer{source: strings.TrimPrefix(string(data), "\ufeff"), line: 1}}
	body, err := parser.body(0)
	return &body, err
}

type configParser struct {
	configLexer
}

func (p *configParser) body(depth int) (config, *configError) {
	if depth > 128 {
		return config{}, p.problem(p.peek(), "config exceeds 128 levels of nesting")
	}
	var result config
	for {
		name := p.take()
		switch {
		case name.kind == endToken && depth == 0 && p.err == nil:
			return result, nil
		case name.is(symbolToken, "}") && depth > 0:
			return result, nil
		case name.is(symbolToken, ";"):
			continue
		case name.kind == wordToken && name.value == "class":
			entry, err := p.class(depth)
			if err != nil {
				return config{}, err
			}
			result.entries = append(result.entries, entry)
		case name.kind == wordToken && name.value == "delete":
			if p.take().kind != wordToken {
				return config{}, p.problem(name, "expected a class name after delete")
			}
			if end := p.take(); !end.is(symbolToken, ";") {
				return config{}, p.problem(end, "expected a semicolon after delete")
			}
			result.hasDelete = true
		case name.kind == wordToken:
			value, err := p.assignment(depth)
			if err != nil {
				return config{}, err
			}
			result.entries = append(result.entries, configEntry{name: name, value: value})
		default:
			return config{}, p.problem(name, "expected a class or property")
		}
	}
}

func (p *configParser) class(depth int) (configEntry, *configError) {
	var entry configEntry
	entry.name = p.take()
	if entry.name.kind != wordToken {
		return entry, p.problem(entry.name, "expected a class name")
	}
	next := p.take()
	if next.is(symbolToken, ":") {
		parent := p.take()
		if parent.kind != wordToken {
			return entry, p.problem(parent, "expected a parent class name")
		}
		entry.parent = parent.value
		next = p.take()
	}
	switch {
	case next.is(symbolToken, ";"):
		return entry, nil
	case next.is(symbolToken, "{"):
		body, err := p.body(depth + 1)
		if err != nil {
			return entry, err
		}
		if end := p.take(); !end.is(symbolToken, ";") {
			return entry, p.problem(end, "expected a semicolon after the class body")
		}
		entry.class = &body
		return entry, nil
	default:
		return entry, p.problem(next, "expected a class body or semicolon")
	}
}

func (p *configParser) assignment(depth int) (configValue, *configError) {
	token := p.take()
	array := token.is(symbolToken, "[")
	if array {
		if closing := p.take(); !closing.is(symbolToken, "]") {
			return configValue{}, p.problem(closing, "expected a closing bracket")
		}
		token = p.take()
		if token.is(symbolToken, "+") || token.is(symbolToken, "-") {
			token = p.take()
		}
	}
	if !token.is(symbolToken, "=") {
		return configValue{}, p.problem(token, "expected = after the property name")
	}
	value, err := p.value(depth, array)
	if err != nil {
		return configValue{}, err
	}
	if end := p.take(); !end.is(symbolToken, ";") {
		return configValue{}, p.problem(end, "expected a semicolon after the property value")
	}
	return value, nil
}

func (p *configParser) value(depth int, array bool) (configValue, *configError) {
	token := p.take()
	switch {
	case token.is(symbolToken, "{") && array:
		items, err := p.array(depth + 1)
		return configValue{kind: symbolToken, strings: items}, err
	case !array && token.kind == stringToken:
		var value strings.Builder
		value.WriteString(token.value)
		for p.peek().is(symbolToken, `\n`) || p.peek().kind == stringToken {
			if p.peek().is(symbolToken, `\n`) {
				p.take()
				value.WriteByte('\n')
			}
			part := p.take()
			if part.kind != stringToken {
				return configValue{}, p.problem(part, "expected a string after the join")
			}
			value.WriteString(part.value)
		}
		return configValue{kind: stringToken, text: value.String()}, nil
	case !array && token.kind == wordToken && !isMathWord(token.value):
		return configValue{kind: wordToken, text: token.value}, nil
	case !array && (token.kind == numberToken || token.kind == wordToken ||
		token.is(symbolToken, "(") || token.is(symbolToken, "+") || token.is(symbolToken, "-")):
		return p.number(token, depth)
	case array:
		return configValue{}, p.problem(token, "expected an array initializer")
	default:
		return configValue{}, p.problem(token, "expected a property value")
	}
}

func (p *configParser) number(first configToken, depth int) (configValue, *configError) {
	value, err := p.numberOperand(first, depth)
	if err != nil {
		return configValue{}, err
	}
	for token := p.peek(); token.kind == symbolToken && strings.Contains("+-*/%^", token.value); token = p.peek() {
		p.take()
		if _, err := p.numberOperand(p.take(), depth); err != nil {
			return configValue{}, err
		}
		value = configValue{kind: symbolToken}
	}
	return value, nil
}

func (p *configParser) numberOperand(first configToken, depth int) (configValue, *configError) {
	if depth > 128 {
		return configValue{}, p.problem(first, "config exceeds 128 levels of nesting")
	}
	switch {
	case first.kind == numberToken:
		return configValue{kind: numberToken, text: first.value}, nil
	case first.is(symbolToken, "+") || first.is(symbolToken, "-"):
		operand, err := p.numberOperand(p.take(), depth+1)
		if operand.kind == numberToken {
			if strings.HasPrefix(operand.text, "+") || strings.HasPrefix(operand.text, "-") {
				operand = configValue{kind: symbolToken}
			} else {
				operand.text = first.value + operand.text
			}
		}
		return operand, err
	case first.is(wordToken, "pi"):
		return configValue{kind: symbolToken}, nil
	case first.kind == wordToken && isMathWord(first.value):
		open := p.take()
		if !open.is(symbolToken, "(") {
			return configValue{}, p.problem(open, "expected an opening parenthesis")
		}
		return p.numberOperand(open, depth+1)
	case first.is(symbolToken, "("):
		if _, err := p.number(p.take(), depth+1); err != nil {
			return configValue{}, err
		}
		if end := p.take(); !end.is(symbolToken, ")") {
			return configValue{}, p.problem(end, "expected a closing parenthesis")
		}
		return configValue{kind: symbolToken}, nil
	default:
		return configValue{}, p.problem(first, "expected a number")
	}
}

func isMathWord(word string) bool {
	switch strings.ToLower(word) {
	case "pi", "sin", "cos", "tan", "tg", "asin", "acos", "atan", "atg", "rad", "deg":
		return true
	default:
		return false
	}
}

func (p *configParser) array(depth int) ([]string, *configError) {
	if depth > 128 {
		return nil, p.problem(p.peek(), "config exceeds 128 levels of nesting")
	}
	var items []string
	for !p.peek().is(symbolToken, "}") {
		item, err := p.value(depth, p.peek().is(symbolToken, "{"))
		if err != nil {
			return nil, err
		}
		if item.kind == stringToken {
			items = append(items, item.text)
		}
		if p.peek().is(symbolToken, "}") {
			break
		}
		if separator := p.take(); !separator.is(symbolToken, ",") {
			return nil, p.problem(separator, "expected a comma or closing brace in the array")
		}
	}
	p.take()
	return items, nil
}

func (p *configParser) problem(token configToken, message string) *configError {
	if p.err != nil {
		return p.err
	}
	if token.is(symbolToken, "#") {
		return &configError{line: token.line, message: "uses a config directive", directive: true}
	}
	return &configError{line: token.line, message: message}
}

type configTokenKind uint8

const (
	endToken configTokenKind = iota
	wordToken
	numberToken
	stringToken
	symbolToken
)

type configToken struct {
	kind  configTokenKind
	value string
	line  int
}

func (token configToken) is(kind configTokenKind, value string) bool {
	return token.kind == kind && strings.EqualFold(token.value, value)
}

type configLexer struct {
	source  string
	line    int
	pending *configToken
	err     *configError
}

func (lexer *configLexer) peek() configToken {
	if lexer.pending == nil {
		token := lexer.next()
		lexer.pending = &token
	}
	return *lexer.pending
}

func (lexer *configLexer) take() configToken {
	token := lexer.peek()
	lexer.pending = nil
	return token
}

func (lexer *configLexer) next() configToken {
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
		case first == '.' || first >= '0' && first <= '9':
			if number := configNumber.FindString(lexer.source); number != "" {
				return configToken{numberToken, lexer.consume(len(number)), start}
			}
			return configToken{symbolToken, lexer.consume(1), start}
		case isWordByte(first):
			n := 1
			for n < len(lexer.source) && isWordByte(lexer.source[n]) {
				n++
			}
			return configToken{wordToken, lexer.consume(n), start}
		case strings.HasPrefix(lexer.source, `\n`):
			return configToken{symbolToken, lexer.consume(2), start}
		default:
			return configToken{symbolToken, lexer.consume(1), start}
		}
	}
	return configToken{line: lexer.line}
}

func (lexer *configLexer) consume(n int) string {
	text := lexer.source[:n]
	lexer.source = lexer.source[n:]
	lexer.line += strings.Count(text, "\n")
	return text
}

func (lexer *configLexer) readString(quote byte) configToken {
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
		return configToken{stringToken, strings.ReplaceAll(text, strings.Repeat(string(quote), 2), string(quote)), line}
	}
	return lexer.fail("unterminated string")
}

func (lexer *configLexer) fail(message string) configToken {
	lexer.err = &configError{line: lexer.line, message: message}
	lexer.source = ""
	return configToken{line: lexer.line}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= utf8.RuneSelf
}
