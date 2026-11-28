package cli_test

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/cli"
	snap "github.com/amterp/go-snap"
)

func TestLiveBridge(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "SCENE"}, {Name: "STDIN"}},
		Actions: []snap.Action{{Name: "RUN", Args: -1}},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true},
			{Name: "EXIT", PerStep: true, Int: true},
		},
		Run: func(t *testing.T, c *snap.Case) {
			synctest.Test(t, func(t *testing.T) { runLiveCase(t, c) })
		},
	}
	snap.Run(t, "testdata/bridge", &suite)
}

func runLiveCase(t *testing.T, c *snap.Case) {
	game := bridgetest.NewGame()
	changes := 0
	game.Evaluate = func(script string) bridgetest.Result {
		switch script {
		case "nil", "_undefinedThing + 1", "_undefinedThing + 1\n":
			return bridgetest.Result{Type: "nil"}
		case `1 + "a"`, "1 + \"a\"\n":
			return bridgetest.Result{Aborted: true, Errors: []protocol.ScriptError{
				{Message: "Generic error in expression", File: "", Line: "1", PositionBytes: "2"},
			}}
		case "change":
			changes++
			return bridgetest.Result{LoseReply: true}
		case "changes":
			value := strconv.Itoa(changes)
			return bridgetest.Result{Type: "SCALAR", Value: &value}
		case "huge":
			value := strings.Repeat("x", 300_000)
			return bridgetest.Result{Type: "STRING", Value: &value}
		default:
			return bridgetest.Result{Type: "STRING", Value: &script}
		}
	}

	scene := c.Text("SCENE")
	var stepCount int
	for _, step := range c.Steps() {
		stepCount++
		var stdout, stderr bytes.Buffer
		stdin := c.Text("STDIN")
		if scene == "encoded script too large" {
			stdin = strings.Repeat(`"`, transport.MaxBodyBytes/2+1)
		}
		deps := cli.Dependencies{Bridge: game.Client(), Stdin: strings.NewReader(stdin)}
		switch scene {
		case "wrong version":
			game.Version = "99"
		case "unsupported mode":
			game.Enter(protocol.Mode("loading"))
		case "editor closed":
			game.Enter(bridgetest.MainMenu)
		case "paused simulation":
			game.Paused = true
		case "busy":
			conn, _, err := game.Dial(t.Context(), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
		}

		done := make(chan int, 1)
		go func() { done <- cli.Run(t.Context(), step.Args, &stdout, &stderr, deps) }()
		synctest.Wait()
		game.Frame()
		synctest.Wait()

		if stepCount == 1 {
			switch scene {
			case "change state":
				game.Enter(protocol.Preview)
			case "expired before action":
				game.Clock.Advance(990 * time.Millisecond)
			case "lost callback":
				game.DropCallbacks()
			case "abort":
				game.Frame()
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("an aborted execution replied before the next frame")
				default:
				}
			}
		}
		for range 4 {
			game.Frame()
			synctest.Wait()
		}
		game.Clock.Advance(30 * time.Second)
		synctest.Wait()
		select {
		case code := <-done:
			step.Out("STDOUT", stdout.String())
			step.Out("STDERR", stderr.String())
			step.OutInt("EXIT", code)
		default:
			t.Fatal("command is still running after its deadline")
		}
	}
}
