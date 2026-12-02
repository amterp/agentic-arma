package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamesuite"
	"github.com/amterp/agentic-arma/internal/workspace"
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

// suiteWorkspace is the workspace a run makes for itself from the fixture
// mission, so that the lap and the cases that save touch nothing else.
type suiteWorkspace struct {
	scratchDir, rootDir string
}

const suiteWorkspaceName = "suite"

func (w suiteWorkspace) store(deps Dependencies) workspace.Store {
	return workspace.Store{RootDir: w.rootDir, NewID: deps.NewID}
}

// selectedDir is the mission folder the workspace selects now.
func (w suiteWorkspace) selectedDir(ctx context.Context, deps Dependencies) (string, error) {
	active, err := w.store(deps).Active(ctx, suiteWorkspaceName)
	if err != nil {
		return "", err
	}
	defer active.Close()
	return filepath.Dir(active.MissionPath), nil
}

// launch starts the game. Without --mission it opens a workspace this run
// made from the fixture mission; own is nil when --mission named the mission.
func (command gameSuiteCommand) launch(ctx context.Context, deps Dependencies) (launched game.Launched, own *suiteWorkspace, err error) {
	options := command.options(deps)
	if options.ProfileDir != "" {
		if err := refuseParallelProfile(deps, options.ProfileDir); err != nil {
			return game.Launched{}, nil, err
		}
	}
	var selected workspace.Mission
	if options.Mission = *command.mission; options.Mission == "" {
		self, err := deps.Game.Executable()
		if err != nil {
			return game.Launched{}, nil, fmt.Errorf("could not find this program's location to look for the fixture mission: %v. Pass --mission", err)
		}
		fixture := filepath.Join(filepath.Dir(self), "missions", "conformance.VR")
		scratch, err := os.MkdirTemp("", "aarma-suite-")
		if err != nil {
			return game.Launched{}, nil, fmt.Errorf("could not make a directory for the suite's copy of the fixture mission: %v", err)
		}
		own = &suiteWorkspace{scratchDir: scratch, rootDir: filepath.Join(scratch, "workspaces")}
		selected, err = own.store(deps).Create(ctx, suiteWorkspaceName, fixture)
		if err != nil {
			return game.Launched{}, own, fmt.Errorf("could not copy the fixture mission %s: %v. Pass --mission to run without the lap and the cases that change the mission", fixture, err)
		}
		options.Mission = selected.MissionPath
		// The lap's sync and restore find the game's profile through this record.
		options.RecordLaunch = func(requestedAt time.Time, launched game.Launched) error {
			return recordLaunch(deps, requestedAt, launched, selected, false)
		}
	}
	launched, err = game.Launch(ctx, deps.Game, deps.Clock, options)
	return launched, own, err
}

// cleanUp removes the run's junctions from the profile's missions folders,
// leaving the folders they point to alone, and then its scratch directory.
func (w suiteWorkspace) cleanUp(deps Dependencies, profileDir string) {
	// A link is the run's own if it leads to one of the run's copies. The
	// folders are compared by identity: a junction's target is not something
	// every path function resolves.
	var copies []string
	copiesDir := filepath.Join(w.rootDir, "ws-"+suiteWorkspaceName, "copies")
	if entries, err := os.ReadDir(copiesDir); err == nil {
		for _, entry := range entries {
			copies = append(copies, filepath.Join(copiesDir, entry.Name(), "conformance.VR"))
		}
	}
	if users, err := os.ReadDir(filepath.Join(profileDir, "Users")); err == nil && profileDir != "" {
		for _, user := range users {
			unlinkOthers(deps.Files.orDefault(), filepath.Join(profileDir, "Users", user.Name(), "missions"), "", func(link string) bool {
				return slices.ContainsFunc(copies, func(dir string) bool { return sameDir(link, dir) })
			})
		}
	}
	_ = os.RemoveAll(w.scratchDir)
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
	gameGone := false
	lap := gamesuite.LapNotApplicable("runs only in a game this run started on a workspace of its own, and this run used --attach or --mission")
	if *command.attach {
		report = gamesuite.Run(ctx, suite)
	} else {
		launched, own, err := command.launch(ctx, deps)
		if own != nil {
			// Only once no game can be using the files: one that holds some
			// of them open would still let the others be deleted under it.
			defer func() {
				if gameGone {
					own.cleanUp(deps, launched.ProfileDir)
				} else {
					fmt.Fprintf(stderr, "%s game-suite: the run's mission copies are kept at %s because a game may still have them open. Remove the folder once no game is running\n", name, own.scratchDir)
				}
			}()
			gameGone = launched.Process.PID == 0 && !errors.Is(err, game.ErrIndeterminate)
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
			lap = gamesuite.NewLap(0, []gamesuite.LapStep{{Lap: "first", Name: lapStepNames[0], Result: gamesuite.NotRun, Detail: "the game's bridge was never reached"}})
		} else {
			suite.PID = launched.Process.PID
			if own != nil {
				if suite.OwnMissionDir, err = own.selectedDir(ctx, deps); err != nil {
					fmt.Fprintf(stderr, "%s game-suite: warning: the workspace this run made could not be read, so the cases that change the mission will not run: %v\n", name, err)
				}
			}
			// The cases run first: they expect the mission under the name it
			// was launched with, and a sync or restore opens it under another.
			report = gamesuite.Run(ctx, suite)
			if own != nil {
				lap = runLap(ctx, deps, suite.PID, own.rootDir, suiteWorkspaceName, filepath.Join(own.scratchDir, "scripts"), filepath.Join(own.scratchDir, "tests"),
					launched.BridgeWaited.Milliseconds())
			}
		}
	}
	report = report.WithLap(lap)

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
	fmt.Fprintf(stdout, "lap: %s\n", report.Lap.Result)
	if report.Lap.Detail != "" {
		fmt.Fprintf(stdout, "lap detail: %s\n", report.Lap.Detail)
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
		gameGone = true
		if stopped.Running {
			fmt.Fprintf(stdout, "Stopped the game (pid %d).\n", started.Process.PID)
		} else {
			fmt.Fprintf(stdout, "The game (pid %d) had already exited.\n", started.Process.PID)
		}
	}
	return code
}
