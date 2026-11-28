package cli_test

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/notes"
	snap "github.com/amterp/go-snap"
)

func TestNotes(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "SCENE"}},
		Actions: []snap.Action{{Name: "RUN", Args: -1}},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true}, {Name: "EXIT", PerStep: true, Int: true},
		},
		Run: func(t *testing.T, c *snap.Case) {
			synctest.Test(t, func(t *testing.T) { runNotesCase(t, c) })
		},
	}
	snap.Run(t, "testdata/notes", &suite)
}

func runNotesCase(t *testing.T, c *snap.Case) {
	all, err := notes.All()
	if err != nil {
		t.Fatal(err)
	}
	game := bridgetest.NewGame()
	answers := make(map[string]string)
	for _, note := range all {
		if note.Probe != nil {
			answers[note.Probe.Script] = note.ID
		}
	}
	scene := c.Text("SCENE")
	if scene == "incompatible mode" {
		game.Enter(protocol.Preview)
	}
	game.Evaluate = func(script string) bridgetest.Result {
		if script == client.ProductVersionScript {
			if scene == "changed session" {
				game.Enter(protocol.Eden)
			}
			if scene == "no version" {
				return bridgetest.Result{Type: "nil"}
			}
			value := `"Arma 3 fake"`
			return bridgetest.Result{Type: "STRING", Value: &value}
		}
		id := answers[script]
		if id == "" {
			panic("note test received unexpected SQF")
		}
		value := "true"
		reply := bridgetest.Result{Type: "BOOL", Value: &value}
		if id == "fromjson-malformed" {
			switch scene {
			case "mismatch":
				value = "false"
			case "lost reply":
				reply.LoseReply = true
			case "errors unavailable":
				reply.ErrorsUnavailable = true
			}
		}
		return reply
	}

	for _, step := range c.Steps() {
		var stdout, stderr bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- cli.Run(t.Context(), step.Args, &stdout, &stderr, cli.Dependencies{Bridge: game.Client()})
		}()
		code := -1
		for range 150 {
			synctest.Wait()
			select {
			case code = <-done:
			default:
			}
			if code >= 0 {
				break
			}
			game.Frame()
			game.Clock.Advance(time.Millisecond)
		}
		if code < 0 {
			t.Fatal("notes command did not finish within 150 fake frames")
		}
		step.Out("STDOUT", stdout.String())
		step.Out("STDERR", stderr.String())
		step.OutInt("EXIT", code)
	}
}
