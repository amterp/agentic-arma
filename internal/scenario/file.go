// Package scenario reads scenario test files, judges their assertions against
// a running preview, and builds the verdict record.
//
// A test file is YAML written by hand, so the parser trusts nothing YAML
// would guess: it walks the node tree and checks each value by the text the
// author wrote. A value YAML read differently from how it looks would
// otherwise become a test of something the author did not write.
package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"go.yaml.in/yaml/v3"
)

const (
	FormatVersion       = 1
	MaxAssertions       = 50
	MaxNameCharacters   = 100
	MinWallLimitSeconds = 1
	MaxWallLimitSeconds = 3600
	MaxSimLimitSeconds  = 86400
)

// Expect is the kind of an assertion, spelled as the field that sets its limit.
type Expect string

const (
	// TrueWithin passes when the condition is seen true within the limit.
	TrueWithin Expect = "true_within_sim_seconds"
	// FalseFor passes when the condition is false at every sample through the limit.
	FalseFor Expect = "false_for_sim_seconds"
	// EndsWithin passes when the mission ends within the limit as the
	// ending the assertion names. It has no condition.
	EndsWithin Expect = "ends_within_sim_seconds"
	// FalseUntilEnding passes when the test's ending assertion passed and
	// the condition was false at every sample up to that ending.
	FalseUntilEnding Expect = "false_until_ending"
)

// Outcomes of an ending. An assertion's Outcome is empty when it asserts
// only the ending's name.
const (
	Win  = "win"
	Loss = "loss"
)

type Test struct {
	WallLimitSeconds float64
	// TimeAcceleration is 0 when the file does not ask for any.
	TimeAcceleration float64
	Setup            string
	// SetupLine is the file line before the script's first line, so line n
	// of the script is file line SetupLine+n. ConditionLine is the same.
	SetupLine  int
	Assertions []Assertion
}

type Assertion struct {
	Name            string
	Condition       string
	ConditionLine   int
	Expect          Expect
	LimitSimSeconds float64
	// Ending and Outcome are what an EndsWithin assertion asserts.
	Ending  string
	Outcome string
}

// Problem is one thing wrong with a test file, worded so its author can fix it.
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
	rootFields      = []string{"version", "wall_limit_seconds", "time_acceleration", "setup", "assertions"}
	assertionFields = []string{"name", "condition", string(TrueWithin), string(FalseFor), string(FalseUntilEnding),
		"ending", "outcome", string(EndsWithin)}
	limitFields = []Expect{TrueWithin, FalseFor, FalseUntilEnding, EndsWithin}
	// endingName is a config class name, which is what an ending is.
	endingName    = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	decimal       = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
	yamlErrorLine = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)
)

// Parse reads a test file. It returns every problem it finds, in file order;
// the test is usable only when there are none.
func Parse(data []byte) (Test, []Problem) {
	p := &parser{}
	root := p.document(data)
	if root == nil {
		return Test{}, p.problems
	}
	test := p.test(root)
	slices.SortStableFunc(p.problems, func(a, b Problem) int { return a.Line - b.Line })
	return test, p.problems
}

type parser struct{ problems []Problem }

func (p *parser) problem(node *yaml.Node, format string, args ...any) {
	line := 0
	if node != nil {
		line = node.Line
	}
	p.problems = append(p.problems, Problem{line, fmt.Sprintf(format, args...)})
}

func (p *parser) document(data []byte) *yaml.Node {
	if !utf8.Valid(data) {
		p.problem(nil, "the file is not valid UTF-8.")
		return nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		if errors.Is(err, io.EOF) {
			p.problem(nil, "the file is empty. Start with `version: 1`.")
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
			p.problem(&second, "the file holds a second YAML document. Keep one test per file and remove the `---`.")
		}
		return nil
	}
	if len(document.Content) != 1 {
		p.problem(nil, "the file is empty. Start with `version: 1`.")
		return nil
	}
	return document.Content[0]
}

func (p *parser) yamlError(err error) {
	if match := yamlErrorLine.FindStringSubmatch(err.Error()); match != nil {
		line, _ := strconv.Atoi(match[1])
		p.problems = append(p.problems, Problem{line, "the file is not valid YAML: " + match[2] + "."})
		return
	}
	p.problems = append(p.problems, Problem{0, "the file is not valid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ") + "."})
}

func (p *parser) test(root *yaml.Node) Test {
	var test Test
	fields, ok := p.mapping(root, "the file", rootFields)
	if !ok {
		return test
	}
	if node, found := p.required(root, fields, "version", "Add `version: 1`."); found {
		if !p.plain(node, "version") || node.Value != strconv.Itoa(FormatVersion) {
			p.problem(node, "`version` must be %d, the only version of the format this program reads.", FormatVersion)
		}
	}
	if node, found := p.required(root, fields, "wall_limit_seconds",
		"Add `wall_limit_seconds`: how long the run may take by the wall clock before undecided assertions are given up on."); found {
		test.WallLimitSeconds = p.number(node, "wall_limit_seconds", MinWallLimitSeconds, true, MaxWallLimitSeconds)
	}
	if node, found := fields["time_acceleration"]; found {
		test.TimeAcceleration = p.number(node, "time_acceleration", 0, false, 0)
	}
	if node, found := fields["setup"]; found {
		test.Setup = p.script(node, "setup")
		test.SetupLine = node.Line
	}
	list, found := p.required(root, fields, "assertions",
		"Add `assertions`: a test with no assertion cannot pass, so it is not a test.")
	if !found {
		return test
	}
	if !p.usable(list, "assertions") {
		return test
	}
	if list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
		p.problem(list, "`assertions` must be a list with at least one entry, each starting with `- name:`.")
		return test
	}
	if len(list.Content) > MaxAssertions {
		p.problem(list, "`assertions` has %d entries; at most %d are allowed. Split the test into several files.", len(list.Content), MaxAssertions)
	}
	names := map[string]int{}
	endingLine := 0
	var untilEnding []*yaml.Node
	for _, item := range list.Content {
		assertion, ok := p.assertion(item)
		if !ok {
			continue
		}
		if first, seen := names[assertion.Name]; seen && assertion.Name != "" {
			p.problem(item, "the name %q is already used by the assertion at line %d. Give each assertion its own name.", assertion.Name, first)
		} else {
			names[assertion.Name] = item.Line
		}
		switch {
		case assertion.Expect == EndsWithin && endingLine != 0:
			p.problem(item, "the assertion at line %d already asserts the ending. A mission ends once, so a test takes one `%s` assertion.", endingLine, EndsWithin)
		case assertion.Expect == EndsWithin:
			endingLine = item.Line
		case assertion.Expect == FalseUntilEnding:
			untilEnding = append(untilEnding, item)
		}
		test.Assertions = append(test.Assertions, assertion)
	}
	if endingLine == 0 {
		for _, item := range untilEnding {
			p.problem(item, "`%s` needs an assertion with `%s` in the same test, which says which ending the mission must reach.", FalseUntilEnding, EndsWithin)
		}
	}
	return test
}

func (p *parser) assertion(item *yaml.Node) (Assertion, bool) {
	var assertion Assertion
	fields, ok := p.mapping(item, "an assertion", assertionFields)
	if !ok {
		return assertion, false
	}
	if node, found := p.required(item, fields, "name", "Add `name`: what the assertion claims, in a few words."); found {
		assertion.Name = p.name(node)
	}
	var limits []Expect
	for _, limit := range limitFields {
		if _, found := fields[string(limit)]; found {
			limits = append(limits, limit)
		}
	}
	switch len(limits) {
	case 0:
		p.problem(item, "the assertion has no limit. Add `%s: N` (the condition must be seen true within N seconds of mission time), `%s: N` (it must stay false for N), `%s: true` (it must stay false until the mission ends) or, with `ending`, `%s: N` (the mission must end within N).", TrueWithin, FalseFor, FalseUntilEnding, EndsWithin)
	case 1:
		assertion.Expect = limits[0]
	default:
		p.problem(fields[string(limits[1])], "an assertion takes one of `%s`, `%s`, `%s` and `%s`. Write one assertion for each.", TrueWithin, FalseFor, FalseUntilEnding, EndsWithin)
	}
	limit := fields[string(assertion.Expect)]
	switch assertion.Expect {
	case TrueWithin, FalseFor, EndsWithin:
		assertion.LimitSimSeconds = p.number(limit, string(assertion.Expect), 0, false, MaxSimLimitSeconds)
	case FalseUntilEnding:
		if !p.plain(limit, string(FalseUntilEnding)) || limit.Value != "true" {
			p.problem(limit, "`%s` takes only `true`: the limit is the mission's ending.", FalseUntilEnding)
		}
	}
	if assertion.Expect == EndsWithin {
		if node, found := fields["condition"]; found {
			p.problem(node, "an assertion with `%s` is about the mission ending and takes no `condition`. Put the condition in an assertion of its own.", EndsWithin)
		}
		if node, found := p.required(item, fields, "ending", "Add `ending`: the name the mission's ending call gives, which is its class in CfgDebriefing."); found {
			if p.plain(node, "ending") && endingName.MatchString(node.Value) {
				assertion.Ending = node.Value
			} else {
				p.problem(node, "`ending` must be an ending's name written plainly: 1 to 64 letters, digits and underscores, without quotes.")
			}
		}
		if node, found := fields["outcome"]; found {
			if p.plain(node, "outcome") && (node.Value == Win || node.Value == Loss) {
				assertion.Outcome = node.Value
			} else {
				p.problem(node, "`outcome` must be `%s` or `%s`. Leave it out to assert the ending's name alone.", Win, Loss)
			}
		}
		return assertion, true
	}
	for _, field := range []string{"ending", "outcome"} {
		if node, found := fields[field]; found {
			p.problem(node, "`%s` belongs to an assertion with `%s`, which has no condition.", field, EndsWithin)
		}
	}
	if node, found := p.required(item, fields, "condition", "Add `condition: |` with the SQF on the lines below it."); found {
		assertion.Condition = p.script(node, "condition")
		assertion.ConditionLine = node.Line
	}
	return assertion, true
}

// usable rejects the YAML features that make a value mean something other
// than the text at that line.
func (p *parser) usable(node *yaml.Node, what string) bool {
	switch {
	case node.Kind == yaml.AliasNode:
		p.problem(node, "`%s` is a YAML alias (`*%s`). Write the value out.", what, node.Value)
	case node.Anchor != "":
		p.problem(node, "`%s` carries a YAML anchor (`&%s`). Remove it.", what, node.Anchor)
	case node.Style&yaml.TaggedStyle != 0:
		p.problem(node, "`%s` carries a YAML tag (`%s`). Remove it.", what, node.Tag)
	default:
		return true
	}
	return false
}

func (p *parser) mapping(node *yaml.Node, what string, known []string) (map[string]*yaml.Node, bool) {
	if !p.usable(node, what) {
		return nil, false
	}
	if node.Kind != yaml.MappingNode {
		p.problem(node, "%s must be a set of `field: value` lines with these fields: %s.", what, strings.Join(known, ", "))
		return nil, false
	}
	fields := map[string]*yaml.Node{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch {
		case key.Kind != yaml.ScalarNode || key.Anchor != "" || key.Style&yaml.TaggedStyle != 0 || !slices.Contains(known, key.Value):
			p.problem(key, "unknown field %q in %s. The fields are: %s.", key.Value, what, strings.Join(known, ", "))
		case fields[key.Value] != nil:
			p.problem(key, "the field `%s` appears twice. Keep one.", key.Value)
		default:
			fields[key.Value] = value
		}
	}
	return fields, true
}

func (p *parser) required(parent *yaml.Node, fields map[string]*yaml.Node, name, fix string) (*yaml.Node, bool) {
	node, found := fields[name]
	if !found {
		p.problem(parent, "`%s` is missing. %s", name, fix)
	}
	return node, found
}

// plain reports whether the node is an unquoted one-line scalar.
func (p *parser) plain(node *yaml.Node, what string) bool {
	if !p.usable(node, what) {
		return false
	}
	return node.Kind == yaml.ScalarNode && node.Style == 0
}

// number accepts one spelling, plain decimal digits, because YAML would read
// 010 as 8 and accept .inf.
func (p *parser) number(node *yaml.Node, what string, minimum float64, inclusive bool, maximum float64) float64 {
	if !p.usable(node, what) {
		return 0
	}
	if node.Kind != yaml.ScalarNode || node.Style != 0 || !decimal.MatchString(node.Value) {
		p.problem(node, "`%s` must be a plain decimal number such as 300 or 0.5, without quotes, sign, exponent or leading zero.", what)
		return 0
	}
	value, err := strconv.ParseFloat(node.Value, 64)
	switch {
	case err != nil:
		p.problem(node, "`%s` is not a number this program can read.", what)
	case value < minimum || (!inclusive && value == minimum):
		if inclusive {
			p.problem(node, "`%s` must be at least %v.", what, minimum)
		} else {
			p.problem(node, "`%s` must be above %v.", what, minimum)
		}
	case maximum > 0 && value > maximum:
		p.problem(node, "`%s` must be at most %v.", what, maximum)
	default:
		return value
	}
	return 0
}

func (p *parser) name(node *yaml.Node) string {
	if !p.usable(node, "name") {
		return ""
	}
	// A quoted scalar is a string whatever it holds; a plain one is a
	// string only when YAML reads it as one.
	quoted := node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0
	if node.Kind != yaml.ScalarNode || (!quoted && (node.Style != 0 || node.ShortTag() != "!!str")) {
		p.problem(node, "`name` must be one line of text. Put it in double quotes if it looks like a number, true, false or null.")
		return ""
	}
	name := strings.TrimSpace(node.Value)
	switch {
	case name == "":
		p.problem(node, "`name` is empty. Say what the assertion claims.")
	case utf8.RuneCountInString(name) > MaxNameCharacters:
		p.problem(node, "`name` is longer than %d characters.", MaxNameCharacters)
	case strings.ContainsFunc(name, unicode.IsControl):
		p.problem(node, "`name` contains a control character. Keep it to one line of printable text.")
	default:
		return name
	}
	return ""
}

// script reads SQF. Only a literal block scalar is accepted: in any other
// YAML style some SQF is read as something else without an error, such as
// `!alive unit`, which a plain scalar reads as `unit` with a tag.
func (p *parser) script(node *yaml.Node, what string) string {
	if !p.usable(node, what) {
		return ""
	}
	if node.Kind != yaml.ScalarNode || node.Style&yaml.LiteralStyle == 0 {
		p.problem(node, "`%s` must be a literal block: write `%s: |` and put the SQF on the lines below, indented. Other YAML styles misread SQF such as `!alive unit` or `{...}`.", what, what)
		return ""
	}
	script := strings.TrimRight(node.Value, " \t\r\n")
	encoded, err := json.Marshal(script)
	switch {
	case strings.TrimSpace(script) == "":
		p.problem(node, "`%s` is empty. Put the SQF on the lines below `%s: |`, indented.", what, what)
	case strings.ContainsRune(script, 0):
		p.problem(node, "`%s` contains a NUL character.", what)
	case err != nil || len(encoded)+requestOverheadBytes > transport.MaxBodyBytes:
		p.problem(node, "`%s` is too large to send to the game in one request (%d bytes once encoded; the limit is %d). Move the code into a mission script and call it.", what, len(encoded), transport.MaxBodyBytes-requestOverheadBytes)
	default:
		return script
	}
	return ""
}

// requestOverheadBytes is room for the rest of an exec request around its script.
const requestOverheadBytes = 1024

// PlainEndingName reports whether the text is spelled as an ending's name
// may be in a test file, which makes it safe to print beside this
// program's own words.
func PlainEndingName(name string) bool { return endingName.MatchString(name) }
