package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

// The three points a launch can reach, named the same way in every output.
const (
	stageNoProcess = "no process"
	stageNoBridge  = "process but no bridge"
	stageReady     = "bridge ready"
)

type launchFlags struct {
	gameDir, bridgeMod, profileDir *string
	waitSeconds, bridgeWaitSeconds *int
}

func registerLaunchFlags(cmd *ra.Cmd) launchFlags {
	return launchFlags{
		gameDir: must(gameDirFlag().Register(cmd)),
		bridgeMod: must(ra.NewString("bridge-mod").SetFlagOnly(true).SetOptional(true).
			SetUsage("The bridge mod's directory. Default: AARMA_BRIDGE_MOD, else @aarma beside this program.").Register(cmd)),
		profileDir: must(ra.NewString("profile-dir").SetFlagOnly(true).SetOptional(true).
			SetUsage("Profile directory for the game. Default: aarma's own, kept apart from the player's and reused between launches.").Register(cmd)),
		waitSeconds: must(ra.NewInt("wait-seconds").SetFlagOnly(true).SetOptional(true).SetDefault(30).
			SetMin(1, true).SetMax(600, true).SetUsage("How long to wait for the game's process to appear.").Register(cmd)),
		bridgeWaitSeconds: must(ra.NewInt("bridge-wait-seconds").SetFlagOnly(true).SetOptional(true).SetDefault(120).
			SetMin(1, true).SetMax(600, true).SetUsage("How long to wait, once the process is up, for the bridge to answer.").Register(cmd)),
	}
}

func (flags launchFlags) options(deps Dependencies) game.LaunchOptions {
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	return game.LaunchOptions{
		GameDir:    orEnv(deps, *flags.gameDir, "AARMA_GAME_DIR"),
		BridgeMod:  orEnv(deps, *flags.bridgeMod, "AARMA_BRIDGE_MOD"),
		ProfileDir: *flags.profileDir,
		Wait:       time.Duration(*flags.waitSeconds) * time.Second,
		BridgeWait: time.Duration(*flags.bridgeWaitSeconds) * time.Second,
		TaskID:     deps.NewID(),
		BridgeReady: func(ctx context.Context, process game.Process) (game.BridgeState, error) {
			if deps.selection != nil {
				deps.selection.pin(process)
			}
			status, err := bridge.Status(ctx, client.Target{PID: process.PID, Timeout: 2 * time.Second})
			if err != nil {
				return game.BridgeState{}, err
			}
			return game.BridgeState{Mode: string(status.Mode), Generation: status.Generation.Process + "/" + status.Generation.Session}, nil
		},
	}
}

type launchCommand struct {
	launchFlags
	used, ownProfile, play, playProfile, allowOriginalMission *bool
	mission, workspaceName, workspaceRoot                     *string
	mods                                                      *[]string
	parallel                                                  *string
}

func registerLaunch(root *ra.Cmd, stdout io.Writer) launchCommand {
	cmd := newCommand("launch", "Start the game in the desktop session with the bridge mod loaded. Use --workspace to open a mission in Eden and wait for the bridge.", stdout)
	return launchCommand{
		used: must(root.RegisterCmd(cmd)),
		mission: must(ra.NewString("mission").SetOptional(true).
			SetUsage("Active workspace mission folder or mission.sqm.").Register(cmd)),
		workspaceName: must(ra.NewString("workspace").SetFlagOnly(true).SetOptional(true).
			SetExcludes([]string{"mission", "allow-original-mission"}).
			SetUsage("Open this workspace's active mission in Eden.").Register(cmd)),
		workspaceRoot: workspaceRootFlag(cmd),
		allowOriginalMission: must(ra.NewBool("allow-original-mission").SetFlagOnly(true).
			SetUsage("Allow opening a mission outside the workspace root.").Register(cmd)),
		launchFlags: registerLaunchFlags(cmd),
		parallel: must(ra.NewString("parallel").SetFlagOnly(true).SetOptional(true).
			SetRequires([]string{"workspace"}).SetExcludes([]string{"play", "own-profile", "profile-dir"}).
			SetRegexConstraint(parallelProfileName).
			SetUsage("Start an additional game using this named managed profile. Use lowercase letters, digits, hyphens or underscores.").Register(cmd)),
		mods: must(ra.NewStringSlice("mod").SetFlagOnly(true).SetOptional(true).
			SetUsage("A further mod directory to load. Repeatable. No other mod is loaded.").Register(cmd)),
		ownProfile: must(ra.NewBool("own-profile").
			SetUsage("Use the player's own profile and settings.").Register(cmd)),
		play: must(ra.NewBool("play").
			SetUsage("For a person who will play: start at full size, not in a window, on the player's own profile and settings unless --profile-dir or --play-profile names another.").Register(cmd)),
		playProfile: must(ra.NewBool("play-profile").SetFlagOnly(true).
			SetRequires([]string{"play"}).SetExcludes([]string{"profile-dir", "own-profile"}).
			SetUsage("With --play: use aarma's own profile for playing, kept apart from the player's, instead of the player's.").Register(cmd)),
	}
}

func gameDirFlag() *ra.StringFlag {
	return ra.NewString("game-dir").SetFlagOnly(true).SetOptional(true).
		SetUsage("The Arma 3 install directory. Default: AARMA_GAME_DIR, else the one the game recorded on this machine.")
}

func (command launchCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if *command.ownProfile && *command.profileDir != "" {
		fmt.Fprintf(stderr, "%s launch: --own-profile and --profile-dir cannot be used together\n", name)
		return exitUsage
	}
	options := command.options(deps)
	options.Mission, options.Mods, options.Play, options.PlayProfile = *command.mission, *command.mods, *command.play, *command.playProfile
	if *command.parallel != "" {
		if *command.workspaceName == "" {
			fmt.Fprintf(stderr, "%s launch: --parallel needs a workspace name\n", name)
			return exitUsage
		}
		local, err := deps.appData()
		if err != nil {
			return liveError(stderr, "launch", err)
		}
		options.Parallel = true
		options.ProfileDir = parallelProfile(local, *command.parallel)
	} else if options.ProfileDir != "" {
		if err := refuseParallelProfile(deps, options.ProfileDir); err != nil {
			return liveError(stderr, "launch", err)
		}
	}
	// A person who plays gets the profile they play with from Steam.
	options.OwnProfile = *command.ownProfile || options.Play && !options.PlayProfile && options.ProfileDir == ""
	var selected workspace.Mission
	var active workspace.ActiveMission
	if options.Mission != "" || *command.workspaceName != "" {
		var err error
		active, err = command.selectMission(ctx, deps)
		if err != nil {
			fmt.Fprintf(stderr, "%s launch: %v\n", name, err)
			return exitFailed
		}
		if active.MissionPath != "" {
			defer active.Close()
			selected = active.Mission
			options.Mission = active.MissionPath
		}
	}
	reservation := launchReservation{deps: deps, active: active, named: options.Parallel}
	options.Reserve = reservation.reserve
	options.RecordLaunch = reservation.record
	launched, err := game.Launch(ctx, deps.Game, deps.Clock, options)
	for _, warning := range launched.Warnings {
		fmt.Fprintf(stderr, "%s launch: warning: %s\n", name, warning)
	}
	if err != nil && launched.Process.PID == 0 {
		var running *game.AlreadyRunning
		if *command.workspaceName != "" && errors.As(err, &running) {
			if len(running.Processes) == 1 {
				p := running.Processes[0]
				fmt.Fprintf(stderr, "%s launch: a game is already running (pid %d, session %d). To switch workspaces with the current launch settings, use `aarma open %s` in Eden%s.\n",
					name, p.PID, p.Session, *command.workspaceName, workspaceRootHint(*command.workspaceRoot))
			} else {
				fmt.Fprintf(stderr, "%s launch: %v. To switch workspaces, use `aarma open %s --pid <pid>` in Eden%s.\n",
					name, running, *command.workspaceName, workspaceRootHint(*command.workspaceRoot))
			}
			return exitFailed
		}
		fmt.Fprintf(stderr, "%s launch: %v\n", name, err)
		if errors.Is(err, game.ErrIndeterminate) {
			fmt.Fprintf(stderr, "stage: %s\nexecutable: %s\narguments: %s\n", stageNoProcess, launched.Executable, launched.Arguments)
			if active.MissionPath != "" {
				fmt.Fprintf(stderr, "workspace_claim: %s\n", active.GameClaimPath())
			}
			if options.Parallel {
				fmt.Fprintf(stderr, "profile_reservation: %s\n", filepath.Join(launched.ProfileDir, parallelRecordFile))
			}
			if active.MissionPath != "" || options.Parallel {
				fmt.Fprintln(stderr, "Keep these files until you confirm the scheduled task and its possible game are gone. See `aarma guide recover`.")
			}
		}
		return exitFailed
	}
	fmt.Fprintf(stdout, "Started the game.\nstage: %s\n", launchStage(launched, err))
	printLaunched(stdout, launched)
	if options.Play && err == nil && launched.Bridge != (game.BridgeState{}) {
		warnProfileAspect(ctx, stderr, deps, launched.Process.PID)
	}
	if selected.Workspace != "" {
		revision, readNow := selected.RevisionSHA256, false
		if err == nil && launched.Bridge.Mode == string(protocol.Eden) {
			settled, settledRevision := settle(ctx, settleDriver(deps, launched.Process.PID), active)
			if settledRevision != "" {
				revision, readNow = settledRevision, true
			}
			fmt.Fprintf(stdout, "settling_save: %s\n", settled.Outcome)
			if settled.ContentsChanged != nil {
				fmt.Fprintf(stdout, "settling_save_changed_contents: %t\n", *settled.ContentsChanged)
			}
			if settled.Message != "" {
				fmt.Fprintf(stderr, "%s launch: warning: %s\n", name, settled.Message)
			}
		}
		fmt.Fprintf(stdout, "workspace: %s\nrevision_sha256: %s\n", selected.Workspace, revision)
		// The digest from before the game started is not noted as of now:
		// the editor has had the mission open since.
		noted, noteErr := revision, error(nil)
		if !readNow {
			noted, noteErr = active.Revision(ctx)
		}
		if noteErr == nil {
			noteErr = active.NoteRevision(noted, deps.Clock.Now())
		}
		if noteErr != nil {
			fmt.Fprintf(stderr, "%s launch: warning: the revision was not noted in the workspace: %v. A playthrough of this launch may read files_changed_since after the editor saves the same scene again.\n", name, noteErr)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s launch: %v\n", name, err)
		return exitFailed
	}
	return 0
}

func (command launchCommand) selectMission(ctx context.Context, deps Dependencies) (workspace.ActiveMission, error) {
	store, err := workspaceStore(deps, *command.workspaceRoot)
	if err != nil {
		return workspace.ActiveMission{}, err
	}
	if *command.workspaceName != "" {
		return store.Active(ctx, *command.workspaceName)
	}
	active, err := store.ResolveMission(ctx, *command.mission)
	if errors.Is(err, workspace.ErrOutside) {
		if *command.allowOriginalMission {
			return workspace.ActiveMission{}, nil
		}
		return workspace.ActiveMission{}, fmt.Errorf("mission %q is outside the workspace root. Use --workspace or pass --allow-original-mission explicitly", filepath.Clean(*command.mission))
	}
	return active, err
}

// aspectTolerance is how far the profile's aspect ratio may be from the
// screen's before launch warns. A profile made for the screen agreed with
// it to the five decimals getResolution prints.
const aspectTolerance = 0.01

// warnProfileAspect warns when the profile the game started on was made for
// a screen of another shape, so the game draws its interface in part of
// the screen. The profile keeps the aspect ratio of the first run that made
// it, whatever size the game opens at later.
func warnProfileAspect(ctx context.Context, stderr io.Writer, deps Dependencies, pid uint32) {
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	reply, err := bridge.Exec(ctx, client.Target{PID: pid, Timeout: 10 * time.Second}, client.ResolutionScript)
	var screen screenShape
	if err == nil {
		screen, err = readScreenShape(reply)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s launch: warning: the profile's aspect ratio was not compared with the screen's: %v. If the game's interface fills only part of the screen, set Options > Video > Aspect Ratio to Auto in the game.\n", name, err)
		return
	}
	if math.Abs(screen.profileAspect/screen.aspect()-1) > aspectTolerance {
		fmt.Fprintf(stderr, "%s launch: warning: the profile's aspect ratio is %.2f but the screen's is %.2f (%.0fx%.0f), so the game draws its interface in part of the screen. Set Options > Video > Aspect Ratio to Auto in the game; %s changes no profile setting.\n",
			name, screen.profileAspect, screen.aspect(), screen.width, screen.height, name)
	}
}

type screenShape struct {
	width, height, profileAspect float64
}

func (s screenShape) aspect() float64 { return s.width / s.height }

func readScreenShape(reply protocol.ExecReply) (screenShape, error) {
	if reply.Outcome != protocol.Completed || reply.Value == nil {
		return screenShape{}, fmt.Errorf("the game did not answer getResolution (%s)", reply.Outcome)
	}
	var values []json.RawMessage
	if err := json.Unmarshal([]byte(*reply.Value), &values); err != nil || len(values) < 5 {
		return screenShape{}, fmt.Errorf("getResolution returned %q, not the array of ten values the game gives", *reply.Value)
	}
	var shape screenShape
	for _, item := range []struct {
		i     int
		field *float64
	}{{0, &shape.width}, {1, &shape.height}, {4, &shape.profileAspect}} {
		if i, field := item.i, item.field; json.Unmarshal(values[i], field) != nil || *field <= 0 {
			return screenShape{}, fmt.Errorf("getResolution returned %q, whose item %d is not a positive number", *reply.Value, i)
		}
	}
	return shape, nil
}

// settleSeconds bounds the settling save after a launch; a save of a
// mission Eden has just loaded took about a second.
const settleSeconds = 30

func settleDriver(deps Dependencies, pid uint32) drive.Driver {
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	return drive.Driver{Bridge: bridge, PID: pid, Sleep: deps.Clock.Sleep, Now: deps.Clock.Now,
		Deadline: deps.Clock.Now().Add(settleSeconds * time.Second)}
}

func launchStage(launched game.Launched, err error) string {
	switch {
	case err != nil:
		return stageNoBridge
	case launched.Bridge != (game.BridgeState{}):
		return fmt.Sprintf("%s (mode %s, after %.1f seconds)", stageReady, launched.Bridge.Mode, launched.BridgeWaited.Seconds())
	}
	return stageNoBridge + " (not waited for: the bridge does not serve at the main menu)"
}

func printLaunched(stdout io.Writer, launched game.Launched) {
	profile := launched.ProfileDir
	if profile == "" {
		profile = "the player's own"
	}
	mission := launched.Mission
	if mission == "" {
		mission = "none (main menu)"
	}
	fmt.Fprintf(stdout, "pid: %d\nsession: %d\nexecutable: %s\narguments: %s\nmission: %s\nprofile: %s\nmods: %s\n",
		launched.Process.PID, launched.Process.Session, launched.Executable, launched.Arguments,
		mission, profile, strings.Join(launched.Mods, "\n      "))
}

func orEnv(deps Dependencies, value, variable string) string {
	if value == "" && deps.Env != nil {
		return deps.Env(variable)
	}
	return value
}
