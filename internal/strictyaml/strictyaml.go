// Package strictyaml reads YAML files written by hand, trusting nothing YAML
// would guess. It walks the node tree and checks each value by the text the
// author wrote, because a value YAML reads differently from how it looks (010
// as 8, yes as true, an alias as a copy of something elsewhere) would
// otherwise become a file the author did not write. Every problem is kept,
// with its line, so the author can fix them all in one pass.
package strictyaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Problem is one thing wrong with a file, worded so its author can fix it.
type Problem struct {
	Line    int
	Message string
}

func (p Problem) String() string {
	if p.Line == 0 {
		return p.Message
	}
	return fmt.Sprintf("line %d: %s", p.Line, p.Message)
}

var (
	decimal       = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
	yamlErrorLine = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)
)

// Parser collects the problems found while reading one file.
type Parser struct{ Problems []Problem }

// Sorted returns the problems in file order.
func (p *Parser) Sorted() []Problem {
	slices.SortStableFunc(p.Problems, func(a, b Problem) int { return a.Line - b.Line })
	return p.Problems
}

// Problemf records a problem at the node's line, or with no line for a nil node.
func (p *Parser) Problemf(node *yaml.Node, format string, args ...any) {
	line := 0
	if node != nil {
		line = node.Line
	}
	p.Problems = append(p.Problems, Problem{line, fmt.Sprintf(format, args...)})
}

// Document returns the root node of a file holding exactly one YAML document.
// emptyFix and secondFix finish the messages for an empty file and a second
// document, in the file format's own words.
func (p *Parser) Document(data []byte, emptyFix, secondFix string) *yaml.Node {
	if !utf8.Valid(data) {
		p.Problemf(nil, "the file is not valid UTF-8.")
		return nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		if errors.Is(err, io.EOF) {
			p.Problemf(nil, "the file is empty. %s", emptyFix)
			return nil
		}
		p.yamlError(err)
		return nil
	}
	var second yaml.Node
	if err := decoder.Decode(&second); !errors.Is(err, io.EOF) {
		if err != nil {
			p.yamlError(err)
		} else {
			p.Problemf(&second, "the file holds a second YAML document. %s", secondFix)
		}
		return nil
	}
	if len(document.Content) != 1 {
		p.Problemf(nil, "the file is empty. %s", emptyFix)
		return nil
	}
	return document.Content[0]
}

func (p *Parser) yamlError(err error) {
	if match := yamlErrorLine.FindStringSubmatch(err.Error()); match != nil {
		line, _ := strconv.Atoi(match[1])
		p.Problems = append(p.Problems, Problem{line, "the file is not valid YAML: " + match[2] + "."})
		return
	}
	p.Problems = append(p.Problems, Problem{0, "the file is not valid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ") + "."})
}

// Usable rejects the YAML features that make a value mean something other
// than the text at that line.
func (p *Parser) Usable(node *yaml.Node, what string) bool {
	switch {
	case node.Kind == yaml.AliasNode:
		p.Problemf(node, "`%s` is a YAML alias (`*%s`). Write the value out.", what, node.Value)
	case node.Anchor != "":
		p.Problemf(node, "`%s` carries a YAML anchor (`&%s`). Remove it.", what, node.Anchor)
	case node.Style&yaml.TaggedStyle != 0:
		p.Problemf(node, "`%s` carries a YAML tag (`%s`). Remove it.", what, node.Tag)
	default:
		return true
	}
	return false
}

// Mapping reads a mapping whose keys must all be among known, each once.
func (p *Parser) Mapping(node *yaml.Node, what string, known []string) (map[string]*yaml.Node, bool) {
	if !p.Usable(node, what) {
		return nil, false
	}
	if node.Kind != yaml.MappingNode {
		p.Problemf(node, "%s must be a set of `field: value` lines with these fields: %s.", what, strings.Join(known, ", "))
		return nil, false
	}
	fields := map[string]*yaml.Node{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch {
		case key.Kind != yaml.ScalarNode || key.Anchor != "" || key.Style&yaml.TaggedStyle != 0 || !slices.Contains(known, key.Value):
			p.Problemf(key, "unknown field %q in %s. The fields are: %s.", key.Value, what, strings.Join(known, ", "))
		case fields[key.Value] != nil:
			p.Problemf(key, "the field `%s` appears twice. Keep one.", key.Value)
		default:
			fields[key.Value] = value
		}
	}
	return fields, true
}

// Required returns a field that must be present.
func (p *Parser) Required(parent *yaml.Node, fields map[string]*yaml.Node, name, fix string) (*yaml.Node, bool) {
	node, found := fields[name]
	if !found {
		p.Problemf(parent, "`%s` is missing. %s", name, fix)
	}
	return node, found
}

// Plain reports whether the node is an unquoted one-line scalar.
func (p *Parser) Plain(node *yaml.Node, what string) bool {
	if !p.Usable(node, what) {
		return false
	}
	return node.Kind == yaml.ScalarNode && node.Style == 0
}

// Number accepts one spelling, plain decimal digits, because YAML would read
// 010 as 8 and accept .inf. A maximum of 0 means no maximum.
func (p *Parser) Number(node *yaml.Node, what string, minimum float64, inclusive bool, maximum float64) float64 {
	if !p.Usable(node, what) {
		return 0
	}
	if node.Kind != yaml.ScalarNode || node.Style != 0 || !decimal.MatchString(node.Value) {
		p.Problemf(node, "`%s` must be a plain decimal number such as 300 or 0.5, without quotes, sign, exponent or leading zero.", what)
		return 0
	}
	value, err := strconv.ParseFloat(node.Value, 64)
	switch {
	case err != nil:
		p.Problemf(node, "`%s` is not a number this program can read.", what)
	case value < minimum || (!inclusive && value == minimum):
		if inclusive {
			p.Problemf(node, "`%s` must be at least %v.", what, minimum)
		} else {
			p.Problemf(node, "`%s` must be above %v.", what, minimum)
		}
	case maximum > 0 && value > maximum:
		p.Problemf(node, "`%s` must be at most %v.", what, maximum)
	default:
		return value
	}
	return 0
}

// String reads a one-line or block string. A plain scalar counts only when
// YAML reads it as a string, so `true` or `12` must be quoted to be text.
func (p *Parser) String(node *yaml.Node, what string) (string, bool) {
	if !p.Usable(node, what) {
		return "", false
	}
	quoted := node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0
	if node.Kind != yaml.ScalarNode || (!quoted && (node.Style != 0 || node.ShortTag() != "!!str")) {
		p.Problemf(node, "`%s` must be text. Put it in double quotes if it looks like a number, true, false or null.", what)
		return "", false
	}
	return node.Value, true
}
