package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/winfs"
)

type PruneOptions struct {
	Apply   bool
	CopyIDs []string
	Links   func(ctx context.Context, missionDir string, isolated bool) (PruneLinks, error)
}

type PruneLinks struct {
	HeldReason        string
	SelectedMayChange bool
	Remove            func() error
}

type PruneResult struct {
	Workspace      string      `json:"workspace"`
	DryRun         bool        `json:"dry_run"`
	Copies         []PruneCopy `json:"copies"`
	EligibleBytes  int64       `json:"eligible_bytes"`
	ReclaimedBytes int64       `json:"reclaimed_bytes"`
}

type PruneCopy struct {
	ID              string   `json:"copy_id"`
	Path            string   `json:"path"`
	SizeBytes       int64    `json:"size_bytes"`
	RevisionSHA256  string   `json:"revision_sha256,omitempty"`
	MatchesSelected bool     `json:"matches_selected"`
	CheckpointNames []string `json:"matching_checkpoints,omitempty"`
	Outcome         string   `json:"outcome"`
	Reason          string   `json:"reason"`
}

func (r PruneResult) Failed() bool {
	return slices.ContainsFunc(r.Copies, func(c PruneCopy) bool { return c.Outcome == "error" })
}

type pruneCandidate struct {
	id       string
	isolated bool
	err      error
}

func (s Store) Prune(ctx context.Context, name string, opts PruneOptions) (PruneResult, error) {
	result := PruneResult{Workspace: name, DryRun: !opts.Apply, Copies: []PruneCopy{}}
	if opts.Links == nil {
		return result, errors.New("pruning needs to check whether the game can reach old copies")
	}
	w, err := s.lock(name)
	if err != nil {
		return result, err
	}
	defer w.Close()
	if claim, err := w.gameClaim(); err != nil {
		return result, err
	} else if claim.Task != "" {
		return result, fmt.Errorf("the workspace has a launch of unknown outcome (task %s, claim %s)", claim.Task, w.gameClaimPath())
	}
	selected, err := w.pruneSelected(ctx)
	if err != nil {
		return result, fmt.Errorf("check selected copy: %w", err)
	}
	candidates, err := w.pruneCandidates(opts.CopyIDs)
	if err != nil {
		return result, err
	}
	checkpoints := w.pruneCheckpoints(ctx)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		row, reclaimedBytes := w.pruneCopy(ctx, candidate, selected, checkpoints, opts)
		result.Copies = append(result.Copies, row)
		if row.Outcome == "would_remove" {
			result.EligibleBytes += row.SizeBytes
		}
		result.ReclaimedBytes += reclaimedBytes
	}
	return result, nil
}

func (w *lockedWorkspace) pruneCandidates(ids []string) ([]pruneCandidate, error) {
	copies, err := checkedDir(w.root, "copies")
	if err != nil {
		return nil, err
	}
	defer copies.Close()
	entries, err := fs.ReadDir(copies.FS(), ".")
	if err != nil {
		return nil, err
	}
	found := make(map[string]pruneCandidate)
	for _, entry := range entries {
		name, isolated := strings.CutPrefix(entry.Name(), ".prune-copy-")
		if !isolated {
			var ok bool
			name, ok = strings.CutPrefix(name, "copy-")
			if !ok {
				continue
			}
		}
		if !identifier.MatchString(name) {
			continue
		}
		candidate := pruneCandidate{id: name, isolated: isolated}
		if _, duplicate := found[name]; duplicate {
			candidate.err = errors.New("both an original and an isolated copy exist")
		} else if !entry.IsDir() {
			candidate.err = errors.New("the copy must be an ordinary directory")
		}
		found[name] = candidate
	}
	if len(ids) == 0 {
		for id := range found {
			if id != w.manifest.ActiveID {
				ids = append(ids, id)
			}
		}
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	result := make([]pruneCandidate, 0, len(ids))
	for _, id := range ids {
		candidate, ok := found[id]
		if !ok {
			return nil, fmt.Errorf("workspace has no copy %q", id)
		}
		result = append(result, candidate)
	}
	return result, nil
}

func (w *lockedWorkspace) pruneSelected(ctx context.Context) (string, error) {
	mission, err := checkedDir(w.root, w.missionDir())
	if err != nil {
		return "", err
	}
	defer mission.Close()
	if err := requireMission(mission); err != nil {
		return "", err
	}
	return visitContents(ctx, mission, nil)
}

func (w *lockedWorkspace) pruneCheckpoints(ctx context.Context) map[string][]string {
	names, err := entries(w.root, checkpointsDir, "cp-")
	if err != nil {
		return nil
	}
	result := make(map[string][]string)
	for _, name := range names {
		checkpoint, err := w.checkpoint(name)
		if err != nil {
			continue
		}
		mission, err := checkedDir(w.root, filepath.Join(checkpointsDir, "cp-"+name, w.manifest.Folder))
		if err != nil {
			continue
		}
		digest, err := visitContents(ctx, mission, nil)
		mission.Close()
		if err == nil && digest == checkpoint.RevisionSHA256 {
			result[digest] = append(result[digest], name)
		}
	}
	return result
}

func (w *lockedWorkspace) pruneCopy(ctx context.Context, candidate pruneCandidate, selected string,
	checkpoints map[string][]string, opts PruneOptions) (row PruneCopy, reclaimedBytes int64) {
	id := candidate.id
	original, isolated := copyPath(id), discardedCopyPath(id)
	copyDir := original
	if candidate.isolated {
		copyDir = isolated
	}
	row = PruneCopy{ID: id, Path: filepath.Join(w.root.Name(), copyDir)}
	if id == w.manifest.ActiveID {
		row.Outcome, row.Reason = "kept", "selected copy"
		return row, 0
	}
	if candidate.err != nil {
		row.Outcome, row.Reason = "error", candidate.err.Error()
		return row, 0
	}
	if candidate.isolated {
		if err := missing(w.root, original); err != nil {
			row.Outcome, row.Reason = "error", err.Error()
			return row, 0
		}
	}
	sizeBytes, digest, held, err := w.inspectPruneCopy(ctx, copyDir, candidate.isolated)
	row.SizeBytes, row.RevisionSHA256 = sizeBytes, digest
	if err != nil {
		row.Outcome, row.Reason = "error", err.Error()
		return row, 0
	}
	if held {
		row.Outcome, row.Reason = "held", "a file is open against write or delete access"
		return row, 0
	}
	row.MatchesSelected = digest != "" && digest == selected
	row.CheckpointNames = checkpoints[digest]
	row.Reason = w.pruneReason(row, candidate.isolated, len(opts.CopyIDs) > 0)
	selectedOnly := row.Reason == "" && row.MatchesSelected
	if row.Reason == "" && !selectedOnly {
		row.Outcome, row.Reason = "kept", "may contain unique saved work. Use --copy to discard it"
		return row, 0
	}
	missionDir := filepath.Join(w.root.Name(), original, w.manifest.Folder)
	links, err := opts.Links(ctx, missionDir, candidate.isolated)
	if err != nil {
		row.Outcome, row.Reason = "error", err.Error()
		return row, 0
	}
	if links.HeldReason != "" {
		row.Outcome, row.Reason = "held", links.HeldReason
		return row, 0
	}
	if selectedOnly {
		if links.SelectedMayChange {
			row.Outcome, row.Reason = "kept", "Eden may save over the matching selected revision"
			return row, 0
		}
		row.Reason = "the selected copy holds the same revision"
	}
	if !opts.Apply {
		row.Outcome = "would_remove"
		return row, 0
	}
	if err := ctx.Err(); err != nil {
		row.Outcome, row.Reason = "error", err.Error()
		return row, 0
	}
	var releaseSelected func()
	defer func() {
		if releaseSelected != nil {
			releaseSelected()
		}
	}()
	if !candidate.isolated {
		if selectedOnly {
			// Keep the selected files against writes until the old copy is
			// isolated. A later Eden save can then change the selection safely.
			current, release, err := w.guardSelected(ctx)
			if err != nil {
				row.Outcome, row.Reason = "kept", fmt.Sprintf("could not verify a stable selected revision: %v", err)
				return row, 0
			}
			releaseSelected = release
			if current != digest {
				row.MatchesSelected = false
				row.Outcome, row.Reason = "kept", "the selected copy changed before deletion"
				return row, 0
			}
			links, err = opts.Links(ctx, missionDir, false)
			if err != nil {
				row.Outcome, row.Reason = "error", err.Error()
				return row, 0
			}
			if links.HeldReason != "" {
				row.Outcome, row.Reason = "held", links.HeldReason
				return row, 0
			}
			if links.SelectedMayChange {
				row.Outcome, row.Reason = "kept", "Eden may save over the matching selected revision"
				return row, 0
			}
		}
		if err := w.isolateCopy(original, isolated); err != nil {
			_, _, nowHeld, _ := w.inspectPruneCopy(ctx, original, false)
			row.Outcome, row.Reason = "error", err.Error()
			if nowHeld {
				row.Outcome, row.Reason = "held", "a file opened before the copy could be moved"
			}
			return row, 0
		}
	}
	if releaseSelected != nil {
		releaseSelected()
		releaseSelected = nil
	}
	row.Path = filepath.Join(w.root.Name(), isolated)
	reclaimedBytes, err = w.removePrunedCopy(ctx, isolated, links.Remove)
	if err != nil {
		row.Outcome, row.Reason = "error", err.Error()
		return row, reclaimedBytes
	}
	w.forgetCopy(id)
	row.Path, row.Outcome = filepath.Join(w.root.Name(), original), "removed"
	return row, reclaimedBytes
}

func (w *lockedWorkspace) pruneReason(row PruneCopy, isolated, named bool) string {
	if isolated {
		return "finish an interrupted prune"
	}
	if len(row.CheckpointNames) != 0 {
		return "the revision is saved elsewhere"
	}
	history := w.copyHistory(row.ID)
	if history.RevisionSHA256 == row.RevisionSHA256 {
		switch history.State {
		case syncedCopy:
			return "sync carried this revision forward"
		case stagedCopy:
			return "the unselected stage still matches its staged revision"
		}
	}
	if named {
		return "explicitly selected with --copy"
	}
	return ""
}

func (w *lockedWorkspace) guardSelected(ctx context.Context) (string, func(), error) {
	mission, err := checkedDir(w.root, w.missionDir())
	if err != nil {
		return "", nil, err
	}
	var handles []func()
	release := func() {
		for _, close := range handles {
			close()
		}
		mission.Close()
	}
	err = readTree(ctx, mission, func(name string, entry fs.DirEntry) error {
		if entry.IsDir() {
			return nil
		}
		close, err := winfs.HoldRead(filepath.Join(mission.Name(), filepath.FromSlash(name)))
		if err == nil {
			handles = append(handles, close)
		}
		return err
	})
	if err == nil {
		var digest string
		digest, err = visitContents(ctx, mission, nil)
		if err == nil {
			return digest, release, nil
		}
	}
	release()
	return "", nil, err
}

func (w *lockedWorkspace) inspectPruneCopy(ctx context.Context, copyDir string, isolated bool) (int64, string, bool, error) {
	root, err := checkedDir(w.root, copyDir)
	if err != nil {
		return 0, "", false, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, "", false, err
	}
	if isolated && len(entries) == 0 {
		return 0, "", false, nil
	}
	if len(entries) != 1 || !samePath(entries[0].Name(), w.manifest.Folder) || !entries[0].IsDir() {
		return 0, "", false, errors.New("the copy has an unexpected layout")
	}
	mission, err := checkedDir(root, entries[0].Name())
	if err != nil {
		return 0, "", false, err
	}
	defer mission.Close()
	if !isolated {
		if err := requireMission(mission); err != nil {
			return 0, "", false, err
		}
	}
	var sizeBytes int64
	var held bool
	err = readTree(ctx, mission, func(name string, entry fs.DirEntry) error {
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		sizeBytes += info.Size()
		if !held {
			held, err = winfs.PruneLocked(filepath.Join(mission.Name(), filepath.FromSlash(name)))
		}
		return err
	})
	if err != nil || held || isolated {
		return sizeBytes, "", held, err
	}
	digest, err := visitContents(ctx, mission, nil)
	return sizeBytes, digest, false, err
}

func (w *lockedWorkspace) isolateCopy(original, isolated string) error {
	if err := missing(w.root, isolated); err != nil {
		return err
	}
	return w.root.Rename(original, isolated)
}

func (w *lockedWorkspace) removePrunedCopy(ctx context.Context, isolated string, unlink func() error) (int64, error) {
	root, err := checkedDir(w.root, isolated)
	if err != nil {
		return 0, err
	}
	removedBytes, err := removePrunedContents(ctx, root, w.manifest.Folder)
	root.Close()
	if err != nil {
		return removedBytes, err
	}
	if unlink != nil {
		if err := unlink(); err != nil {
			return removedBytes, err
		}
	}
	return removedBytes, w.root.Remove(isolated)
}

func removePrunedContents(ctx context.Context, root *os.Root, folder string) (int64, error) {
	mission, err := checkedDir(root, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var directories []string
	var removedBytes int64
	err = readTree(ctx, mission, func(name string, entry fs.DirEntry) error {
		native := filepath.FromSlash(name)
		if entry.IsDir() {
			directories = append(directories, native)
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if err := mission.Remove(native); err != nil {
			return err
		}
		removedBytes += info.Size()
		return nil
	})
	if err == nil {
		for _, directory := range slices.Backward(directories) {
			if err = mission.Remove(directory); err != nil {
				break
			}
		}
	}
	mission.Close()
	if err != nil {
		return removedBytes, err
	}
	return removedBytes, root.Remove(folder)
}
