package cli_test

import (
	"bytes"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
	snap "github.com/amterp/go-snap"
)

func TestCommand(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true, Quoted: true}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "EXIT", Int: true}},
		Run: func(t *testing.T, c *snap.Case) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(t.Context(), c.List("ARGS"), &stdout, &stderr, cli.Dependencies{})
			c.Out("STDOUT", stdout.String())
			c.Out("STDERR", stderr.String())
			c.OutInt("EXIT", code)
		},
	}
	snap.Run(t, "testdata/snapshots", &suite)
}
