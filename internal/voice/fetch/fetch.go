// Package fetch downloads and installs the pinned speech engine and model that
// `aarma voice fetch` puts in the user's cache. It is the one place the
// project downloads code, so every byte is pinned: each asset's size and
// SHA-256 are compiled in, and an archive is checked before it is unpacked.
package fetch

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/workspace"
)

// Asset is one pinned download: a .tar.bz2 with a single top-level directory.
type Asset struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	License   string `json:"license"`
	// Skip names paths inside the archive that are not installed, such as
	// data under a license the install should not carry.
	Skip []string `json:"-"`
	// Keep, when set, names the only paths inside the archive that are
	// installed, for an archive that ships much more than aarma runs.
	Keep []string `json:"-"`
	// Probe is a file the installed directory must hold, to tell a complete
	// install from anything else under the same name.
	Probe string `json:"-"`
}

// Dir is the asset's install directory below the voice store. It names the
// version and the hash, so a different pin never shares a directory with
// this one and an install never replaces a directory in place.
func (a Asset) Dir() string {
	return a.Name + "-" + a.Version + "-" + a.SHA256[:12]
}

// Limits bound what an unpacked archive may write. The pinned archives are
// far inside them; they stop a damaged or substituted archive from filling the
// disk before its checksum would have been compared.
type Limits struct {
	TotalBytes int64
	FileBytes  int64
	Entries    int
}

var DefaultLimits = Limits{TotalBytes: 1 << 30, FileBytes: 512 << 20, Entries: 10_000}

// Downloader sends one request; *http.Client is one.
type Downloader interface {
	Do(*http.Request) (*http.Response, error)
}

// NewClient returns the client fetch uses. It has no whole-request timeout,
// which would cut off a slow 130 MB download, but bounds connecting, the TLS
// handshake and waiting for headers; Fetch bounds stalls itself. It refuses a
// redirect that leaves HTTPS: GitHub serves release assets through a
// redirect to its own storage.
func NewClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 15 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if request.URL.Scheme != "https" {
				return fmt.Errorf("refused a redirect to %s, which is not HTTPS", request.URL.Redacted())
			}
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			return nil
		},
	}
}

// StallTimeout is how long a download may receive nothing before it is
// abandoned.
const StallTimeout = 60 * time.Second

// Store is the directory the engine and models are installed in.
type Store struct{ Dir string }

// OpenStore returns the voice store below a cache directory. It refuses one
// inside a git checkout, so a fetched engine never lands where a commit could
// pick it up.
func OpenStore(cache string) (Store, error) {
	dir, err := filepath.Abs(filepath.Join(cache, "aarma", "voice"))
	if err != nil {
		return Store{}, err
	}
	if checkout, inside := localstate.GitCheckout(dir); inside {
		return Store{}, fmt.Errorf("the cache directory %s is inside the git checkout %s; nothing fetched is ever written into a repository. Point the user cache elsewhere", dir, checkout)
	}
	return Store{Dir: dir}, nil
}

// Path is where an asset is installed.
func (s Store) Path(a Asset) string { return filepath.Join(s.Dir, a.Dir()) }

// Installed reports whether an asset's directory is complete.
func (s Store) Installed(a Asset) bool {
	info, err := os.Stat(filepath.Join(s.Path(a), filepath.FromSlash(a.Probe)))
	return err == nil && info.Mode().IsRegular()
}

// Result says what Fetch did with one asset.
type Result struct {
	Asset      Asset  `json:"asset"`
	Path       string `json:"path"`
	Downloaded bool   `json:"downloaded"`
}

// Fetch installs an asset unless it already is. It removes what an
// interrupted earlier fetch left, downloads the archive to a temporary file
// while hashing it, requires the pinned size and SHA-256, unpacks into a
// temporary directory, and renames that into place.
func (s Store) Fetch(ctx context.Context, client Downloader, a Asset, limits Limits) (Result, error) {
	result := Result{Asset: a, Path: s.Path(a)}
	if s.Installed(a) {
		return result, nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return result, fmt.Errorf("create the voice store: %w", err)
	}
	s.removeLeftovers()
	if _, err := os.Lstat(result.Path); err == nil {
		return result, fmt.Errorf("%s exists but is not a complete install of %s. Remove it and fetch again", result.Path, a.Name)
	}
	archive, err := s.download(ctx, client, a)
	if err != nil {
		return result, err
	}
	defer os.Remove(archive)
	staging := filepath.Join(s.Dir, ".tmp-"+randomSuffix())
	if err := unpack(archive, staging, a.installs, limits); err != nil {
		os.RemoveAll(staging)
		return result, fmt.Errorf("unpack %s: %w", a.Name, err)
	}
	if _, err := os.Stat(filepath.Join(staging, filepath.FromSlash(a.Probe))); err != nil {
		os.RemoveAll(staging)
		return result, fmt.Errorf("unpack %s: the archive has no %s", a.Name, a.Probe)
	}
	if err := os.Rename(staging, result.Path); err != nil {
		os.RemoveAll(staging)
		return result, fmt.Errorf("install %s: %w", a.Name, err)
	}
	result.Downloaded = true
	return result, nil
}

// removeLeftovers deletes temporary files and directories an interrupted
// fetch left. Only names this package creates are touched.
func (s Store) removeLeftovers() {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") || strings.HasPrefix(entry.Name(), ".download-") {
			os.RemoveAll(filepath.Join(s.Dir, entry.Name()))
		}
	}
}

func (s Store) download(ctx context.Context, client Downloader, a Asset) (string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", a.Name, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s answered %s", a.Name, a.URL, response.Status)
	}
	file, err := os.CreateTemp(s.Dir, ".download-*")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		file.Close()
		if !keep {
			os.Remove(file.Name())
		}
	}()
	stall := time.AfterFunc(StallTimeout, func() {
		cancel(fmt.Errorf("received nothing for %s", StallTimeout))
	})
	defer stall.Stop()
	hash := sha256.New()
	body := &stallReader{reader: io.LimitReader(response.Body, a.SizeBytes+1), timer: stall}
	written, err := io.Copy(io.MultiWriter(file, hash), body)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			err = cause
		}
		return "", fmt.Errorf("download %s: %w", a.Name, err)
	}
	if written != a.SizeBytes {
		return "", fmt.Errorf("download %s: got %d bytes, the pinned release has %d. Nothing was installed", a.Name, written, a.SizeBytes)
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); sum != a.SHA256 {
		return "", fmt.Errorf("download %s: its SHA-256 is %s, the pinned release's is %s. Nothing was installed", a.Name, sum, a.SHA256)
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	keep = true
	return file.Name(), nil
}

// stallReader restarts the stall timer each time data arrives.
type stallReader struct {
	reader io.Reader
	timer  *time.Timer
}

func (r *stallReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.timer.Reset(StallTimeout)
	}
	return n, err
}

// installs reports whether a path inside the archive, below its top-level
// directory, is installed.
func (a Asset) installs(name string) bool {
	if within(name, a.Skip) {
		return false
	}
	return len(a.Keep) == 0 || within(name, a.Keep)
}

// unpack writes the regular files and directories of a .tar.bz2 that
// installs accepts below dir, dropping the archive's single top-level
// directory. The size limits count only what is written. An installed entry of
// any other type (link, device, FIFO) is refused, as is any name in the archive
// that is absolute, climbs out, uses a backslash, or that Windows cannot hold.
func unpack(archive, dir string, installs func(string) bool, limits Limits) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	reader := tar.NewReader(bzip2.NewReader(file))
	var total int64
	top := ""
	for entries := 0; ; entries++ {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if entries >= limits.Entries {
			return fmt.Errorf("the archive has more than %d entries", limits.Entries)
		}
		name, err := entryName(header.Name)
		if err != nil {
			return err
		}
		first, rest, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		} else if first != top {
			return fmt.Errorf("the archive has more than one top-level directory (%s and %s)", top, first)
		}
		if rest == "" || !installs(rest) {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(rest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size > limits.FileBytes {
				return fmt.Errorf("%s is %d bytes, over the %d-byte limit for one file", rest, header.Size, limits.FileBytes)
			}
			if total += header.Size; total > limits.TotalBytes {
				return fmt.Errorf("the archive holds more than %d bytes", limits.TotalBytes)
			}
			if err := writeEntry(root, rest, header, reader); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a regular file or directory (tar type %q); the pinned archives hold none", rest, header.Typeflag)
		}
	}
}

func entryName(raw string) (string, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(raw, "./"), "/")
	switch {
	case name == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, `\`):
		return "", fmt.Errorf("refused the archive entry %q", raw)
	case path.Clean(name) != name || !fs.ValidPath(name):
		return "", fmt.Errorf("refused the archive entry %q, which climbs out or is not clean", raw)
	}
	for _, segment := range strings.Split(name, "/") {
		if !workspace.WindowsName(segment) {
			return "", fmt.Errorf("refused the archive entry %q, a name Windows cannot hold", raw)
		}
	}
	return name, nil
}

func within(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if name == prefix || strings.HasPrefix(name, prefix+"/") {
			return true
		}
	}
	return false
}

func writeEntry(root *os.Root, name string, header *tar.Header, reader io.Reader) error {
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	mode := os.FileMode(0o644)
	if header.Mode&0o111 != 0 && runtime.GOOS != "windows" {
		mode = 0o755
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(reader, header.Size))
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return err
	}
	if written != header.Size {
		return fmt.Errorf("%s ends early: %d of %d bytes", name, written, header.Size)
	}
	return nil
}

func randomSuffix() string {
	var bytes [6]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}
