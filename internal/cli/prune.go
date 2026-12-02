package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	profiles := pruneProfiles{deps: deps, apply: *c.apply}
	defer profiles.close()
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
	deps            Dependencies
	apply           bool
	unlock          func()
	loadErr         error
	loaded          bool
	uncertain       string
	record          *launchRecord
	pendingParallel bool
	redirectedUsers bool
	junctions       []pruneJunction
}

func (p *pruneProfiles) close() {
	if p.unlock != nil {
		p.unlock()
	}
}

func (p *pruneProfiles) load(ctx context.Context) error {
	if p.deps.Game == nil {
		p.uncertain = "could not determine whether the game is running"
		return nil
	}
	if p.apply {
		unlock, err := p.deps.Game.Lock(ctx)
		if err != nil {
			p.uncertain = fmt.Sprintf("could not exclude a concurrent launch: %v", err)
			return nil
		}
		p.unlock = unlock
	}
	local, err := p.deps.appData()
	if err != nil {
		return err
	}
	record, err := readLaunchRecord(local)
	if err != nil {
		return fmt.Errorf("read last launch: %w", err)
	}
	p.record = record
	profiles := []string{gamelog.ProfilePath(local, false), gamelog.PlayProfilePath(local)}
	if record != nil && record.ManagedProfile && !slices.ContainsFunc(profiles, func(profile string) bool { return sameDir(profile, record.ReportDir) }) {
		profiles = append(profiles, record.ReportDir)
	}
	parallel, err := parallelProfiles(local)
	if err != nil {
		return err
	}
	for _, profile := range parallel {
		record, err := readLaunchFile(profile, parallelRecordFile)
		if err != nil {
			return err
		}
		p.pendingParallel = p.pendingParallel || record != nil && record.State == launchIndeterminate
	}
	profiles = append(profiles, parallel...)
	for _, profile := range profiles {
		if err := p.scanProfile(profile); err != nil {
			return err
		}
	}
	// A launch to play may have linked copies from the player's own profile.
	if documents, err := p.deps.Game.Documents(); err == nil {
		for _, profile := range gamelog.OwnProfileDirs(documents) {
			if err := p.scanOwnProfile(profile); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pruneProfiles) gameState(ctx context.Context) (mayRun bool, heldReason string) {
	if p.pendingParallel {
		return true, "a parallel game launch still has an unknown outcome"
	}
	processes, err := p.deps.Game.Processes(ctx)
	if err != nil {
		return true, fmt.Sprintf("could not list running games: %v", err)
	}
	record := p.record
	if len(processes) != 0 && (len(processes) != 1 || record == nil || !record.ManagedProfile && !record.Play ||
		record.PID != processes[0].PID || record.CreatedFiletime100ns != processes[0].CreatedTicks) {
		return true, "the running game is not the one launch last started"
	}
	mayRun = len(processes) != 0 || record != nil && record.State == launchIndeterminate
	if mayRun && p.redirectedUsers {
		return true, "a redirected user profile may still give the game access to this copy"
	}
	return mayRun, ""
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
	mayRun, heldReason := p.gameState(ctx)
	links := workspace.PruneLinks{SelectedMayChange: mayRun, HeldReason: heldReason}
	if heldReason != "" || len(matched) == 0 {
		return links, nil
	}
	if mayRun && !isolated {
		links.HeldReason = "the game can still open this copy through a junction"
		return links, nil
	}
	links.Remove = func() error {
		var result error
		for _, junction := range matched {
			result = errors.Join(result, junction.remove(p.deps.Files.orDefault().Unlink))
		}
		return result
	}
	return links, nil
}

type pruneJunction struct {
	path, target string
	info, parent fs.FileInfo
}

func ordinaryProfilePath(path string) error {
	path = filepath.Clean(path)
	if parent := filepath.Dir(path); parent != path {
		if err := ordinaryProfilePath(parent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("managed profile path %q is redirected or is not a directory", path)
	}
	return nil
}

func (p *pruneProfiles) scanProfile(profile string) error {
	if err := ordinaryProfilePath(profile); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	root, err := os.OpenRoot(profile)
	if err != nil {
		return err
	}
	defer root.Close()
	users, err := root.Lstat("Users")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !users.IsDir() {
		return fmt.Errorf("Users in managed profile %q must be an ordinary directory", profile)
	}
	entries, err := fs.ReadDir(root.FS(), "Users")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			p.redirectedUsers = p.redirectedUsers || entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0
			continue
		}
		if err := p.scanMissions(root, profile, filepath.Join("Users", entry.Name(), "missions"), ""); err != nil {
			return err
		}
	}
	return nil
}

// scanOwnProfile looks in a missions folder of the player's own profile,
// and there only at links named as aarma names its own: everything else in
// it is the player's.
func (p *pruneProfiles) scanOwnProfile(profile string) error {
	if err := ordinaryProfilePath(filepath.Join(profile, "missions")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	root, err := os.OpenRoot(profile)
	if err != nil {
		return err
	}
	defer root.Close()
	return p.scanMissions(root, profile, "missions", linkPrefix)
}

// scanMissions collects the junctions in a missions folder whose names
// start with prefix.
func (p *pruneProfiles) scanMissions(root *os.Root, profile, dir, prefix string) error {
	missions, err := root.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !missions.IsDir() {
		return fmt.Errorf("%q must be an ordinary directory", filepath.Join(profile, dir))
	}
	list, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return err
	}
	for _, item := range list {
		if item.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 || !strings.HasPrefix(item.Name(), prefix) {
			continue
		}
		path := filepath.Join(profile, dir, item.Name())
		target, err := winfs.JunctionTarget(path)
		if err != nil {
			return err
		}
		if target != "" {
			info, err := item.Info()
			if err != nil {
				return err
			}
			// On Windows SameFile loads a directory entry's file ID.
			if !os.SameFile(info, info) || !os.SameFile(missions, missions) {
				return fmt.Errorf("could not identify junction %q and its parent", path)
			}
			p.junctions = append(p.junctions, pruneJunction{path, target, info, missions})
		}
	}
	return nil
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
	if err := ordinaryProfilePath(filepath.Dir(j.path)); err != nil {
		return err
	}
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
