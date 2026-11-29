package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const cacheKeyVersion = 1

// CacheKey names a line's audio by everything that shapes it: the backend's
// ID and the whole request. Changing either makes new audio; nothing else does.
func CacheKey(backendID string, r Request) (string, error) {
	// encoding/json writes struct fields in declaration order and map keys
	// sorted, so the same request always hashes the same way.
	envelope, err := json.Marshal(struct {
		Version   int     `json:"version"`
		BackendID string  `json:"backend_id"`
		Request   Request `json:"request"`
	}{cacheKeyVersion, backendID, r})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(envelope)
	return hex.EncodeToString(sum[:]), nil
}

// Cache keeps each line's dry engine output, so rebuilding a dialogue
// synthesizes only the lines that changed.
type Cache struct{ Dir string }

func (c Cache) path(key string) string { return filepath.Join(c.Dir, key+".wav") }

// Get returns the cached audio for a key. A file that no longer reads as a
// WAV is treated as missing, so a damaged entry is synthesized again.
func (c Cache) Get(key string) (Speech, bool, error) {
	data, err := os.ReadFile(c.path(key))
	if errors.Is(err, fs.ErrNotExist) {
		return Speech{}, false, nil
	}
	if err != nil {
		return Speech{}, false, fmt.Errorf("read cached line: %w", err)
	}
	speech, err := DecodeWAV(data)
	if err != nil {
		return Speech{}, false, nil
	}
	return speech, true, nil
}

// Put stores audio under its key, through a temporary file and a rename so an
// interrupted write never leaves a truncated entry.
func (c Cache) Put(key string, s Speech) error {
	data, err := EncodeWAV(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return fmt.Errorf("create the line cache: %w", err)
	}
	file, err := os.CreateTemp(c.Dir, "line-*.tmp")
	if err != nil {
		return fmt.Errorf("write cached line: %w", err)
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write cached line: %w", err)
	}
	if err := os.Rename(file.Name(), c.path(key)); err != nil {
		return fmt.Errorf("write cached line: %w", err)
	}
	return nil
}
