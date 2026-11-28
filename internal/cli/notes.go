package cli

import (
	"context"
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
	used, search, probe *bool
	query, timeout      *string
	offset, limit       *int
	pid                 *int64
	group               *ra.Cmd
}

func registerNotes(root *ra.Cmd, stdout io.Writer) notesCommand {
	group := newCommand("notes", "Search reviewed knowledge notes and rerun their SQF probes.", stdout)
	search := newCommand("search", "Find authored notes by ID or claim.", stdout)
	probe := newCommand("probe", "Recheck authored probes in a running game.", stdout)
	return notesCommand{
		used: must(root.RegisterCmd(group)), group: group,
		search: must(group.RegisterCmd(search)), probe: must(group.RegisterCmd(probe)),
		query: must(ra.NewString("query").SetUsage("Case-insensitive text in the ID or claim.").Register(search)),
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
	if !*c.search && !*c.probe {
		_ = parse(c.group, []string{"--help"})
		return 0
	}
	all, err := notes.All()
	if err != nil {
		return liveError(stderr, "notes", err)
	}
	out := json.NewEncoder(stdout)
	if *c.search {
		query := strings.TrimSpace(*c.query)
		if query == "" {
			fmt.Fprintf(stderr, "%s notes search: query is empty\n", name)
			return exitUsage
		}
		matches := notes.Search(all, query)
		start := min(*c.offset, len(matches))
		end := min(start+*c.limit, len(matches))
		if err := out.Encode(struct {
			Notes  []notes.Note `json:"notes"`
			Offset int          `json:"offset"`
			Total  int          `json:"total"`
			More   bool         `json:"more"`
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
