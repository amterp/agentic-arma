package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/amterp/ra"
)

const name = "aarma"
const exitUsage = 2

var parseMu sync.Mutex

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := newCommand(name, "Tools for building and checking single-player Arma 3 scenarios.", stdout)
	if len(args) == 0 {
		args = []string{"--help"}
	}
	err := parse(root, args)
	if err != nil && !errors.Is(err, ra.HelpInvokedErr) {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return exitUsage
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
