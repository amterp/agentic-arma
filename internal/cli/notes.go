package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/notes"
	"github.com/amterp/ra"
)

type notesCommand struct {
	used, search, probe, show *bool
	query, timeout, showID    *string
	offset, limit             *int
	pid                       *int64
	group                     *ra.Cmd
}

func registerNotes(root *ra.Cmd, stdout io.Writer) notesCommand {
	group := newCommand("notes", "Search reviewed knowledge notes and script recipes, show one, and rerun the notes' SQF probes.", stdout)
	search := newCommand("search", "Find authored notes and recipes by ID or text.", stdout)
	show := newCommand("show", "Print one recipe with its files and test, or one note.", stdout)
	probe := newCommand("probe", "Recheck authored probes in a running game.", stdout)
	return notesCommand{
		used: must(root.RegisterCmd(group)), group: group,
		search: must(group.RegisterCmd(search)), probe: must(group.RegisterCmd(probe)),
		show:   must(group.RegisterCmd(show)),
		showID: must(ra.NewString("id").SetUsage("The ID `notes search` printed.").Register(show)),
		query:  must(ra.NewString("query").SetUsage("Case-insensitive text in a note's ID or claim, or in a recipe's ID, text or files.").Register(search)),
		offset: must(ra.NewInt("offset").SetFlagOnly(true).SetOptional(true).SetDefault(0).
			SetMin(0, true).SetUsage("Skip this many matches.").Register(search)),
		limit: must(ra.NewInt("limit").SetFlagOnly(true).SetOptional(true).SetDefault(10).
			SetMin(1, true).SetMax(20, true).SetUsage("Maximum notes per page.").Register(search)),
		pid: must(ra.NewInt64("pid").SetFlagOnly(true).SetOptional(true).
			SetMin(1, true).SetMax(1<<32-1, true).SetUsage("Arma 3 process ID.").Register(probe)),
		timeout: must(ra.NewString("timeout").SetFlagOnly(true).SetOptional(true).SetDefault("5s").
			SetUsage("Time allowed per bridge request, with units.").Register(probe)),
	}
}

func (c notesCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if !*c.search && !*c.probe && !*c.show {
		_ = parse(c.group, []string{"--help"})
		return 0
	}
	all, recipes, err := notes.Library()
	if err != nil {
		return liveError(stderr, "notes", err)
	}
	if *c.show {
		text, found := showNote(all, recipes, *c.showID)
		if !found {
			fmt.Fprintf(stderr, "%s notes show: no note or recipe has the ID %q. `%s notes search <text>` lists them\n", name, *c.showID, name)
			return exitUsage
		}
		if _, err := io.WriteString(stdout, text); err != nil {
			return liveError(stderr, "notes show", err)
		}
		return 0
	}
	out := json.NewEncoder(stdout)
	if *c.search {
		query := strings.TrimSpace(*c.query)
		if query == "" {
			fmt.Fprintf(stderr, "%s notes search: query is empty\n", name)
			return exitUsage
		}
		// Recipes come first: they are what a reader about to write
		// script is looking for.
		matches := []any{}
		for _, recipe := range notes.SearchRecipes(recipes, query) {
			matches = append(matches, recipeSummary{"recipe", recipe.ID, recipe.Does, recipe.Proof, name + " notes show " + recipe.ID})
		}
		for _, note := range notes.Search(all, query) {
			matches = append(matches, note)
		}
		start := min(*c.offset, len(matches))
		end := min(start+*c.limit, len(matches))
		if err := out.Encode(struct {
			Notes  []any `json:"notes"`
			Offset int   `json:"offset"`
			Total  int   `json:"total"`
			More   bool  `json:"more"`
		}{matches[start:end], start, len(matches), end < len(matches)}); err != nil {
			return liveError(stderr, "notes search", err)
		}
		return 0
	}

	timeout, err := time.ParseDuration(*c.timeout)
	if err == nil {
		err = client.ValidateTimeout(timeout, client.MinExecTimeout)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s notes probe: invalid --timeout: %q\n", name, err.Error())
		return exitUsage
	}
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	code := 0
	err = notes.Recheck(ctx, all, bridge, client.Target{PID: uint32(*c.pid), Timeout: timeout}, func(result notes.ProbeResult) error {
		switch result.Result {
		case notes.Mismatch:
			code = max(code, exitFailed)
		case notes.Unavailable:
			code = max(code, exitIncomplete)
		case notes.Indeterminate:
			code = max(code, exitIndeterminate)
		case notes.Skipped:
			if result.Reason != "source only" {
				code = max(code, exitIncomplete)
			}
		}
		return out.Encode(result)
	})
	if err != nil {
		return liveError(stderr, "notes probe", err)
	}
	return code
}

// recipeSummary is a recipe in a search result. Its files are left to
// `notes show`, where they print as text a reader can copy.
type recipeSummary struct {
	Kind  string      `json:"kind"`
	ID    string      `json:"id"`
	Does  string      `json:"does"`
	Proof notes.Proof `json:"proof"`
	Show  string      `json:"show"`
}

func showNote(all []notes.Note, recipes []notes.Recipe, id string) (string, bool) {
	var b strings.Builder
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		for _, item := range items {
			fmt.Fprintf(&b, "- %s\n", item)
		}
	}
	code := func(title, language, text string) {
		fmt.Fprintf(&b, "\n## %s\n\n```%s\n%s\n```\n", title, language, strings.TrimRight(text, "\n"))
	}
	for _, recipe := range recipes {
		if recipe.ID != id {
			continue
		}
		fmt.Fprintf(&b, "# Recipe %s\n\n%s\n\n", recipe.ID, recipe.Does)
		// The status comes before any code, so nobody copies an unproven
		// recipe without having been told.
		if proof := recipe.Proof; proof.Status == notes.Proven {
			fmt.Fprintf(&b, "PROVEN: its test passed in game %s on %s.\n", proof.GameVersion, proof.CheckedOn)
		} else {
			fmt.Fprintf(&b, "UNPROVEN: %s Treat the code below as a draft.\n", proof.Reason)
		}
		list("Not observed by the test", recipe.NotObserved)
		list("What it needs", recipe.Needs)
		for _, file := range recipe.Mission {
			if file.Data != nil {
				sum := sha256.Sum256(file.Data)
				fmt.Fprintf(&b, "\n## Mission file %s\n\nA sound file of %d bytes (sha256 %s), not shown. It stands in for a real recording; in your own mission, make the sound with `%s voice build`.\n", file.Path, len(file.Data), hex.EncodeToString(sum[:]), name)
				continue
			}
			language := "sqf"
			if !strings.HasSuffix(strings.ToLower(file.Path), ".sqf") {
				language = "cpp"
			}
			code("Mission file "+file.Path, language, file.Text)
		}
		list("What fails silently", recipe.SilentFailures)
		fmt.Fprintf(&b, "\n## How to check it worked\n\n%s\n", recipe.Check)
		code("The test that proves it (`"+name+" test`)", "yaml", recipe.Test)
		for _, test := range recipe.MoreTests {
			code("Another test that proves it, "+test.Path, "yaml", test.Text)
		}
		list("Look up exact arguments", recipe.LookUp)
		fmt.Fprintf(&b, "\nFiles sha256: %s\n", recipe.FilesSHA256())
		return b.String(), true
	}
	for _, note := range all {
		if note.ID != id {
			continue
		}
		fmt.Fprintf(&b, "# Note %s\n\n%s\n\nChecked in game %s on %s.\n", note.ID, note.Claim, note.GameVersion, note.CheckedOn)
		if note.Source != "" {
			fmt.Fprintf(&b, "\nSource: %s\n", note.Source)
		}
		if note.Probe != nil {
			code("Probe", "sqf", note.Probe.Script)
		}
		return b.String(), true
	}
	return "", false
}
