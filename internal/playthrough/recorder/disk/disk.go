// Package disk is the one place the extension touches the file system: it
// makes the recording directory, lists it, and creates new files there for
// appending. A test holds it to those calls.
package disk

import (
	"io"
	"os"

	"github.com/amterp/agentic-arma/internal/playthrough/format"
	"github.com/amterp/agentic-arma/internal/playthrough/recorder"
)

// Dir is the recording directory.
type Dir struct{ path string }

// LocalAppData returns the recording directory below the user's Local
// AppData, which is where os.UserCacheDir points on Windows.
func LocalAppData() (Dir, error) {
	local, err := os.UserCacheDir()
	if err != nil {
		return Dir{}, err
	}
	return Dir{path: format.StoreDir(local)}, nil
}

func (d Dir) MakeDir() error {
	return os.MkdirAll(d.path, 0o700)
}

func (d Dir) List() ([]recorder.File, error) {
	entries, err := os.ReadDir(d.path)
	if err != nil {
		return nil, err
	}
	files := make([]recorder.File, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, recorder.File{Name: entry.Name(), SizeBytes: info.Size()})
	}
	return files, nil
}

func (d Dir) CreateNew(name string) (io.WriteCloser, error) {
	return os.OpenFile(d.path+string(os.PathSeparator)+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
}
