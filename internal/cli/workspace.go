package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/mission"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

type workspaceCommand struct {
	used, create, list   *bool
	createRoot, listRoot *string
	name, source         *string
	group                *ra.Cmd
	prune                pruneCommand
	seed                 newMissionCommand
}

type newMissionCommand struct {
	used                         *bool
	root, name, world, playerASL *string
}

type syncCommand struct {
	bridgeFlags
	discardUnsaved          *bool
	used                    *bool
	workspace, source, root *string
	files                   *[]string
}

type checkpointCommand struct {
	used, create, list   *bool
	createRoot, listRoot *string
	name, checkpoint     *string
	listWorkspace        *string
	group                *ra.Cmd
}

func workspaceRootFlag(cmd *ra.Cmd) *string {
	return must(ra.NewString("workspace-root").SetFlagOnly(true).SetOptional(true).
		SetUsage("Directory holding mission workspaces. Default: aarma/workspaces under Local AppData.").Register(cmd))
}

func registerWorkspace(root *ra.Cmd, stdout io.Writer) workspaceCommand {
	group := newCommand("workspace", "Manage copies of missions for Eden.", stdout)
	create := newCommand("create", "Copy a mission folder into a new workspace.", stdout)
	list := newCommand("list", "List the active missions in the workspace root.", stdout)
	return workspaceCommand{
		used: must(root.RegisterCmd(group)), group: group,
		create: must(group.RegisterCmd(create)), list: must(group.RegisterCmd(list)),
		createRoot: workspaceRootFlag(create), listRoot: workspaceRootFlag(list),
		name:   must(ra.NewString("name").SetUsage("Name of the new workspace.").Register(create)),
		source: must(ra.NewString("source-dir").SetUsage("Source folder containing mission.sqm.").Register(create)),
		prune:  registerPrune(group, stdout),
		seed:   registerNewMission(group, stdout),
	}
}

func registerNewMission(group *ra.Cmd, stdout io.Writer) newMissionCommand {
	cmd := newCommand("new", "Start a new workspace from a generated mission: one playable "+mission.PlayerClass+
		" on the named terrain and nothing else. Place everything else through Eden.", stdout)
	return newMissionCommand{
		used: must(group.RegisterCmd(cmd)), root: workspaceRootFlag(cmd),
		name: must(ra.NewString("name").SetUsage("Name of the new workspace.").Register(cmd)),
		world: must(ra.NewString("world").
			SetUsage("The terrain's world name, such as VR or Stratis. Not checked here: a wrong name shows when launch opens the mission.").Register(cmd)),
		playerASL: must(ra.NewString("player-position-asl-m").SetFlagOnly(true).SetOptional(true).
			SetDefault(positionText(mission.DefaultPlayerASL)).
			SetUsage("JSON triple [east,north,height above sea level], in meters, for the player unit. " +
				"The default is a spot on VR's ground. On another terrain without a known spot, keep the default, launch, " +
				"look a place up with dump terrain and terrain, then put the unit on the ground " +
				"with edit <id> position '[east,north,0]' --workspace <name>.").Register(cmd)),
	}
}

// newMissionResult is a workspace.Mission and what the generated mission
// holds, with what was not checked.
type newMissionResult struct {
	workspace.Mission
	World              string     `json:"world"`
	PlayerClass        string     `json:"player_class"`
	PlayerPositionASLM [3]float64 `json:"player_position_asl_m"`
	Notes              []string   `json:"notes"`
}

func (c newMissionCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	position, err := parseTriple(*c.playerASL)
	if err != nil {
		fmt.Fprintf(stderr, "%s workspace new: --player-position-asl-m: %v\n", name, err)
		return exitUsage
	}
	sqm, err := mission.Seed(*c.name, *c.world, position)
	if err != nil {
		fmt.Fprintf(stderr, "%s workspace new: %v\n", name, err)
		return exitUsage
	}
	return workspaceResult(stdout, stderr, "workspace new", deps, *c.root, func(store workspace.Store) (any, error) {
		created, err := store.CreateFromSQM(ctx, *c.name, mission.Folder(*c.name, *c.world), sqm)
		if err != nil {
			return nil, err
		}
		return newMissionResult{created, *c.world, mission.PlayerClass, position, []string{
			"The world name was not checked against the game's terrains. If launch cannot open the mission, check the name.",
			"The player's height is above sea level and was not fitted to the terrain. Read the unit's position in Eden and edit it onto the ground if it is not there.",
			"The game has loaded and previewed missions of this form on VR and Stratis. On another terrain, a preview is the first evidence that the world name and position work.",
		}}, nil
	})
}

func parseTriple(text string) ([3]float64, error) {
	// Pointers, because JSON null would otherwise decode as 0.
	var values []*float64
	if err := json.Unmarshal([]byte(text), &values); err != nil || len(values) != 3 || slices.Contains(values, nil) {
		return [3]float64{}, fmt.Errorf("want a JSON array of three numbers such as [4000,4000,5], got %q", text)
	}
	return [3]float64{*values[0], *values[1], *values[2]}, nil
}

func positionText(position [3]float64) string {
	text, _ := json.Marshal(position)
	return string(text)
}

func registerSync(root *ra.Cmd, stdout io.Writer) syncCommand {
	cmd := newCommand("sync", "Make a new copy of the workspace's mission with a batch of script, sound and conversation files installed, have Eden open it, and select it. Costs one full copy of the mission and one mission load, so save first: it is refused while Eden holds unsaved changes.", stdout)
	return syncCommand{
		bridgeFlags: registerBridgeFlags(cmd, "sync", "60s"), discardUnsaved: discardFlag(cmd),
		used: must(root.RegisterCmd(cmd)), root: workspaceRootFlag(cmd),
		workspace: must(ra.NewString("workspace").SetUsage("The workspace name.").Register(cmd)),
		source:    must(ra.NewString("source-dir").SetUsage("Directory containing the edited scripts, or the staging directory aarma voice build wrote.").Register(cmd)),
		files: must(ra.NewStringSlice("relative-file").SetOptional(true).
			SetUsage("Relative paths to install. Omit to install every script (.sqf, .sqs, .fsm, .hpp, .inc, description.ext), sound (.ogg, .wss, .wav) and conversation file (.bikb).").Register(cmd)),
	}
}

func registerCheckpoint(root *ra.Cmd, stdout io.Writer) checkpointCommand {
	group := newCommand("checkpoint", "Copy or list saved workspace mission files.", stdout)
	create := newCommand("create", "Copy the workspace mission files as they exist on disk.", stdout)
	list := newCommand("list", "List a workspace's saved copies.", stdout)
	return checkpointCommand{
		used: must(root.RegisterCmd(group)), group: group,
		create: must(group.RegisterCmd(create)), list: must(group.RegisterCmd(list)),
		createRoot: workspaceRootFlag(create), listRoot: workspaceRootFlag(list),
		name:          must(ra.NewString("workspace").SetUsage("The workspace name.").Register(create)),
		checkpoint:    must(ra.NewString("checkpoint").SetUsage("Name to give the checkpoint.").Register(create)),
		listWorkspace: must(ra.NewString("workspace").SetUsage("The workspace name.").Register(list)),
	}
}

func workspaceStore(deps Dependencies, dir string) (workspace.Store, error) {
	if dir == "" {
		local, err := deps.appData()
		if err != nil {
			return workspace.Store{}, fmt.Errorf("locate workspace root: %w. Use --workspace-root to select a directory", err)
		}
		dir = filepath.Join(local, name, "workspaces")
	}
	return workspace.Store{RootDir: dir, NewID: deps.NewID}, nil
}

func (deps Dependencies) appData() (string, error) {
	if deps.AppData != nil {
		return deps.AppData()
	}
	if deps.Game != nil {
		return deps.Game.LocalAppData()
	}
	return localstate.AppData()
}

func (c workspaceCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	switch {
	case *c.create:
		return workspaceResult(stdout, stderr, "workspace create", deps, *c.createRoot, func(store workspace.Store) (any, error) {
			return store.Create(ctx, *c.name, *c.source)
		})
	case *c.list:
		return workspaceResult(stdout, stderr, "workspace list", deps, *c.listRoot, func(store workspace.Store) (any, error) {
			return store.List(ctx)
		})
	case *c.seed.used:
		return c.seed.run(ctx, stdout, stderr, deps)
	case *c.prune.used:
		return c.prune.run(ctx, stdout, stderr, deps)
	}
	_ = parse(c.group, []string{"--help"})
	return 0
}

func (c syncCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	store, err := workspaceStore(deps, *c.root)
	if err != nil {
		return liveError(stderr, "sync", err)
	}
	opener := &copyOpener{deps: deps, driver: d, discardUnsaved: *c.discardUnsaved, began: d.Now()}
	mission, err := store.Sync(ctx, *c.workspace, *c.source, *c.files, opener.open)
	if err == nil && opener.scenario == "" && opener.note == "" {
		opener.note = "The files change nothing in the selected mission, so no copy was made."
	}
	if err == nil {
		mission = opener.settle(ctx, store, mission)
	}
	return opener.result(stdout, stderr, "sync", mission, err)
}

func (c checkpointCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	switch {
	case *c.create:
		return workspaceResult(stdout, stderr, "checkpoint create", deps, *c.createRoot, func(store workspace.Store) (any, error) {
			return store.Checkpoint(ctx, *c.name, *c.checkpoint, "")
		})
	case *c.list:
		return workspaceResult(stdout, stderr, "checkpoint list", deps, *c.listRoot, func(store workspace.Store) (any, error) {
			return store.Checkpoints(ctx, *c.listWorkspace)
		})
	}
	_ = parse(c.group, []string{"--help"})
	return 0
}

func workspaceResult(stdout, stderr io.Writer, command string, deps Dependencies, dir string, operation func(workspace.Store) (any, error)) int {
	store, err := workspaceStore(deps, dir)
	if err != nil {
		return liveError(stderr, command, err)
	}
	result, err := operation(store)
	if err != nil {
		return liveError(stderr, command, err)
	}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return liveError(stderr, command, fmt.Errorf("command completed, but its result could not be written: %w", err))
	}
	return 0
}
