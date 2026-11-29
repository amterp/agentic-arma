package gamelog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Options struct {
	ProfileDir    string
	ProfileSource string
	FileName      string
	CursorName    string
	Search        string
	Errors        bool
	FromByte      *int64
	FromStart     bool
	FromEnd       bool
	Limit         int
}

type Page struct {
	Source        string    `json:"source"`
	ProfileDir    string    `json:"profile_dir"`
	ProfileSource string    `json:"profile_source"`
	File          string    `json:"file"`
	FileSelection string    `json:"file_selection"`
	ModifiedAt    time.Time `json:"modified_at"`
	SizeBytes     int64     `json:"size_bytes"`
	StartByte     int64     `json:"start_byte"`
	NextByte      int64     `json:"next_byte"`
	LinesScanned  int       `json:"lines_scanned"`
	EntriesShown  int       `json:"entries_shown"`
	Entries       []Entry   `json:"entries"`
	More          bool      `json:"more"`
	Pending       bool      `json:"pending"`
	OmittedBytes  int64     `json:"omitted_bytes,omitempty"`
	Reset         *Reset    `json:"reset,omitempty"`
}

type Entry struct {
	StartByte int64  `json:"start_byte"`
	EndByte   int64  `json:"end_byte"`
	Text      string `json:"text"`
}

type Reset struct {
	Reason              string `json:"reason"`
	PreviousFile        string `json:"previous_file"`
	PreviousNextByte    int64  `json:"previous_next_byte"`
	PreviousUnreadBytes *int64 `json:"previous_unread_bytes,omitempty"`
	PreviousUnavailable bool   `json:"previous_unavailable,omitempty"`
}

type report struct {
	file *os.File
	info fs.FileInfo
	name string
}

var ErrOffset = errors.New("requested byte offset is outside the report")

func ProfilePath(localAppData string, ownProfile bool) string {
	if ownProfile {
		return filepath.Join(localAppData, "Arma 3")
	}
	return filepath.Join(localAppData, "aarma", "profile")
}

// PlayProfilePath is the profile aarma uses when a person launches the
// game to play it at full size. It is kept apart from the windowed
// profile because the game fixes a profile's aspect ratio and interface
// area when it creates the profile, for the size of that first window.
func PlayProfilePath(localAppData string) string {
	return filepath.Join(localAppData, "aarma", "play-profile")
}

// OwnProfileDirs lists the folders that can hold a profile of the
// player's own, as the game lays them out without -profiles: the first
// profiles in Documents\Arma 3 itself, others each in a folder of
// Documents\Arma 3 - Other Profiles. Each holds its profile's missions
// and Screenshots folders.
func OwnProfileDirs(documents string) []string {
	dirs := []string{filepath.Join(documents, "Arma 3")}
	others := filepath.Join(documents, "Arma 3 - Other Profiles")
	entries, _ := os.ReadDir(others)
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(others, entry.Name()))
		}
	}
	return dirs
}

// OwnProfileDir finds the folder of the player's own profile with this
// name. The game percent-encodes a name in its file names ("A%20B"), so
// the files' names are decoded rather than the name encoded.
func OwnProfileDir(documents, profileName string) (string, error) {
	dirs := OwnProfileDirs(documents)
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			encoded, ok := strings.CutSuffix(entry.Name(), ".Arma3Profile")
			if !ok || !entry.Type().IsRegular() {
				continue
			}
			if decoded, err := url.PathUnescape(encoded); err == nil && decoded == profileName {
				return dir, nil
			}
		}
	}
	return "", fmt.Errorf("found no file for the profile %q in %s", profileName, strings.Join(dirs, " or "))
}

func ValidFileName(name string) bool {
	return filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\:\x00") &&
		strings.EqualFold(filepath.Ext(name), ".rpt")
}

func Read(ctx context.Context, opts Options, cacheDir func() (string, error), publish func(Page) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	profileDir, err := filepath.Abs(opts.ProfileDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(profileDir)
	if errors.Is(err, fs.ErrNotExist) {
		return noReport(profileDir, opts.FileName)
	}
	if err != nil {
		return err
	}
	defer root.Close()

	var state *cursorStore
	if opts.FromByte == nil {
		state, err = openCursorStore(cacheDir, profileDir, opts)
		if err != nil {
			return fmt.Errorf("open log cursor %q: %w", opts.CursorName, err)
		}
		defer state.lock.Close()
	}
	current, err := selectReport(root, opts.FileName)
	if err != nil {
		return err
	}
	defer current.file.Close()

	page := Page{
		Source: "untrusted_game_log", ProfileDir: profileDir, ProfileSource: opts.ProfileSource,
		File: current.name, FileSelection: "newest_modified", ModifiedAt: current.info.ModTime().UTC(),
		SizeBytes: current.info.Size(), Entries: []Entry{},
	}
	if opts.FileName != "" {
		page.FileSelection = "named"
	}
	var identity string
	if state != nil {
		identity, err = fileIdentity(current.file)
		if err != nil {
			return fmt.Errorf("identify report: %w", err)
		}
	}
	switch {
	case opts.FromByte != nil:
		page.StartByte = *opts.FromByte
		if page.StartByte < 0 || page.StartByte > page.SizeBytes {
			return fmt.Errorf("%w: %d (report size %d bytes)", ErrOffset, page.StartByte, page.SizeBytes)
		}
	case opts.FromEnd:
		page.StartByte = page.SizeBytes
	case !opts.FromStart:
		page.StartByte, page.Reset, err = state.resume(root, current, identity)
		if err != nil {
			return err
		}
	}
	if err := readPage(current.file, opts, &page); err != nil {
		return fmt.Errorf("read report %q: %w", current.name, err)
	}
	page.EntriesShown = len(page.Entries)
	var next cursor
	if state != nil {
		digest, err := precedingDigest(current.file, page.NextByte)
		if err != nil {
			return fmt.Errorf("check report before saving cursor: %w", err)
		}
		next = cursor{cursorVersion, current.name, identity, page.NextByte, digest}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := publish(page); err != nil {
		return fmt.Errorf("write page: %w", err)
	}
	if state != nil {
		if err := state.save(next); err != nil {
			return fmt.Errorf("save log cursor %q: %w", opts.CursorName, err)
		}
	}
	return nil
}

func selectReport(root *os.Root, name string) (report, error) {
	if name == "" {
		var err error
		name, err = newestReport(root)
		if err != nil {
			return report{}, err
		}
		if name == "" {
			return report{}, noReport(root.Name(), "")
		}
	}
	selected, err := openReport(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return report{}, noReport(root.Name(), name)
	}
	return selected, err
}

func noReport(dir, name string) error {
	const hint = "Use --profile-dir to select the running or last game's directory, or --own-profile for the player's default."
	if name != "" {
		return fmt.Errorf("no RPT named %q in %q. %s", name, dir, hint)
	}
	return fmt.Errorf("no RPT in %q. %s", dir, hint)
}

func newestReport(root *os.Root) (string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	var name string
	var modified time.Time
	for {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !ValidFileName(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			when := info.ModTime()
			if info.Mode().IsRegular() && (name == "" || when.After(modified) ||
				(when.Equal(modified) && entry.Name() > name)) {
				name, modified = entry.Name(), when
			}
		}
		if errors.Is(err, io.EOF) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
}

func openReport(root *os.Root, name string) (report, error) {
	if !ValidFileName(name) {
		return report{}, fmt.Errorf("invalid RPT file name %q", name)
	}
	info, err := root.Lstat(name)
	if err != nil {
		return report{}, err
	}
	if !info.Mode().IsRegular() {
		return report{}, fmt.Errorf("RPT %q must be a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return report{}, err
	}
	info, err = file.Stat()
	if err != nil {
		file.Close()
		return report{}, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return report{}, fmt.Errorf("RPT %q must be a regular file", name)
	}
	return report{file: file, info: info, name: name}, nil
}
