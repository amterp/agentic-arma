package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/amterp/agentic-arma/docs"
	"github.com/amterp/ra"
)

type guideCommand struct {
	used  *bool
	topic *string
}

func registerGuide(root *ra.Cmd, stdout io.Writer) guideCommand {
	cmd := newCommand("guide", "Read the workflow for building and verifying a scenario.", stdout)
	return guideCommand{
		used: must(root.RegisterCmd(cmd)),
		topic: must(ra.NewString("topic").SetOptional(true).
			SetEnumConstraint([]string{"workspace", "lookup", "build", "script", "preview", "test", "playthrough", "live", "recover", "all"}).
			SetUsage("Which section to print. Omit to see the workflow and topic list.").Register(cmd)),
	}
}

func (c guideCommand) run(stdout, stderr io.Writer) int {
	body, ok := guideText(*c.topic)
	if !ok {
		fmt.Fprintf(stderr, "%s guide: no section for %q\n", name, *c.topic)
		return exitFailed
	}
	if _, err := io.WriteString(stdout, body); err != nil {
		fmt.Fprintf(stderr, "%s guide: %v\n", name, err)
		return exitFailed
	}
	return 0
}

func guideText(topic string) (string, bool) {
	if topic == "all" {
		return docs.AgentGuide, true
	}
	sections := strings.Split(docs.AgentGuide, "\n## ")
	if topic == "" {
		return sections[0], true
	}
	for _, section := range sections[1:] {
		heading, _, _ := strings.Cut(section, "\n")
		if strings.EqualFold(strings.TrimSpace(heading), topic) {
			return "## " + section, true
		}
	}
	return "", false
}
