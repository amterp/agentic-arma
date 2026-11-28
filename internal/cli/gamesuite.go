package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamesuite"
	"github.com/amterp/ra"
)

type gameSuiteCommand struct {
	launchFlags
	used, attach     *bool
	mission, verdict *string
	pid              *int
}

func registerGameSuite(root *ra.Cmd, stdout io.Writer) gameSuiteCommand {
	cmd := newCommand("game-suite", "Start the game, run the bridge's conformance cases against it, write a verdict file and stop the game.", stdout)
	return gameSuiteCommand{
		used: must(root.RegisterCmd(cmd)),
		mission: must(ra.NewString("mission").SetFlagOnly(true).SetOptional(true).
			SetUsage("Mission to open in Eden. Default: missions/conformance.VR beside this program.").Register(cmd)),
		verdict: must(ra.NewString("verdict").SetFlagOnly(true).SetOptional(true).SetDefault("game-suite-verdict.json").
			SetUsage("Where to write the verdict file.").Register(cmd)),
		attach: must(ra.NewBool("attach").
			SetUsage("Run against a game that is already running in Eden. It is neither started nor stopped.").Register(cmd)),
		pid: must(ra.NewInt("pid").SetFlagOnly(true).SetOptional(true).SetDefault(0).SetMin(0, true).SetMax(maxPID, true).
			SetUsage("With --attach: which game, when more than one is running.").Register(cmd)),
		launchFlags: registerLaunchFlags(cmd),
	}
}

// launch starts the game on a copy of the fixture mission that this run
// made, so that cases which edit and save the mission touch nothing else.
// ownMissionDir is that copy; it is empty when --mission named the mission.
func (command gameSuiteCommand) launch(ctx context.Context, deps Dependencies) (launched game.Launched, ownMissionDir string, err error) {
	options := command.options(deps)
	if options.Mission = *command.mission; options.Mission == "" {
		self, err := deps.Game.Executable()
		if err != nil {
			return game.Launched{}, "", fmt.Errorf("could not find this program's location to look for the fixture mission: %v. Pass --mission", err)
		}
		fixture := filepath.Join(filepath.Dir(self), "missions", "conformance.VR")
		scratch, err := os.MkdirTemp("", "aarma-suite-")
		if err != nil {
			return game.Launched{}, "", fmt.Errorf("could not make a directory for the suite's copy of the fixture mission: %v", err)
		}
		ownMissionDir = filepath.Join(scratch, "conformance.VR")
		if err := os.CopyFS(ownMissionDir, os.DirFS(fixture)); err != nil {
			_ = os.RemoveAll(scratch)
			return game.Launched{}, "", fmt.Errorf("could not copy the fixture mission %s: %v. Pass --mission to run without the cases that change the mission", fixture, err)
		}
		options.Mission = ownMissionDir
	}
	launched, err = game.Launch(ctx, deps.Game, deps.Clock, options)
	return launched, ownMissionDir, err
}

func (command gameSuiteCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if *command.pid != 0 && !*command.attach {
		fmt.Fprintf(stderr, "%s game-suite: --pid needs --attach\n", name)
		return exitUsage
	}
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	suite := gamesuite.Options{Bridge: bridge, PID: uint32(*command.pid), Sleep: deps.Clock.Sleep, Now: deps.Clock.Now}

	var report gamesuite.Report
	var started *game.Launched
	if *command.attach {
		report = gamesuite.Run(ctx, suite)
	} else {
		launched, ownMissionDir, err := command.launch(ctx, deps)
		if ownMissionDir != "" {
			defer os.RemoveAll(filepath.Dir(ownMissionDir))
		}
		for _, warning := range launched.Warnings {
			fmt.Fprintf(stderr, "%s game-suite: warning: %s\n", name, warning)
		}
		if launched.Process.PID != 0 {
			started = &launched
			fmt.Fprintf(stdout, "Started the game (pid %d).\n", launched.Process.PID)
		}
		if err != nil {
			reason := err.Error()
			if errors.Is(err, game.ErrIndeterminate) {
				reason += ". The suite stops only a game it saw start: if one appears, end it with `aarma stop` before the next run"
			}
			report = gamesuite.CouldNotRun(reason, deps.Clock.Now())
		} else {
			suite.PID, suite.OwnMissionDir = launched.Process.PID, ownMissionDir
			report = gamesuite.Run(ctx, suite)
		}
	}

	code := map[string]int{gamesuite.VerdictPass: 0, gamesuite.VerdictFail: exitFailed}[report.Verdict]
	if report.Verdict != gamesuite.VerdictPass && report.Verdict != gamesuite.VerdictFail {
		code = exitIncomplete
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.WriteFile(*command.verdict, append(body, '\n'), 0o644)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s game-suite: the verdict file could not be written: %v. The summary below is the only record of this run\n", name, err)
		code = max(code, exitFailed)
	}
	fmt.Fprintf(stdout, "verdict: %s\n", report.Verdict)
	if report.Reason != "" {
		fmt.Fprintf(stdout, "reason: %s\n", report.Reason)
	}
	fmt.Fprintf(stdout, "cases: %d passed, %d failed, %d not run, %d not applicable\n",
		report.Counts[gamesuite.Pass], report.Counts[gamesuite.Fail], report.Counts[gamesuite.NotRun], report.Counts[gamesuite.NotApplicable])
	for _, result := range report.Cases {
		if result.Result == gamesuite.Fail {
			fmt.Fprintf(stdout, "failed: %s: %s\n", result.Name, result.Detail)
		}
	}
	if err == nil {
		fmt.Fprintf(stdout, "verdict file: %s\n", *command.verdict)
	}

	if started != nil {
		// Only the process this run started: a later one that reused its pid
		// is someone else's. An interrupted run still stops its game.
		stopped, err := game.Stop(context.WithoutCancel(ctx), deps.Game, deps.Clock, game.StopOptions{
			GameDir: filepath.Dir(started.Executable), PID: started.Process.PID,
			CreatedTicks: started.Process.CreatedTicks,
			Wait:         stopWait, TaskID: deps.NewID(),
		})
		for _, warning := range stopped.Warnings {
			fmt.Fprintf(stderr, "%s game-suite: warning: %s\n", name, warning)
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s game-suite: the game this run started was not stopped: %v\n", name, err)
			return max(code, exitFailed)
		}
		if stopped.Running {
			fmt.Fprintf(stdout, "Stopped the game (pid %d).\n", started.Process.PID)
		} else {
			fmt.Fprintf(stdout, "The game (pid %d) had already exited.\n", started.Process.PID)
		}
	}
	return code
}
