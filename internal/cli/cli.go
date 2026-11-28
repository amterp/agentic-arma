package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/wiki"
	"github.com/amterp/ra"
)

const name = "aarma"
const exitUsage = 2

var parseMu sync.Mutex

type Dependencies struct {
	HTTP     wiki.Downloader
	CacheDir func() (string, error)
	HEMTT    check.Runner
	Bridge   client.Client
	Stdin    io.Reader
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer, deps Dependencies) int {
	root := newCommand(name, "Tools for building and checking single-player Arma 3 scenarios.", stdout)
	wiki := registerWiki(root, stdout)
	check := registerCheck(root, stdout)
	status := registerLive(root, stdout, protocol.Status, "Check whether the live Arma 3 bridge is ready.")
	exec := registerLive(root, stdout, protocol.Exec, "Run SQF in Eden or single-player Arma 3.")
	if len(args) == 0 {
		args = []string{"--help"}
	}
	err := parse(root, args)
	if errors.Is(err, ra.HelpInvokedErr) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return exitUsage
	}
	if *wiki.used {
		return wiki.run(ctx, stdout, stderr, deps)
	}
	if *check.used {
		return check.run(ctx, stdout, stderr, deps.HEMTT)
	}
	if *status.used {
		return status.run(ctx, stdout, stderr, deps)
	}
	if *exec.used {
		return exec.run(ctx, stdout, stderr, deps)
	}
	return 0
}

func newCommand(name, description string, stdout io.Writer) *ra.Cmd {
	cmd := ra.NewCmd(name).SetDescription(description)
	cmd.SetCustomUsage(func(long bool) {
		fmt.Fprint(stdout, cmd.GenerateUsage(long))
	})
	return cmd
}

func parse(cmd *ra.Cmd, args []string) error {
	// Ra configures process-wide color state during parsing.
	parseMu.Lock()
	defer parseMu.Unlock()
	return cmd.ParseOrError(args)
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
