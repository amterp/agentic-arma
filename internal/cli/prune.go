package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/winfs"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

type pruneCommand struct {
	used, apply     *bool
	workspace, root *string
	copies          *[]string
}

func registerPrune(group *ra.Cmd, stdout io.Writer) pruneCommand {
	cmd := newCommand("prune", "Show which old mission copies could be removed. Pass --apply to remove them.", stdout)
	return pruneCommand{
		used: must(group.RegisterCmd(cmd)), root: workspaceRootFlag(cmd),
		workspace: must(ra.NewString("workspace").SetUsage("The workspace name.").Register(cmd)),
		apply:     must(ra.NewBool("apply").SetFlagOnly(true).SetUsage("Remove the eligible copies.").Register(cmd)),
		copies: must(ra.NewStringSlice("copy").SetFlagOnly(true).SetOptional(true).
			SetUsage("Consider only this copy ID, including for explicit discard with --apply. Repeat to select multiple IDs.").Register(cmd)),
	}
}

func (c pruneCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	const command = "workspace prune"
	store, err := workspaceStore(deps, *c.root)
	if err != nil {
		return liveError(stderr, command, err)
	}
	profiles := pruneProfiles{deps: deps}
	result, err := store.Prune(ctx, *c.workspace, workspace.PruneOptions{
		Apply: *c.apply, CopyIDs: *c.copies, Links: profiles.links,
	})
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, command, err)
		if len(result.Copies) == 0 {
			return exitFailed
		}
	}
	if !printJSON(stdout, stderr, command, result) {
		return exitIncomplete
	}
	if err != nil || result.Failed() {
		return exitFailed
	}
	return 0
}

type pruneProfiles struct {
	deps             Dependencies
	loadErr          error
	loaded           bool
	gameMayBeRunning bool
	uncertain        string
	junctions        []pruneJunction
}

func (p *pruneProfiles) load(ctx context.Context) error {
	if p.deps.Game == nil {
		p.uncertain = "could not determine whether the game is running"
		return nil
	}
	processes, err := p.deps.Game.Processes(ctx)
	if err != nil {
		p.uncertain = fmt.Sprintf("could not list running games: %v", err)
		return nil
	}
	local, err := p.deps.appData()
	if err != nil {
		return err
	}
	record, err := readLaunchRecord(local)
	if err != nil {
		return fmt.Errorf("read last launch: %w", err)
	}
	p.gameMayBeRunning = len(processes) > 0 || record != nil && record.State == launchIndeterminate
	if len(processes) > 0 && (len(processes) != 1 || record == nil || !record.ManagedProfile ||
		record.PID != processes[0].PID || record.CreatedFiletime100ns != processes[0].CreatedTicks) {
		p.uncertain = "the running game could not be matched to aarma's managed profile"
		return nil
	}
	profile := gamelog.ProfilePath(local, false)
	p.junctions, err = pruneJunctions(profile)
	if err != nil {
		return err
	}
	if record != nil && record.ManagedProfile && !sameDir(profile, record.ReportDir) {
		other, err := pruneJunctions(record.ReportDir)
		if err != nil {
			return err
		}
		p.junctions = append(p.junctions, other...)
	}
	return nil
}

func (p *pruneProfiles) links(ctx context.Context, missionDir string, isolated bool) (workspace.PruneLinks, error) {
	if !p.loaded {
		p.loaded, p.loadErr = true, p.load(ctx)
	}
	if p.loadErr != nil || p.uncertain != "" {
		return workspace.PruneLinks{HeldReason: p.uncertain}, p.loadErr
	}
	var matched []pruneJunction
	for _, junction := range p.junctions {
		if sameDir(junction.target, missionDir) || isolated && isolatedJunction(junction.target, missionDir) {
			matched = append(matched, junction)
		}
	}
	if len(matched) == 0 {
		return workspace.PruneLinks{}, nil
	}
	if p.gameMayBeRunning && !isolated {
		return workspace.PruneLinks{HeldReason: "the game can still open this copy through a junction"}, nil
	}
	return workspace.PruneLinks{Remove: func() error {
		var result error
		for _, junction := range matched {
			result = errors.Join(result, junction.remove(p.deps.Files.orDefault().Unlink))
		}
		return result
	}}, nil
}

type pruneJunction struct {
	path, target string
	info, parent fs.FileInfo
}

func pruneJunctions(profile string) ([]pruneJunction, error) {
	info, err := os.Lstat(profile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("managed profile %q must be an ordinary directory", profile)
	}
	root, err := os.OpenRoot(profile)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	users, err := root.Lstat("Users")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !users.IsDir() {
		return nil, fmt.Errorf("Users in managed profile %q must be an ordinary directory", profile)
	}
	entries, err := fs.ReadDir(root.FS(), "Users")
	if err != nil {
		return nil, err
	}
	var result []pruneJunction
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join("Users", entry.Name(), "missions")
		missions, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !missions.IsDir() {
			return nil, fmt.Errorf("%q must be an ordinary directory", filepath.Join(profile, dir))
		}
		list, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			if item.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			path := filepath.Join(profile, dir, item.Name())
			target, err := winfs.JunctionTarget(path)
			if err != nil {
				return nil, err
			}
			if target != "" {
				info, err := item.Info()
				if err != nil {
					return nil, err
				}
				result = append(result, pruneJunction{path, target, info, missions})
			}
		}
	}
	return result, nil
}

func isolatedJunction(target, missionDir string) bool {
	if !filepath.IsAbs(target) {
		return false
	}
	targetCopy := filepath.Dir(target)
	copies := filepath.Dir(filepath.Dir(missionDir))
	if !sameDir(filepath.Dir(targetCopy), copies) {
		return false
	}
	expected := filepath.Join(copies, filepath.Base(targetCopy), filepath.Base(target))
	relative, err := filepath.Rel(expected, missionDir)
	return err == nil && relative == "."
}

func (j pruneJunction) remove(unlink func(string) error) error {
	info, err := os.Lstat(j.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	parent, err := os.Lstat(filepath.Dir(j.path))
	if err != nil {
		return err
	}
	target, err := winfs.JunctionTarget(j.path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, j.info) || !os.SameFile(parent, j.parent) || target != j.target {
		return fmt.Errorf("junction %q changed before it could be removed", j.path)
	}
	if err := unlink(j.path); err != nil {
		return fmt.Errorf("remove junction %q: %w", j.path, err)
	}
	return nil
}
