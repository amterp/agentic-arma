package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/amterp/agentic-arma/internal/wiki"
	"github.com/amterp/ra"
)

type wikiCommand struct {
	used, fetch, search *bool
	query, kind         *string
	offset, limit       *int
	usage               func()
}

func registerWiki(root *ra.Cmd, stdout io.Writer) wikiCommand {
	group := newCommand("wiki", "Read the local SQF command and event reference.", stdout)
	fetch := newCommand("fetch", "Download and index the pinned command reference.", stdout)
	search := newCommand("search", "Find commands and event handlers by name.", stdout)
	return wikiCommand{
		used:   must(root.RegisterCmd(group)),
		fetch:  must(group.RegisterCmd(fetch)),
		search: must(group.RegisterCmd(search)),
		query:  must(ra.NewString("query").SetUsage("Full or partial name.").Register(search)),
		kind: must(ra.NewString("kind").SetFlagOnly(true).SetOptional(true).
			SetEnumConstraint([]string{"command", "event"}).SetUsage("Limit results by kind.").Register(search)),
		offset: must(ra.NewInt("offset").SetFlagOnly(true).SetOptional(true).SetDefault(0).
			SetMin(0, true).SetUsage("Skip this many results.").Register(search)),
		limit: must(ra.NewInt("limit").SetFlagOnly(true).SetOptional(true).SetDefault(10).
			SetMin(1, true).SetMax(20, true).SetUsage("Maximum results per page.").Register(search)),
		usage: func() { _ = parse(group, []string{"--help"}) },
	}
}

func (command wikiCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if !*command.fetch && !*command.search {
		command.usage()
		return 0
	}
	query := strings.TrimSpace(*command.query)
	if *command.search && query == "" {
		fmt.Fprintf(stderr, "%s wiki: enter a command or event name\n", name)
		return exitUsage
	}
	cache, err := deps.CacheDir()
	if err != nil {
		fmt.Fprintf(stderr, "%s wiki: find user cache: %v\n", name, err)
		return 1
	}
	cache = filepath.Join(cache, name)
	if *command.fetch {
		counts, err := wiki.Fetch(ctx, deps.HTTP, cache)
		if err != nil {
			fmt.Fprintf(stderr, "%s wiki: %q\n", name, err.Error())
			return 1
		}
		fmt.Fprintf(stdout, "Indexed %d commands and %d events from acemod/arma3-wiki %s (%s).\n",
			counts.Commands, counts.Events, wiki.Revision, wiki.Date)
		return 0
	}
	index, err := wiki.Open(cache)
	if err != nil {
		if errors.Is(err, wiki.ErrUnavailable) {
			fmt.Fprintf(stderr, "%s wiki: local index unavailable. Run `%s wiki fetch`.\n", name, name)
			return 1
		}
		fmt.Fprintf(stderr, "%s wiki: %v\n", name, err)
		return 1
	}
	exact, partial := index.Search(query, *command.kind)
	if len(exact) == 0 && len(partial) == 0 {
		fmt.Fprintf(stdout, "No wiki matches for %q.\n", query)
		return 0
	}
	matches := partial
	if len(exact) > 0 {
		matches = exact
	}
	return printWikiPage(stdout, stderr, matches, len(exact) > 0, *command.offset, *command.limit)
}

func printWikiPage(stdout, stderr io.Writer, matches []wiki.Record, exact bool, offset, limit int) int {
	start := min(offset, len(matches))
	end := min(start+limit, len(matches))
	fmt.Fprintf(stdout, "Wiki data (%s, %s)\n", wiki.Revision, wiki.Date)
	encoder := json.NewEncoder(stdout)
	for _, record := range matches[start:end] {
		if exact {
			if err := encoder.Encode(record); err != nil {
				fmt.Fprintf(stderr, "%s wiki: write result: %v\n", name, err)
				return 1
			}
			continue
		}
		if record.Namespace != "" {
			fmt.Fprintf(stdout, "event %q (%q)\n", record.Name, record.Namespace)
		} else {
			fmt.Fprintf(stdout, "command %q\n", record.Name)
		}
	}
	fmt.Fprintf(stdout, "%d of %d matches shown.\n", end-start, len(matches))
	if end < len(matches) {
		fmt.Fprintf(stdout, "Next page: --offset %d\n", end)
	}
	return 0
}
