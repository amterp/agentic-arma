package gamedata

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const (
	storeDir     = "gamedata-v1"
	classesFile  = "classes.json"
	maxDumpBytes = 256 << 20
)

// ErrNoDump means no dump of the wanted kind is on this machine.
var ErrNoDump = errors.New("no dump found")

// Store is the directory dumps are kept in, under the user's cache.
type Store struct{ Dir string }

// Open returns the store below a cache directory. It refuses a directory
// inside a git checkout: a dump is the user's game data and must not be
// where a commit could pick it up.
func Open(cache string) (Store, error) {
	dir, err := filepath.Abs(filepath.Join(cache, storeDir))
	if err != nil {
		return Store{}, err
	}
	if checkout, inside := localstate.GitCheckout(dir); inside {
		return Store{}, fmt.Errorf("the cache directory %s is inside the git checkout %s; game data is never written into a repository. Point the user cache elsewhere", dir, checkout)
	}
	return Store{Dir: dir}, nil
}

func (s Store) modsetDir(fingerprint string) string {
	return filepath.Join(s.Dir, "modsets", fingerprint)
}

// SaveClasses replaces the classes dump of its modset. A dump that fails
// part way leaves the earlier file as it was.
func (s Store) SaveClasses(dump *Classes) (path string, sizeBytes int, err error) {
	return s.save(s.modsetDir(dump.Source.ModsetFingerprint), classesFile, dump)
}

const functionsFile = "functions.json"

// SaveFunctions replaces the functions dump of its modset.
func (s Store) SaveFunctions(dump *Functions) (path string, sizeBytes int, err error) {
	return s.save(s.modsetDir(dump.Source.ModsetFingerprint), functionsFile, dump)
}

// Functions loads a functions dump, choosing among modsets as Classes does.
func (s Store) Functions(prefix, prefer string) (*Functions, error) {
	path, err := s.choose(functionsFile, prefix, prefer)
	if err != nil {
		return nil, err
	}
	var dump Functions
	if err := readDump(path, &dump); err != nil {
		return nil, err
	}
	if dump.Format != functionsFormat || dump.Source.ModsetFingerprint != filepath.Base(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s is not a functions dump this version reads. Run `aarma dump functions` again", path)
	}
	return &dump, nil
}

const modulesFile = "modules.json"

// SaveModules replaces the modules dump of its modset.
func (s Store) SaveModules(dump *Modules) (path string, sizeBytes int, err error) {
	return s.save(s.modsetDir(dump.Source.ModsetFingerprint), modulesFile, dump)
}

// Modules loads a modules dump, choosing among modsets as Classes does.
func (s Store) Modules(prefix, prefer string) (*Modules, error) {
	path, err := s.choose(modulesFile, prefix, prefer)
	if err != nil {
		return nil, err
	}
	var dump Modules
	if err := readDump(path, &dump); err != nil {
		return nil, err
	}
	if dump.Format != modulesFormat || dump.Source.ModsetFingerprint != filepath.Base(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s is not a modules dump this version reads. Run `aarma dump modules` again", path)
	}
	return &dump, nil
}

const musicFile = "music.json"

func (s Store) SaveMusic(dump *Music) (path string, sizeBytes int, err error) {
	return s.save(s.modsetDir(dump.Source.ModsetFingerprint), musicFile, dump)
}

func (s Store) Music(prefix, prefer string) (*Music, error) {
	path, err := s.choose(musicFile, prefix, prefer)
	if err != nil {
		return nil, err
	}
	var dump Music
	if err := readDump(path, &dump); err != nil {
		return nil, err
	}
	if dump.Format != musicFormat || dump.Source.ModsetFingerprint != filepath.Base(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s is not a music dump this version reads. Run `aarma dump music` again", path)
	}
	return &dump, nil
}

func terrainFile(world string) string { return "terrain-" + world + "-locations.json" }

// SaveTerrain replaces the locations dump of its world and modset.
func (s Store) SaveTerrain(dump *Terrain) (path string, sizeBytes int, err error) {
	return s.save(s.modsetDir(dump.Source.ModsetFingerprint), terrainFile(dump.World), dump)
}

// Terrain loads the locations dump of a world, choosing among modsets as
// Classes does.
func (s Store) Terrain(world, prefix, prefer string) (*Terrain, error) {
	key, err := WorldKey(world)
	if err != nil {
		return nil, err
	}
	path, err := s.choose(terrainFile(key), prefix, prefer)
	if err != nil {
		return nil, err
	}
	var dump Terrain
	if err := readDump(path, &dump); err != nil {
		return nil, err
	}
	if dump.Format != terrainFormat || dump.World != key || dump.Source.ModsetFingerprint != filepath.Base(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s is not a terrain dump this version reads. Run `aarma dump terrain` again", path)
	}
	return &dump, nil
}

// Worlds lists the worlds that have a locations dump under any modset.
func (s Store) Worlds() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(s.Dir, "modsets", "*", terrainFile("*")))
	if err != nil {
		return nil, err
	}
	var worlds []string
	for _, file := range files {
		world := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "terrain-"), "-locations.json")
		if !slices.Contains(worlds, world) {
			worlds = append(worlds, world)
		}
	}
	slices.Sort(worlds)
	return worlds, nil
}

func (s Store) save(dir, name string, dump any) (string, int, error) {
	data, err := json.Marshal(dump)
	if err != nil {
		return "", 0, err
	}
	if len(data) > maxDumpBytes {
		return "", 0, fmt.Errorf("the dump is %d bytes, over the %d a dump may be", len(data), maxDumpBytes)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	store, err := os.OpenRoot(s.Dir)
	if err != nil {
		return "", 0, err
	}
	defer store.Close()
	// One writer at a time, so two dumps cannot interleave their files.
	lock, err := localstate.OpenLock(store, ".lock")
	if err != nil {
		if errors.Is(err, localstate.ErrLocked) {
			err = errors.New("another dump is being written; run the command again when it has finished")
		}
		return "", 0, err
	}
	defer lock.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	temp := ".dump-" + filepath.Base(name) + ".tmp"
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer root.Remove(temp)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	// A reader that has the old file open for a moment stops a rename on
	// Windows, so the rename is tried a few times.
	for attempt := 0; err == nil; attempt++ {
		if err = root.Rename(temp, name); err == nil || attempt == 9 {
			break
		}
		time.Sleep(50 * time.Millisecond)
		err = nil
	}
	if err != nil {
		return "", 0, err
	}
	return filepath.Join(dir, name), len(data), nil
}

// Classes loads a classes dump. With a prefix it is the one modset whose
// fingerprint starts with it; otherwise the modset named by prefer when it
// has a dump, and failing that the newest dump.
func (s Store) Classes(prefix, prefer string) (*Classes, error) {
	path, err := s.choose(classesFile, prefix, prefer)
	if err != nil {
		return nil, err
	}
	var dump Classes
	if err := readDump(path, &dump); err != nil {
		return nil, err
	}
	if dump.Format != classesFormat || dump.Source.ModsetFingerprint != filepath.Base(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s is not a classes dump this version reads. Run `aarma dump classes` again", path)
	}
	dump.build()
	return &dump, nil
}

func (s Store) choose(name, prefix, prefer string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "modsets"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	type candidate struct {
		path     string
		modified time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		path := filepath.Join(s.Dir, "modsets", entry.Name(), name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || !strings.HasPrefix(entry.Name(), strings.ToLower(prefix)) {
			continue
		}
		if prefix == "" && entry.Name() == prefer {
			return path, nil
		}
		candidates = append(candidates, candidate{path, info.ModTime()})
	}
	switch {
	case len(candidates) == 0 && prefix != "":
		return "", fmt.Errorf("%w for a modset fingerprint starting %q", ErrNoDump, prefix)
	case len(candidates) == 0:
		return "", ErrNoDump
	case len(candidates) > 1 && prefix != "":
		return "", fmt.Errorf("%d dumps have a modset fingerprint starting %q; give more of it", len(candidates), prefix)
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return b.modified.Compare(a.modified) })
	return candidates[0].path, nil
}

func readDump(path string, dump any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDumpBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxDumpBytes {
		return fmt.Errorf("%s is larger than the %d bytes a dump may be", path, maxDumpBytes)
	}
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(dump); err != nil {
		return fmt.Errorf("%s is not a readable dump: %w. Run the dump again", path, err)
	}
	return nil
}
