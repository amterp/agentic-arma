package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/buildversion"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/voice"
	"github.com/amterp/agentic-arma/internal/voice/fetch"
	"github.com/amterp/agentic-arma/internal/wiki"
	"github.com/amterp/ra"
)

const name = "aarma"
const exitFailed = 1
const exitUsage = 2

var parseMu sync.Mutex

type Dependencies struct {
	HTTP     wiki.Downloader
	CacheDir func() (string, error)
	HEMTT    check.Runner
	Bridge   client.Client
	Stdin    io.Reader
	Game     game.Host
	Clock    game.Clock
	Env      func(string) string
	// NewID returns a short random string for tasks and workspace copies.
	NewID         func() string
	LogProfileDir func(ownProfile bool) (string, error)
	Files         FileSystem
	// AppData overrides where the launch record and workspaces are kept.
	// Default: the host's Local AppData.
	AppData func() (string, error)
	// VoiceHTTP downloads the speech engine. Default: fetch.NewClient.
	VoiceHTTP fetch.Downloader
	// VoiceRunner starts speech engine programs. Default: voice.ExecRunner.
	VoiceRunner voice.Runner
	selection   *gameSelection
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer, deps Dependencies) int {
	root := newCommand(name, "Tools for building and checking single-player Arma 3 scenarios. Start with aarma guide.", stdout)
	version := must(ra.NewBool("version").SetFlagOnly(true).
		SetUsage("Print the build version.").Register(root))
	wiki := registerWiki(root, stdout)
	check := registerCheck(root, stdout)
	guide := registerGuide(root, stdout)
	status := registerLive(root, stdout, protocol.Status, "Check whether the selected Arma 3 bridge is ready. Use aarma games to list the running games.")
	exec := registerLive(root, stdout, protocol.Exec, "Run SQF in Eden or single-player Arma 3.")
	launch := registerLaunch(root, stdout)
	open := registerOpen(root, stdout)
	stop := registerStop(root, stdout)
	games := registerGames(root, stdout)
	closeWindow := registerCloseWindow(root, stdout)
	log := registerLog(root, stdout)
	gameSuite := registerGameSuite(root, stdout)
	workspaces := registerWorkspace(root, stdout)
	sync := registerSync(root, stdout)
	checkpoint := registerCheckpoint(root, stdout)
	authoredNotes := registerNotes(root, stdout)
	edit := registerEdit(root, stdout)
	scene := registerScene(root, stdout)
	place := registerEdenCreate(root, stdout, false)
	remove := registerDelete(root, stdout)
	group := registerGroup(root, stdout)
	waypoint := registerWaypoint(root, stdout)
	save := registerSave(root, stdout)
	screenshot := registerScreenshot(root, stdout)
	preview := registerPreview(root, stdout)
	wait := registerWait(root, stdout)
	restore := registerRestore(root, stdout)
	test := registerTest(root, stdout)
	dump := registerDump(root, stdout)
	find := registerFind(root, stdout)
	classes := registerClasses(root, stdout)
	terrain := registerTerrain(root, stdout)
	functions := registerFunctions(root, stdout)
	modules := registerModules(root, stdout)
	music := registerMusic(root, stdout)
	trigger := registerTrigger(root, stdout)
	attributes := registerAttributes(root, stdout)
	connect := registerConnect(root, stdout)
	connections := registerConnections(root, stdout)
	player := registerPlayer(root, stdout)
	playable := registerPlayable(root, stdout)
	mission := registerMission(root, stdout)
	playthroughs := registerPlaythrough(root, stdout)
	say := registerSay(root, stdout)
	preferences := registerPreferences(root, stdout)
	voiceCmd := registerVoice(root, stdout)
	if len(args) == 0 {
		args = []string{"--help"}
	}
	err := parse(root, args)
	if errors.Is(err, ra.HelpInvokedErr) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return exitUsage
	}
	deps = bindGameSelection(deps)
	if *version {
		fmt.Fprintln(stdout, name, buildversion.Value)
		return 0
	}
	if *wiki.used {
		return wiki.run(ctx, stdout, stderr, deps)
	}
	if *check.used {
		return check.run(ctx, stdout, stderr, deps)
	}
	if *guide.used {
		return guide.run(stdout, stderr)
	}
	if *status.used {
		return status.run(ctx, stdout, stderr, deps)
	}
	if *exec.used {
		return exec.run(ctx, stdout, stderr, deps)
	}
	if *launch.used {
		return launch.run(ctx, stdout, stderr, deps)
	}
	if *open.used {
		return open.run(ctx, stdout, stderr, deps)
	}
	if *stop.used {
		return stop.run(ctx, stdout, stderr, deps)
	}
	if *games.used {
		return games.run(ctx, stdout, stderr, deps)
	}
	if *closeWindow.used {
		return closeWindow.run(deps)
	}
	if *log.used {
		return log.run(ctx, stdout, stderr, deps)
	}
	if *gameSuite.used {
		return gameSuite.run(ctx, stdout, stderr, deps)
	}
	if *workspaces.used {
		return workspaces.run(ctx, stdout, stderr, deps)
	}
	if *sync.used {
		return sync.run(ctx, stdout, stderr, deps)
	}
	if *checkpoint.used {
		return checkpoint.run(ctx, stdout, stderr, deps)
	}
	if *authoredNotes.used {
		return authoredNotes.run(ctx, stdout, stderr, deps)
	}
	if *edit.used {
		return edit.run(ctx, stdout, stderr, deps)
	}
	if *scene.used {
		return scene.run(ctx, stdout, stderr, deps)
	}
	if *place.used {
		return place.run(ctx, stdout, stderr, deps)
	}
	if *remove.used {
		return remove.run(ctx, stdout, stderr, deps)
	}
	if *group.used {
		return group.run(ctx, stdout, stderr, deps)
	}
	if *waypoint.used {
		return waypoint.run(ctx, stdout, stderr, deps)
	}
	if *save.used {
		return save.run(ctx, stdout, stderr, deps)
	}
	if *say.used {
		return say.run(ctx, stdout, stderr, deps)
	}
	if *screenshot.used {
		return screenshot.run(ctx, stdout, stderr, deps)
	}
	if *preview.used {
		return preview.run(ctx, stdout, stderr, deps)
	}
	if *wait.used {
		return wait.run(ctx, stdout, stderr, deps)
	}
	if *restore.used {
		return restore.run(ctx, stdout, stderr, deps)
	}
	if *test.used {
		return test.run(ctx, stdout, stderr, deps)
	}
	if *dump.used {
		return dump.run(ctx, stdout, stderr, deps)
	}
	if *find.used {
		return find.run(ctx, stdout, stderr, deps)
	}
	if *classes.used {
		return classes.run(ctx, stdout, stderr, deps)
	}
	if *terrain.used {
		return terrain.run(ctx, stdout, stderr, deps)
	}
	if *functions.used {
		return functions.run(ctx, stdout, stderr, deps)
	}
	if *modules.used {
		return modules.run(ctx, stdout, stderr, deps)
	}
	if *music.used {
		return music.run(ctx, stdout, stderr, deps)
	}
	if *trigger.used {
		return trigger.run(ctx, stdout, stderr, deps)
	}
	if *attributes.used {
		return attributes.run(ctx, stdout, stderr, deps)
	}
	if *connect.used {
		return connect.run(ctx, stdout, stderr, deps)
	}
	if *connections.used {
		return connections.run(ctx, stdout, stderr, deps)
	}
	if *player.used {
		return player.run(ctx, stdout, stderr, deps)
	}
	if *playable.used {
		return playable.run(ctx, stdout, stderr, deps)
	}
	if *mission.used {
		return mission.run(ctx, stdout, stderr, deps)
	}
	if *playthroughs.used {
		return playthroughs.run(ctx, stdout, stderr, deps)
	}
	if *preferences.used {
		return preferences.run(stdout, stderr, deps)
	}
	if *voiceCmd.used {
		return voiceCmd.run(ctx, stdout, stderr, deps)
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

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
