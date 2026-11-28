package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/ra"
)

type launchCommand struct {
	used, ownProfile                        *bool
	mission, gameDir, bridgeMod, profileDir *string
	mods                                    *[]string
	waitSeconds                             *int
}

func registerLaunch(root *ra.Cmd, stdout io.Writer) launchCommand {
	cmd := newCommand("launch", "Start the game in the desktop session with the bridge mod loaded.", stdout)
	return launchCommand{
		used: must(root.RegisterCmd(cmd)),
		mission: must(ra.NewString("mission").SetOptional(true).
			SetUsage("Mission folder or mission.sqm to open in Eden. Without one the game starts at the main menu.").Register(cmd)),
		gameDir: must(gameDirFlag().Register(cmd)),
		bridgeMod: must(ra.NewString("bridge-mod").SetFlagOnly(true).SetOptional(true).
			SetUsage("The bridge mod's directory. Default: AARMA_BRIDGE_MOD, else @aarma beside this program.").Register(cmd)),
		mods: must(ra.NewStringSlice("mod").SetFlagOnly(true).SetOptional(true).
			SetUsage("A further mod directory to load. Repeatable. No other mod is loaded.").Register(cmd)),
		profileDir: must(ra.NewString("profile-dir").SetFlagOnly(true).SetOptional(true).
			SetUsage("Profile directory for the game. Default: aarma's own, kept apart from the player's and reused between launches.").Register(cmd)),
		ownProfile: must(ra.NewBool("own-profile").
			SetUsage("Use the player's own profile and settings.").Register(cmd)),
		waitSeconds: must(ra.NewInt("wait-seconds").SetFlagOnly(true).SetOptional(true).SetDefault(30).
			SetMin(1, true).SetMax(600, true).SetUsage("How long to wait for the game's process to appear.").Register(cmd)),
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
	launched, err := game.Launch(ctx, deps.Game, deps.Clock, game.LaunchOptions{
		Mission:    *command.mission,
		GameDir:    orEnv(deps, *command.gameDir, "AARMA_GAME_DIR"),
		BridgeMod:  orEnv(deps, *command.bridgeMod, "AARMA_BRIDGE_MOD"),
		Mods:       *command.mods,
		ProfileDir: *command.profileDir,
		OwnProfile: *command.ownProfile,
		Wait:       time.Duration(*command.waitSeconds) * time.Second,
		TaskID:     deps.NewID(),
	})
	for _, warning := range launched.Warnings {
		fmt.Fprintf(stderr, "%s launch: warning: %s\n", name, warning)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s launch: %v\n", name, err)
		if launched.Executable != "" && launched.Arguments != "" {
			fmt.Fprintf(stderr, "executable: %s\narguments: %s\n", launched.Executable, launched.Arguments)
		}
		return exitFailed
	}
	profile := launched.ProfileDir
	if profile == "" {
		profile = "the player's own"
	}
	mission := launched.Mission
	if mission == "" {
		mission = "none (main menu)"
	}
	fmt.Fprintf(stdout, "Started the game.\npid: %d\nsession: %d\nexecutable: %s\narguments: %s\nmission: %s\nprofile: %s\nmods: %s\n",
		launched.Process.PID, launched.Process.Session, launched.Executable, launched.Arguments,
		mission, profile, strings.Join(launched.Mods, "\n      "))
	return 0
}

func orEnv(deps Dependencies, value, variable string) string {
	if value == "" && deps.Env != nil {
		return deps.Env(variable)
	}
	return value
}
