package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
)

func canonicalPath(name string) (string, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	return canonicalAbsolute(abs)
}

func canonicalAbsolute(abs string) (string, error) {
	resolved, err := filepath.EvalSymlinks(abs)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return "", err
	}
	resolved, err = canonicalAbsolute(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(abs)), nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isWithin(root, name string) bool {
	relative, err := filepath.Rel(root, name)
	return err == nil && filepath.IsLocal(relative)
}

// WindowsName reports whether Windows can hold a file or directory with this
// name: no reserved device name or character, and no trailing dot or space.
func WindowsName(name string) bool {
	if name == "" || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		strings.ContainsAny(name, `<>:"/\|?*`) || strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) {
		return false
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if number, ok := strings.CutPrefix(stem, prefix); ok && len([]rune(number)) == 1 &&
			strings.Contains("0123456789¹²³", number) {
			return false
		}
	}
	return true
}

func foldName(name string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			least = min(least, next)
		}
		return least
	}, name)
}

func checkedDir(root *os.Root, name string) (*os.Root, error) {
	for here := filepath.Clean(name); here != "."; here = filepath.Dir(here) {
		info, err := root.Lstat(here)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%q must be an ordinary directory", here)
		}
	}
	return root.OpenRoot(name)
}

func readTree(ctx context.Context, source *os.Root, visitor func(string, fs.DirEntry) error) error {
	return fs.WalkDir(source.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if !WindowsName(entry.Name()) || (!entry.IsDir() && !entry.Type().IsRegular()) {
			return fmt.Errorf("cannot copy or hash %q: need ordinary files and Windows-safe names", name)
		}
		return visitor(name, entry)
	})
}

func openFile(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%q must be a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("%q changed before it could be read", name)
	}
	return file, actual, nil
}

func visitContents(ctx context.Context, source, destination *os.Root) (string, error) {
	digest := sha256.New()
	seen := make(map[string]string)
	err := readTree(ctx, source, func(name string, entry fs.DirEntry) error {
		key := path.Join(path.Dir(name), foldName(entry.Name()))
		if previous, exists := seen[key]; exists {
			return fmt.Errorf("conflicting Windows paths %q and %q", previous, name)
		}
		seen[key] = name

		native := filepath.FromSlash(name)
		io.WriteString(digest, name)
		digest.Write([]byte{0})
		if entry.IsDir() {
			digest.Write([]byte{'d'})
			if destination != nil {
				return destination.Mkdir(native, 0700)
			}
			return nil
		}
		digest.Write([]byte{'f'})
		return readContents(source, native, func(file *os.File, sizeBytes int64) error {
			digest.Write(binary.BigEndian.AppendUint64(nil, uint64(sizeBytes)))
			var writer io.Writer = digest
			if destination != nil {
				output, err := destination.OpenFile(native, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if err != nil {
					return err
				}
				defer output.Close()
				writer = io.MultiWriter(digest, output)
				if err := copyContents(ctx, writer, file, sizeBytes); err != nil {
					return err
				}
				return output.Close()
			}
			return copyContents(ctx, writer, file, sizeBytes)
		})
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func readContents(root *os.Root, name string, read func(*os.File, int64) error) error {
	file, info, err := openFile(root, name)
	if err != nil {
		return err
	}
	defer file.Close()
	return read(file, info.Size())
}

type checkedReader struct {
	ctx context.Context
	io.Reader
}

func (r checkedReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}

func copyContents(ctx context.Context, dst io.Writer, src *os.File, sizeBytes int64) error {
	writtenBytes, err := io.Copy(dst, checkedReader{ctx, io.LimitReader(src, sizeBytes+1)})
	if err != nil {
		return err
	}
	if writtenBytes != sizeBytes {
		return fmt.Errorf("%q changed size during the copy", src.Name())
	}
	return nil
}

func matchingCopy(ctx context.Context, source, destination *os.Root) (string, error) {
	copied, err := visitContents(ctx, source, destination)
	if err != nil {
		return "", err
	}
	current, err := visitContents(ctx, source, nil)
	if err != nil {
		return "", err
	}
	if current != copied {
		return "", errors.New("mission changed during the copy")
	}
	return copied, nil
}

// AllowedScript reports whether a path names a mission script or config file.
func AllowedScript(name string) bool {
	if strings.EqualFold(path.Base(name), "description.ext") {
		return true
	}
	return slices.Contains([]string{".sqf", ".sqs", ".fsm", ".hpp", ".inc"}, strings.ToLower(path.Ext(name)))
}

// MaxAssetBytes bounds one audio or conversation file sync installs.
const MaxAssetBytes = 32 << 20

// AllowedAsset reports whether a path names a sound the game plays from a
// mission (.ogg, .wss, .wav) or a conversation file (.bikb).
func AllowedAsset(name string) bool {
	return IsBinaryAsset(name) || strings.EqualFold(path.Ext(name), ".bikb")
}

// IsBinaryAsset reports whether a path names a sound file, whose bytes are
// copied as they are rather than read as text.
func IsBinaryAsset(name string) bool {
	return slices.Contains([]string{".ogg", ".wss", ".wav"}, strings.ToLower(path.Ext(name)))
}

// Syncable reports whether sync installs a file with this path.
func Syncable(name string) bool { return AllowedScript(name) || AllowedAsset(name) }

func stagedPaths(ctx context.Context, source *os.Root, requested []string) ([]string, error) {
	var paths []string
	if len(requested) == 0 {
		err := readTree(ctx, source, func(name string, entry fs.DirEntry) error {
			if !entry.IsDir() && Syncable(name) {
				paths = append(paths, name)
			}
			return nil
		})
		return paths, err
	}
	seen := make(map[string]bool)
	for _, requested := range requested {
		name := strings.ReplaceAll(requested, `\`, "/")
		for _, segment := range strings.Split(name, "/") {
			if !WindowsName(segment) {
				return nil, fmt.Errorf("invalid relative path %q", requested)
			}
		}
		if !Syncable(name) {
			return nil, fmt.Errorf("unsupported file %q: sync installs scripts (.sqf, .sqs, .fsm, .hpp, .inc, description.ext), sounds (.ogg, .wss, .wav) and conversation files (.bikb)", requested)
		}
		key := foldName(name)
		if seen[key] {
			return nil, fmt.Errorf("duplicate path %q", requested)
		}
		seen[key] = true
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths, nil
}

func scriptEntry(root *os.Root, dir, name string) (fs.DirEntry, error) {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return entry, nil
		}
		if strings.EqualFold(entry.Name(), name) {
			return nil, fmt.Errorf("path %q differs in case from existing path %q", name, entry.Name())
		}
	}
	return nil, nil
}

func scriptFile(root *os.Root, name string, createParents bool) (exists bool, err error) {
	parent := "."
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		entry, err := scriptEntry(root, parent, part)
		if err != nil {
			return false, err
		}
		parent = path.Join(parent, part)
		if entry == nil {
			if !createParents {
				return false, fmt.Errorf("script directory %q: %w", parent, fs.ErrNotExist)
			}
			if err := root.Mkdir(filepath.FromSlash(parent), 0700); err != nil {
				return false, err
			}
		} else if !entry.IsDir() {
			return false, fmt.Errorf("script directory %q is not an ordinary directory", parent)
		}
	}
	entry, err := scriptEntry(root, parent, parts[len(parts)-1])
	if err != nil || entry == nil {
		return false, err
	}
	if !entry.Type().IsRegular() {
		return false, fmt.Errorf("script %q is not a regular file", name)
	}
	return true, nil
}

func copyScript(ctx context.Context, source, stage *os.Root, name string) error {
	exists, err := scriptFile(source, name, false)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%q: %w", name, fs.ErrNotExist)
	}
	native := filepath.FromSlash(name)
	return readContents(source, native, func(input *os.File, sizeBytes int64) error {
		if AllowedAsset(name) && sizeBytes > MaxAssetBytes {
			return fmt.Errorf("%q is %d bytes; sync installs audio and conversation files of at most %d bytes", name, sizeBytes, MaxAssetBytes)
		}
		exists, err := scriptFile(stage, name, true)
		if err != nil {
			return err
		}
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		if exists {
			flags = os.O_WRONLY | os.O_TRUNC
		}
		output, err := stage.OpenFile(native, flags, 0600)
		if err != nil {
			return err
		}
		defer output.Close()
		if err := copyContents(ctx, output, input, sizeBytes); err != nil {
			return err
		}
		return output.Close()
	})
}
