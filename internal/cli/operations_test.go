package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	snap "github.com/amterp/go-snap"
)

// TestOperations runs the commands that act through the bridge's typed
// operations against the fake game. A case's SCENE lines set the game up
// and say what happens beside the command; each RUN is one command.
func TestOperations(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "SCENE", List: true}},
		Actions: []snap.Action{{Name: "RUN", Args: -1}},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true},
			{Name: "EXIT", PerStep: true, Int: true}, {Name: "GAME"},
		},
		Run: func(t *testing.T, c *snap.Case) {
			synctest.Test(t, func(t *testing.T) { runOperationsCase(t, c) })
		},
	}
	snap.Run(t, "testdata/operations", &suite)
}

var elapsed = regexp.MustCompile(`"elapsed_ms":\d+`)

func runOperationsCase(t *testing.T, c *snap.Case) {
	root := t.TempDir()
	missionDir := filepath.Join(root, "mission.vr")
	missionFile := filepath.Join(missionDir, "mission.sqm")
	profileDir := filepath.Join(root, "profile")
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	write := func(path, body string, modified time.Time) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	write(missionFile, "version=1;\n", old)

	fake := bridgetest.NewGame()
	fake.Eden.MissionDir = missionDir
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	evaluations := 0
	readyAfter := 1
	fake.Evaluate = func(script string) bridgetest.Result {
		value := func(sqfType, text string) bridgetest.Result { return bridgetest.Result{Type: sqfType, Value: &text} }
		evaluations++
		switch script {
		case "ready":
			if evaluations >= readyAfter {
				return value("BOOL", "true")
			}
			return value("BOOL", "false")
		case "boom":
			return bridgetest.Result{Aborted: true, Errors: []protocol.ScriptError{{Message: "Generic error in expression", Line: "1", PositionBytes: "2"}}}
		case "five":
			return value("SCALAR", "5")
		case "lost":
			return bridgetest.Result{LoseReply: true}
		}
		return bridgetest.EngineAnswer(script)
	}
	const png = "\x89PNG\r\n\x1a\nimage\x00\x00\x00\x00IEND\xaeB`\x82"
	// Things that happen beside the command stop with the test.
	besideCtx, stopBeside := context.WithCancel(t.Context())
	var beside sync.WaitGroup
	defer func() { stopBeside(); beside.Wait() }()
	var later []func()
	delayed := func(delay time.Duration, act func()) func() {
		return func() {
			defer beside.Done()
			select {
			case <-time.After(delay):
				act()
			case <-besideCtx.Done():
			}
		}
	}
	after := func(text string, act func()) {
		delay, err := time.ParseDuration(text)
		if err != nil {
			t.Fatal(err)
		}
		later = append(later, delayed(delay, act))
	}
	for _, line := range c.List("SCENE") {
		words := strings.Fields(line)
		switch words[0] {
		case "mode":
			switch words[1] {
			case "debriefing":
				fake.Enter(protocol.Preview)
			case "debriefing-outside-editor":
				fake.Enter(protocol.SinglePlay)
				words[1] = "debriefing"
			}
			fake.Enter(protocol.Mode(words[1]))
		case "mode-after":
			after(words[1], func() { fake.Enter(protocol.Mode(words[2])) })
		case "old-addon":
			fake.Capabilities = []string{"status", "exec"}
		case "lose":
			fake.Eden.LoseReplyTo = words[1]
		case "hold-clock":
			fake.Eden.HoldClock = true
			after(words[1], fake.StartClock)
		case "preview-does-not-start":
			fake.Eden.PreviewFails = true
		case "no-mission-dir":
			fake.Eden.MissionDir = ""
		case "ready-after":
			readyAfter = len(words[1])
		case "after-read":
			switch words[1] {
			case "eden-reopens":
				fake.Eden.AfterRead = func() { fake.Eden.AfterRead = nil; fake.Enter(protocol.Eden) }
			case "preview-restarts":
				fake.Eden.AfterRead = func() {
					fake.Eden.AfterRead = nil
					fake.Enter(protocol.Eden)
					fake.Enter(protocol.Preview)
				}
			case "someone-saves":
				fake.Eden.AfterRead = func() {
					fake.Eden.AfterRead = nil
					fake.Eden.OnSave = nil
					fake.SaveFromEditor()
					fake.Eden.OnSave = func() { write(missionFile, "version=3;\n", now) }
				}
			}
		case "save":
			switch words[1] {
			case "writes":
				fake.Eden.OnSave = func() { write(missionFile, "version=2;\n", now) }
			case "same-bytes":
				fake.Eden.OnSave = func() { write(missionFile, "version=1;\n", now) }
			case "nothing":
			}
		case "screenshot":
			path := func(name string) string {
				return filepath.Join(profileDir, "Users", "player", "Screenshots", filepath.FromSlash(strings.ReplaceAll(name, `\`, "/")))
			}
			switch words[1] {
			case "whole":
				fake.Eden.OnScreenshot = func(name string) bool { write(path(name), png, now); return true }
			case "partial-then-whole":
				fake.Eden.OnScreenshot = func(name string) bool {
					write(path(name), png[:10], now)
					beside.Add(1)
					go delayed(time.Second, func() { write(path(name), png, now) })()
					return true
				}
			case "none":
			case "refused":
				fake.Eden.OnScreenshot = func(string) bool { return false }
			}
		default:
			t.Fatalf("unknown SCENE line %q", line)
		}
	}

	framesCtx, stopFrames := context.WithCancel(t.Context())
	framesDone := make(chan struct{})
	go func() {
		defer close(framesDone)
		for framesCtx.Err() == nil {
			fake.Frame()
			fake.Clock.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}()
	defer func() { stopFrames(); <-framesDone }()
	for _, act := range later {
		beside.Add(1)
		go act()
	}

	deps := cli.Dependencies{
		Bridge: fake.Client(),
		Clock: game.Clock{
			Sleep: func(ctx context.Context, d time.Duration) error {
				now = now.Add(d)
				time.Sleep(d)
				return ctx.Err()
			},
			Now: func() time.Time { return now },
		},
		NewID:         func() string { return "ID1" },
		LogProfileDir: func(bool) (string, error) { return profileDir, nil },
	}
	clean := func(s string) string {
		s = strings.ReplaceAll(s, strings.ReplaceAll(root, `\`, `\\`), "<ROOT>")
		s = strings.ReplaceAll(s, root, "<ROOT>")
		s = strings.ReplaceAll(s, `\\`, "/")
		return elapsed.ReplaceAllString(strings.ReplaceAll(s, `\`, "/"), `"elapsed_ms":N`)
	}
	for _, step := range c.Steps() {
		var stdout, stderr bytes.Buffer
		code := cli.Run(t.Context(), step.Args, &stdout, &stderr, deps)
		step.Out("STDOUT", clean(stdout.String()))
		step.Out("STDERR", clean(stderr.String()))
		step.OutInt("EXIT", code)
	}
	state, saves := fake.State()
	body, err := os.ReadFile(missionFile)
	if err != nil {
		t.Fatal(err)
	}
	c.Out("GAME", "mode "+string(state)+", saves "+saves+", mission file "+strings.TrimSpace(string(body)))
}
