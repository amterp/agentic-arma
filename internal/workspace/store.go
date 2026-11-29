// Package workspace keeps original missions separate from the copies used by Eden.
package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const (
	formatVersion  = 1
	stateMaxBytes  = 8192
	missionFile    = "mission.sqm"
	manifestFile   = "workspace.json"
	checkpointFile = "checkpoint.json"
)

var identifier = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,62}[a-z0-9])?$`)

var ErrOutside = errors.New("mission is outside the workspace root")

type Store struct {
	RootDir string
	NewID   func() string
}

type Mission struct {
	Workspace      string `json:"workspace"`
	MissionPath    string `json:"mission_path"`
	RevisionSHA256 string `json:"revision_sha256"`
}

type Checkpoint struct {
	Name           string `json:"checkpoint"`
	MissionPath    string `json:"mission_path"`
	RevisionSHA256 string `json:"revision_sha256"`
	Source         string `json:"source"`
}

type manifest struct {
	Version  int    `json:"version"`
	Folder   string `json:"mission_folder"`
	ActiveID string `json:"active_copy"`
}

type checkpointRecord struct {
	Version        int    `json:"version"`
	RevisionSHA256 string `json:"revision_sha256"`
}

type lockedWorkspace struct {
	root     *os.Root
	lock     *os.File
	name     string
	manifest manifest
}

func (w *lockedWorkspace) Close() {
	w.lock.Close()
	w.root.Close()
}

type ActiveMission struct {
	Mission
	workspace *lockedWorkspace
}

func (m ActiveMission) Close() { m.workspace.Close() }

// Revision digests the selected mission's files as they are now, while
// the workspace stays locked against a change of selection.
func (m ActiveMission) Revision(ctx context.Context) (string, error) {
	dir, err := checkedDir(m.workspace.root, m.workspace.missionDir())
	if err != nil {
		return "", err
	}
	defer dir.Close()
	return visitContents(ctx, dir, nil)
}

// Contains reports whether path, or the place it would be created, lies
// inside the workspace root once links are resolved.
func (s Store) Contains(path string) (bool, error) {
	root, err := canonicalPath(s.RootDir)
	if err != nil {
		return false, err
	}
	resolved, err := canonicalPath(path)
	if err != nil {
		return false, err
	}
	return isWithin(root, resolved), nil
}

func copyPath(id string) string { return filepath.Join("copies", "copy-"+id) }

func (w *lockedWorkspace) missionDir() string {
	return filepath.Join(copyPath(w.manifest.ActiveID), w.manifest.Folder)
}

func (s Store) appRoot(create bool) (*os.Root, error) {
	if s.RootDir == "" {
		return nil, errors.New("workspace root is empty")
	}
	path, err := canonicalPath(s.RootDir)
	if err != nil {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(path)
}

func (s Store) nextID() (string, error) {
	if s.NewID == nil {
		return strings.ToLower(rand.Text()), nil
	}
	id := s.NewID()
	if !identifier.MatchString(id) {
		return "", errors.New("invalid generated workspace copy ID")
	}
	return id, nil
}

func (s Store) lock(name string) (*lockedWorkspace, error) {
	if !identifier.MatchString(name) {
		return nil, fmt.Errorf("invalid workspace name %q", name)
	}
	app, err := s.appRoot(false)
	if err != nil {
		return nil, err
	}
	defer app.Close()
	root, err := checkedDir(app, "ws-"+name)
	if err != nil {
		return nil, err
	}
	lock, err := localstate.OpenLock(root, ".lock")
	if err != nil {
		root.Close()
		if errors.Is(err, localstate.ErrLocked) {
			return nil, fmt.Errorf("another aarma command is using workspace %q. Retry after it finishes", name)
		}
		return nil, fmt.Errorf("lock workspace %q: %w", name, err)
	}
	w := &lockedWorkspace{root: root, lock: lock, name: name}
	if err := localstate.ReadJSON(root, manifestFile, stateMaxBytes, &w.manifest); err != nil {
		w.Close()
		return nil, fmt.Errorf("read workspace %q: %w", name, err)
	}
	if w.manifest.Version != formatVersion || !windowsName(w.manifest.Folder) ||
		!identifier.MatchString(w.manifest.ActiveID) {
		w.Close()
		return nil, fmt.Errorf("invalid or unsupported workspace %q", name)
	}
	return w, nil
}

func (s Store) Create(ctx context.Context, name, sourcePath string) (Mission, error) {
	if !identifier.MatchString(name) {
		return Mission{}, fmt.Errorf("invalid workspace name %q", name)
	}
	sourcePath, err := canonicalPath(sourcePath)
	if err != nil {
		return Mission{}, err
	}
	rootPath, err := canonicalPath(s.RootDir)
	if err != nil {
		return Mission{}, err
	}
	if isWithin(sourcePath, rootPath) || isWithin(rootPath, sourcePath) {
		return Mission{}, errors.New("the source mission and workspace root overlap")
	}
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		return Mission{}, err
	}
	defer source.Close()
	if err := requireMission(source); err != nil {
		return Mission{}, err
	}
	return s.create(ctx, name, filepath.Base(sourcePath), func(root *os.Root, dir string) (string, error) {
		return copyTo(ctx, source, root, dir)
	})
}

// CreateFromSQM makes a workspace whose first copy is a folder holding only
// the given mission.sqm.
func (s Store) CreateFromSQM(ctx context.Context, name, folder string, sqm []byte) (Mission, error) {
	if !identifier.MatchString(name) {
		return Mission{}, fmt.Errorf("invalid workspace name %q", name)
	}
	return s.create(ctx, name, folder, func(root *os.Root, dir string) (string, error) {
		if err := root.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		if err := root.WriteFile(filepath.Join(dir, missionFile), sqm, 0600); err != nil {
			return "", err
		}
		written, err := checkedDir(root, dir)
		if err != nil {
			return "", err
		}
		defer written.Close()
		return visitContents(ctx, written, nil)
	})
}

// create stages a new workspace whose first copy fill writes into the
// directory it is given, and moves it into place only once it is whole.
func (s Store) create(ctx context.Context, name, folder string, fill func(root *os.Root, dir string) (string, error)) (Mission, error) {
	if !windowsName(folder) {
		return Mission{}, fmt.Errorf("invalid mission folder name %q", folder)
	}
	rootPath, err := canonicalPath(s.RootDir)
	if err != nil {
		return Mission{}, err
	}
	root, err := s.appRoot(true)
	if err != nil {
		return Mission{}, err
	}
	defer root.Close()
	lock, err := localstate.OpenLock(root, ".create.lock")
	if err != nil {
		return Mission{}, fmt.Errorf("lock workspace creation: %w", err)
	}
	defer lock.Close()
	target := "ws-" + name
	if err := missing(root, target); err != nil {
		return Mission{}, err
	}
	id, err := s.nextID()
	if err != nil {
		return Mission{}, err
	}
	stage := ".create-" + rand.Text()
	if err := root.Mkdir(stage, 0700); err != nil {
		return Mission{}, err
	}
	defer root.RemoveAll(stage)
	record := manifest{Version: formatVersion, Folder: folder, ActiveID: id}
	dir := filepath.Join(copyPath(id), folder)
	revision, err := fill(root, filepath.Join(stage, dir))
	if err != nil {
		return Mission{}, err
	}
	if err := localstate.WriteJSON(root, filepath.Join(stage, manifestFile), record); err != nil {
		return Mission{}, err
	}
	if err := ctx.Err(); err != nil {
		return Mission{}, err
	}
	if err := root.Rename(stage, target); err != nil {
		return Mission{}, err
	}
	return Mission{name, filepath.Join(rootPath, target, dir, missionFile), revision}, nil
}

func (s Store) List(ctx context.Context) ([]Mission, error) {
	result := []Mission{}
	root, err := s.appRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	names, err := entries(root, ".", "ws-")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		active, err := s.Active(ctx, name)
		if err != nil {
			return nil, err
		}
		result = append(result, active.Mission)
		active.Close()
	}
	return result, nil
}

func (s Store) Active(ctx context.Context, name string) (ActiveMission, error) {
	w, err := s.lock(name)
	if err != nil {
		return ActiveMission{}, err
	}
	dir := w.missionDir()
	mission, err := checkedDir(w.root, dir)
	if err != nil {
		w.Close()
		return ActiveMission{}, err
	}
	defer mission.Close()
	if err := requireMission(mission); err != nil {
		w.Close()
		return ActiveMission{}, err
	}
	digest, err := visitContents(ctx, mission, nil)
	if err != nil {
		w.Close()
		return ActiveMission{}, err
	}
	return ActiveMission{Mission{w.name, filepath.Join(w.root.Name(), dir, missionFile), digest}, w}, nil
}

func (s Store) ResolveMission(ctx context.Context, mission string) (ActiveMission, error) {
	absolute, err := filepath.Abs(mission)
	if err != nil {
		return ActiveMission{}, err
	}
	if info, err := os.Stat(absolute); err == nil && info.IsDir() {
		absolute = filepath.Join(absolute, missionFile)
	}
	root, err := canonicalPath(s.RootDir)
	if err != nil {
		return ActiveMission{}, err
	}
	resolved, err := canonicalPath(absolute)
	if err != nil {
		return ActiveMission{}, err
	}
	if !isWithin(root, resolved) {
		if isWithin(root, absolute) {
			return ActiveMission{}, errors.New("workspace mission path resolves outside the workspace root")
		}
		return ActiveMission{}, ErrOutside
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil {
		return ActiveMission{}, err
	}
	parts := strings.Split(relative, string(filepath.Separator))
	name, prefixed := strings.CutPrefix(parts[0], "ws-")
	if len(parts) != 5 || !prefixed || !identifier.MatchString(name) {
		return ActiveMission{}, errors.New("path is not an active workspace mission")
	}
	active, err := s.Active(ctx, name)
	if err != nil {
		return ActiveMission{}, err
	}
	if !samePath(absolute, active.MissionPath) {
		active.Close()
		return ActiveMission{}, errors.New("use the exact active mission path or --workspace")
	}
	return active, nil
}

func requireMission(root *os.Root) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if samePath(entry.Name(), missionFile) && entry.Type().IsRegular() {
			return nil
		}
	}
	return errors.New("mission folder must contain a regular mission.sqm")
}

func copyTo(ctx context.Context, source, root *os.Root, name string) (string, error) {
	if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return "", err
	}
	if err := root.Mkdir(name, 0700); err != nil {
		return "", err
	}
	destination, err := checkedDir(root, name)
	if err != nil {
		return "", err
	}
	defer destination.Close()
	return matchingCopy(ctx, source, destination)
}

func missing(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("%q already exists", name)
	}
	return err
}

func entries(root *os.Root, dir, prefix string) ([]string, error) {
	list, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return nil, err
	}
	var result []string
	for _, entry := range list {
		name, prefixed := strings.CutPrefix(entry.Name(), prefix)
		if prefixed && identifier.MatchString(name) {
			if !entry.IsDir() {
				return nil, fmt.Errorf("%q must be an ordinary directory", entry.Name())
			}
			result = append(result, name)
		}
	}
	return result, nil
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && value == strings.ToLower(value)
}
