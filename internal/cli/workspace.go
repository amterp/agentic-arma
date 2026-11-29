package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

type workspaceCommand struct {
	used, create, list   *bool
	createRoot, listRoot *string
	name, source         *string
	group                *ra.Cmd
	prune                pruneCommand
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
	}
}

func registerSync(root *ra.Cmd, stdout io.Writer) syncCommand {
	cmd := newCommand("sync", "Make a new copy of the workspace's mission with a batch of script files installed, have Eden open it, and select it. Costs one full copy of the mission and one mission load, so save first: it is refused while Eden holds unsaved changes.", stdout)
	return syncCommand{
		bridgeFlags: registerBridgeFlags(cmd, "sync", "60s"), discardUnsaved: discardFlag(cmd),
		used: must(root.RegisterCmd(cmd)), root: workspaceRootFlag(cmd),
		workspace: must(ra.NewString("workspace").SetUsage("The workspace name.").Register(cmd)),
		source:    must(ra.NewString("source-dir").SetUsage("Directory containing the edited scripts.").Register(cmd)),
		files: must(ra.NewStringSlice("relative-file").SetOptional(true).
			SetUsage("Relative paths to install. Omit to install all supported script files.").Register(cmd)),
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
		opener.note = "The scripts change nothing in the selected mission, so no copy was made."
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
