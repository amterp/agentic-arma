package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const checkpointsDir = "checkpoints"

func (s Store) Checkpoint(ctx context.Context, name, checkpoint, expectedSHA256 string) (Checkpoint, error) {
	if !identifier.MatchString(checkpoint) {
		return Checkpoint{}, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	w, err := s.lock(name)
	if err != nil {
		return Checkpoint{}, err
	}
	defer w.Close()
	mission, err := checkedDir(w.root, w.missionDir())
	if err != nil {
		return Checkpoint{}, err
	}
	defer mission.Close()
	if err := requireMission(mission); err != nil {
		return Checkpoint{}, err
	}
	if err := w.root.MkdirAll(checkpointsDir, 0700); err != nil {
		return Checkpoint{}, err
	}
	target := filepath.Join(checkpointsDir, "cp-"+checkpoint)
	if err := missing(w.root, target); err != nil {
		return Checkpoint{}, err
	}
	stage := filepath.Join(checkpointsDir, ".stage-"+rand.Text())
	if err := w.root.Mkdir(stage, 0700); err != nil {
		return Checkpoint{}, err
	}
	defer w.root.RemoveAll(stage)
	digest, err := copyTo(ctx, mission, w.root, filepath.Join(stage, w.manifest.Folder))
	if err != nil {
		return Checkpoint{}, err
	}
	if expectedSHA256 != "" && digest != expectedSHA256 {
		return Checkpoint{}, fmt.Errorf("mission revision changed: expected %s, copied %s", expectedSHA256, digest)
	}
	record := checkpointRecord{formatVersion, digest}
	if err := localstate.WriteJSON(w.root, filepath.Join(stage, checkpointFile), record); err != nil {
		return Checkpoint{}, err
	}
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	if err := w.root.Rename(stage, target); err != nil {
		return Checkpoint{}, err
	}
	return Checkpoint{
		Name: checkpoint, MissionPath: filepath.Join(w.root.Name(), target, w.manifest.Folder, missionFile),
		RevisionSHA256: digest, Source: "disk",
	}, nil
}

func (s Store) Checkpoints(ctx context.Context, name string) ([]Checkpoint, error) {
	result := []Checkpoint{}
	w, err := s.lock(name)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	list, err := entries(w.root, checkpointsDir, "cp-")
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, name := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		checkpoint, err := w.checkpoint(name)
		if err != nil {
			return nil, err
		}
		result = append(result, checkpoint)
	}
	return result, nil
}

func (w *lockedWorkspace) checkpoint(name string) (Checkpoint, error) {
	target := filepath.Join(checkpointsDir, "cp-"+name)
	root, err := checkedDir(w.root, target)
	if err != nil {
		return Checkpoint{}, err
	}
	defer root.Close()
	var record checkpointRecord
	if err := localstate.ReadJSON(root, checkpointFile, stateMaxBytes, &record); err != nil {
		return Checkpoint{}, err
	}
	if record.Version != formatVersion || !validDigest(record.RevisionSHA256) {
		return Checkpoint{}, fmt.Errorf("invalid or unsupported checkpoint %q", name)
	}
	return Checkpoint{name, filepath.Join(root.Name(), w.manifest.Folder, missionFile), record.RevisionSHA256, "disk"}, nil
}

// Restore keeps both mission copies if the editor may have opened the candidate.
func (s Store) Restore(ctx context.Context, name, checkpoint string,
	openAndConfirm func(context.Context, Mission) (string, error)) (Mission, error) {
	if openAndConfirm == nil {
		return Mission{}, errors.New("restore needs an Eden open-and-confirm operation")
	}
	if !identifier.MatchString(checkpoint) {
		return Mission{}, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	w, err := s.lock(name)
	if err != nil {
		return Mission{}, err
	}
	defer w.Close()
	saved, err := w.checkpoint(checkpoint)
	if err != nil {
		return Mission{}, err
	}
	source, err := checkedDir(w.root, filepath.Join(checkpointsDir, "cp-"+checkpoint, w.manifest.Folder))
	if err != nil {
		return Mission{}, err
	}
	defer source.Close()
	id, err := s.nextID()
	if err != nil {
		return Mission{}, err
	}
	if err := w.root.Mkdir(copyPath(id), 0700); err != nil {
		return Mission{}, err
	}
	rel := filepath.Join(copyPath(id), w.manifest.Folder)
	digest, err := copyTo(ctx, source, w.root, rel)
	if err != nil || digest != saved.RevisionSHA256 {
		_ = w.root.RemoveAll(copyPath(id))
		if err != nil {
			return Mission{}, err
		}
		return Mission{}, fmt.Errorf("checkpoint %q has changed since it was created", checkpoint)
	}
	candidate := Mission{name, filepath.Join(w.root.Name(), rel, missionFile), digest}
	confirmed, err := openAndConfirm(ctx, candidate)
	if err != nil {
		return candidate, fmt.Errorf("restore confirmation for %q failed: %w", candidate.MissionPath, err)
	}
	if !confirmedMission(confirmed, candidate.MissionPath) {
		return candidate, fmt.Errorf("Eden confirmed %q, expected %q", confirmed, candidate.MissionPath)
	}
	if err := w.activate(ctx, id, rel, digest); err != nil {
		previous := filepath.Join(w.root.Name(), w.missionDir(), missionFile)
		return candidate, fmt.Errorf("Eden confirmed %q, workspace still selects %q: %w", candidate.MissionPath, previous, err)
	}
	return candidate, nil
}

func confirmedMission(reported, mission string) bool {
	if !filepath.IsAbs(reported) {
		return false
	}
	reported = filepath.Clean(reported)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(reported, mission) || strings.EqualFold(reported, filepath.Dir(mission))
	}
	return reported == mission || reported == filepath.Dir(mission)
}

func (w *lockedWorkspace) activate(ctx context.Context, id, rel, expectedSHA256 string) error {
	dir, err := checkedDir(w.root, rel)
	if err != nil {
		return err
	}
	defer dir.Close()
	digest, err := visitContents(ctx, dir, nil)
	if err != nil {
		return err
	}
	if digest != expectedSHA256 {
		return errors.New("staged mission changed before activation")
	}
	record := w.manifest
	record.ActiveID = id
	return localstate.WriteJSON(w.root, manifestFile, record)
}
