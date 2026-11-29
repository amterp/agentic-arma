package cli_test

import (
	"bytes"
	"fmt"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/notes"
	"github.com/amterp/agentic-arma/internal/scenario"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
)

func TestGuidePrintsSource(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	source, err := os.ReadFile("../../docs/agent-guide.md")
	if err != nil {
		t.Fatal(err)
	}
	if all := guideCommandOutput(t, "guide", "all"); all != string(source) {
		t.Fatal("guide all differs from docs/agent-guide.md")
	}
	sections := strings.Split(string(source), "\n## ")
	index := guideCommandOutput(t, "guide")
	if index != sections[0] {
		t.Fatal("guide without arguments should print the introduction")
	}
	topics := make([]string, 0, len(sections))
	for _, section := range sections[1:] {
		heading, _, _ := strings.Cut(section, "\n")
		topic := strings.ToLower(strings.TrimSpace(heading))
		topics = append(topics, topic)
		if !strings.Contains(index, "`aarma guide "+topic+"`") {
			t.Errorf("guide index does not link to %q", topic)
		}
		if got := guideCommandOutput(t, "guide", topic); got != "## "+section {
			t.Errorf("guide %s differs from its section in docs/agent-guide.md", topic)
		}
	}
	topics = append(topics, "all")
	if help := guideCommandOutput(t, "guide", "--help"); !strings.Contains(help, "Valid values: ["+strings.Join(topics, ", ")+"]") {
		t.Fatalf("guide help does not list the Markdown topics: %s", help)
	}
}

func TestGuideNamesEveryRecipe(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	section := guideCommandOutput(t, "guide", "script")
	recipes, err := notes.Recipes()
	if err != nil {
		t.Fatal(err)
	}
	known := make(map[string]bool)
	for _, recipe := range recipes {
		known[recipe.ID] = true
		if !strings.Contains(section, "| `"+recipe.ID+"` |") {
			t.Errorf("the guide's Script section does not list the recipe %q", recipe.ID)
		}
	}
	for _, named := range regexp.MustCompile("`(script-[a-z0-9-]+)`").FindAllStringSubmatch(section, -1) {
		if !known[named[1]] {
			t.Errorf("the guide names %q, which is not a recipe", named[1])
		}
	}
}

func TestGuideExampleCommandsMatchHelp(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	guide := strings.ReplaceAll(guideCommandOutput(t, "guide", "all"), "\r\n", "\n")
	blocks := strings.Split(guide, "```sh\n")[1:]
	if len(blocks) == 0 {
		t.Fatal("guide has no shell examples to check")
	}
	longFlag := regexp.MustCompile(`(?:^|\s)(--[a-z][a-z0-9-]*)`)
	argument := regexp.MustCompile(`(?m)^ +(--[a-z][a-z0-9-]*) `)
	helpByCommand := make(map[string]string)
	for _, block := range blocks {
		commands, _, _ := strings.Cut(block, "```")
		for _, line := range strings.Split(strings.TrimSpace(commands), "\n") {
			example, ok := strings.CutPrefix(strings.TrimSpace(line), "aarma ")
			if !ok {
				continue
			}
			words := strings.Fields(example)
			for depth := 1; depth <= len(words); depth++ {
				command := strings.Join(words[:depth], " ")
				help, ok := helpByCommand[command]
				if !ok {
					args := append(append([]string{}, words[:depth]...), "--help")
					help = guideCommandOutput(t, args...)
					helpByCommand[command] = help
				}
				if !strings.Contains(help, "\n  "+words[depth-1]+" ") {
					t.Fatalf("example %q does not name a command at %q", line, command)
				}
				if strings.Contains(help, "\nCommands:\n") && depth < len(words) {
					continue
				}
				flags := make(map[string]bool)
				for _, match := range argument.FindAllStringSubmatch(help, -1) {
					flags[match[1]] = true
				}
				for _, match := range longFlag.FindAllStringSubmatch(example, -1) {
					if !flags[match[1]] {
						t.Errorf("example %q uses %s, which is absent from %s help", line, match[1], command)
					}
				}
				break
			}
		}
	}
}

func guideCommandOutput(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := cli.Run(t.Context(), args, &stdout, &stderr, cli.Dependencies{}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("aarma %v exited %d: %s", args, code, stderr.String())
	}
	return stdout.String()
}

// The guide states two limits an agent otherwise meets as a refusal.
func TestGuideStatesTheLimitsTheCodeEnforces(t *testing.T) {
	source, err := os.ReadFile("../../docs/agent-guide.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, sentence := range []string{
		fmt.Sprintf("`--limit` takes at most %d\nentities a page.", protocol.MaxEdenPage),
		fmt.Sprintf("An assertion's `name` is at most %d characters.", scenario.MaxNameCharacters),
	} {
		if !strings.Contains(string(source), sentence) {
			t.Errorf("the guide does not say: %s", sentence)
		}
	}
}
