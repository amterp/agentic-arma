package cli

import (
	"context"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gameproc"
	"github.com/amterp/ra"
)

// A larger number would wrap to another pid when narrowed to Windows' 32 bits.
const maxPID = math.MaxUint32

const stopWait = 20 * time.Second

type stopCommand struct {
	used, kill, noKill *bool
	gameDir            *string
	pid, waitSeconds   *int
}

func registerStop(root *ra.Cmd, stdout io.Writer) stopCommand {
	cmd := newCommand("stop", "Ask the game to close, and end its process if it does not.", stdout)
	return stopCommand{
		used:    must(root.RegisterCmd(cmd)),
		gameDir: must(gameDirFlag().Register(cmd)),
		pid: must(ra.NewInt("pid").SetFlagOnly(true).SetOptional(true).SetDefault(0).SetMin(0, true).SetMax(maxPID, true).
			SetUsage("Which game to stop, when more than one is running.").Register(cmd)),
		waitSeconds: must(ra.NewInt("wait-seconds").SetFlagOnly(true).SetOptional(true).SetDefault(20).
			SetMin(1, true).SetMax(600, true).SetUsage("How long to wait for the game to close before ending its process.").Register(cmd)),
		kill: must(ra.NewBool("kill").
			SetUsage("End the process without asking the game to close. Unsaved work is lost.").Register(cmd)),
		noKill: must(ra.NewBool("no-kill").
			SetUsage("Never end the process: fail if the game does not close when asked.").Register(cmd)),
	}
}

func (command stopCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if *command.kill && *command.noKill {
		fmt.Fprintf(stderr, "%s stop: --kill and --no-kill cannot be used together\n", name)
		return exitUsage
	}
	pid := uint32(*command.pid)
	var createdFiletime100ns uint64
	if pid == 0 && deps.selection != nil {
		processes, err := ownedGames(ctx, deps.Game)
		if err != nil {
			fmt.Fprintf(stderr, "%s stop: %v\n", name, err)
			return exitFailed
		}
		if len(processes) > 1 {
			fmt.Fprintf(stderr, "%s stop: %v\n", name, gameproc.Ambiguous(processes))
			return exitFailed
		}
		if len(processes) == 0 {
			fmt.Fprintln(stdout, "No game is running.")
			return 0
		}
		if len(processes) == 1 {
			process := processes[0]
			local, err := deps.appData()
			if err != nil {
				return liveError(stderr, "stop", err)
			}
			record, err := implicitLaunch(local, process)
			if err != nil {
				fmt.Fprintf(stderr, "%s stop: %v\n", name, err)
				return exitFailed
			}
			if record != nil && record.Play {
				fmt.Fprintf(stderr, "%s stop: select the game to stop with --pid %d\n", name, process.PID)
				return exitFailed
			}
			pid = process.PID
			createdFiletime100ns = process.CreatedTicks
		}
	}
	stopped, err := game.Stop(ctx, deps.Game, deps.Clock, game.StopOptions{
		GameDir:      orEnv(deps, *command.gameDir, "AARMA_GAME_DIR"),
		PID:          pid,
		CreatedTicks: createdFiletime100ns,
		Wait:         time.Duration(*command.waitSeconds) * time.Second,
		Kill:         *command.kill,
		NoKill:       *command.noKill,
		TaskID:       deps.NewID(),
	})
	for _, warning := range stopped.Warnings {
		fmt.Fprintf(stderr, "%s stop: warning: %s\n", name, warning)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s stop: %v\n", name, err)
		return exitFailed
	}
	if !stopped.Running {
		fmt.Fprintln(stdout, "No game is running.")
		return 0
	}
	how := "The game closed when asked."
	if stopped.Ended && *command.kill {
		how = "The game's process was ended without asking it to close."
	} else if stopped.Ended {
		how = "The game was asked to close, did not, and its process was ended."
	}
	fmt.Fprintf(stdout, "%s\npid: %d\nseconds: %.1f\n", how, stopped.Process.PID, stopped.Took.Seconds())
	return 0
}

// closeWindowCommand is what `stop` runs inside the desktop session, where
// the game's window lives. It is hidden because nothing else should call it.
type closeWindowCommand struct {
	used         *bool
	pid, created *int
	image        *string
}

func registerCloseWindow(root *ra.Cmd, stdout io.Writer) closeWindowCommand {
	cmd := newCommand("close-window", "Internal: post a close request to the game's main window.", stdout).SetHidden(true)
	return closeWindowCommand{
		used:    must(root.RegisterCmd(cmd)),
		pid:     must(ra.NewInt("pid").SetFlagOnly(true).SetMin(1, true).SetMax(maxPID, true).Register(cmd)),
		created: must(ra.NewInt("created").SetFlagOnly(true).SetMin(1, true).Register(cmd)),
		image:   must(ra.NewString("image").SetFlagOnly(true).Register(cmd)),
	}
}

func (command closeWindowCommand) run(deps Dependencies) int {
	if !game.IsGameImage(*command.image) {
		return game.CloseWrongProcess
	}
	return deps.Game.CloseMainWindow(game.Process{
		PID: uint32(*command.pid), CreatedTicks: uint64(*command.created), Image: *command.image,
	})
}
