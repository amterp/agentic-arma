package workspace

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"time"
)

// Busy means another command holds the workspace's lock.
type Busy struct{ Workspace string }

func (e *Busy) Error() string {
	return "another aarma command is using workspace " + strconv.Quote(e.Workspace) + ". Retry after it finishes"
}

// Copy is one copy of a workspace's mission, selected or kept from before.
type Copy struct {
	Workspace  string
	ID         string
	MissionDir string
	Selected   bool
}

// Copies lists every copy of every workspace, so a mission folder the game
// named can be traced back to the copy it was. A workspace another command
// holds is left out and named in busy.
func (s Store) Copies(ctx context.Context) (copies []Copy, busy []string, err error) {
	root, err := s.appRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	names, err := entries(root, ".", "ws-")
	if err != nil {
		return nil, nil, err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		w, err := s.lock(name)
		if errors.As(err, new(*Busy)) {
			busy = append(busy, name)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		ids, err := entries(w.root, "copies", "copy-")
		if err == nil {
			for _, id := range ids {
				copies = append(copies, Copy{Workspace: name, ID: id, Selected: id == w.manifest.ActiveID,
					MissionDir: filepath.Join(w.root.Name(), copyPath(id), w.manifest.Folder)})
			}
		}
		w.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return copies, busy, nil
}

// CopyFiles says how a copy's files stand now against a moment in the past.
type CopyFiles struct {
	// Gone means the copy is no longer in the workspace.
	Gone bool
	// ChangedSince means a file or directory in the copy was modified after
	// the moment. It rests on modification times, so it can miss a change
	// that kept them.
	ChangedSince bool
	// SHA256 digests the files as they are now, when asked for.
	SHA256 string
}

// InspectCopy reads a copy's modification times, and digests it when digest
// is set, while the workspace is locked against a change.
func (s Store) InspectCopy(ctx context.Context, workspace, id string, since time.Time, digest bool) (CopyFiles, error) {
	w, err := s.lock(workspace)
	if errors.Is(err, fs.ErrNotExist) {
		return CopyFiles{Gone: true}, nil
	}
	if err != nil {
		return CopyFiles{}, err
	}
	defer w.Close()
	dir, err := checkedDir(w.root, filepath.Join(copyPath(id), w.manifest.Folder))
	if errors.Is(err, fs.ErrNotExist) {
		return CopyFiles{Gone: true}, nil
	}
	if err != nil {
		return CopyFiles{}, err
	}
	defer dir.Close()
	var files CopyFiles
	// A file removed from the folder's top level shows only here.
	if top, err := dir.Stat("."); err == nil && top.ModTime().After(since) {
		files.ChangedSince = true
	}
	err = readTree(ctx, dir, func(_ string, entry fs.DirEntry) error {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(since) {
			files.ChangedSince = true
		}
		return nil
	})
	if err != nil {
		return CopyFiles{}, err
	}
	if digest {
		if files.SHA256, err = visitContents(ctx, dir, nil); err != nil {
			return CopyFiles{}, err
		}
	}
	return files, nil
}
