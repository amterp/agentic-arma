package gamelog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const (
	cursorVersion   = 1
	cursorMaxBytes  = 4096
	digestTailBytes = 4096
)

type cursor struct {
	Version      int    `json:"version"`
	File         string `json:"file"`
	Identity     string `json:"identity"`
	NextByte     int64  `json:"next_byte"`
	PrecedingSHA string `json:"preceding_sha256"`
}

type cursorStore struct {
	path string
	lock *os.File
}

func openCursorStore(cacheDir func() (string, error), profileDir string, opts Options) (*cursorStore, error) {
	cache, err := cacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "aarma", "log")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(profileDir + "\x00" + opts.FileName + "\x00" + opts.CursorName))
	path := filepath.Join(dir, hex.EncodeToString(key[:]))
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := localstate.Lock(lock); err != nil {
		lock.Close()
		if errors.Is(err, localstate.ErrLocked) {
			return nil, errors.New("cursor is in use")
		}
		return nil, err
	}
	return &cursorStore{path: path + ".json", lock: lock}, nil
}

func (s *cursorStore) load() (cursor, error) {
	var saved cursor
	file, err := os.Open(s.path)
	if err != nil {
		return saved, err
	}
	defer file.Close()
	encoded, err := io.ReadAll(io.LimitReader(file, cursorMaxBytes+1))
	if err != nil {
		return saved, err
	}
	if len(encoded) > cursorMaxBytes || json.Unmarshal(encoded, &saved) != nil ||
		saved.Version != cursorVersion || !ValidFileName(saved.File) || saved.NextByte < 0 ||
		saved.Identity == "" || len(saved.PrecedingSHA) != sha256.Size*2 {
		return cursor{}, errors.New("invalid or unsupported log cursor. Use --from-start or --from-end to reset it")
	}
	return saved, nil
}

func (s *cursorStore) resume(root *os.Root, current report, currentIdentity string) (int64, *Reset, error) {
	saved, err := s.load()
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	reset := &Reset{PreviousFile: saved.File, PreviousNextByte: saved.NextByte}
	switch {
	case saved.File != current.name:
		reset.Reason = "rotated"
		reset.PreviousUnreadBytes = unreadBytes(root, saved)
		reset.PreviousUnavailable = reset.PreviousUnreadBytes == nil
	case saved.Identity != currentIdentity:
		reset.Reason = "replaced"
		reset.PreviousUnavailable = true
	case saved.NextByte > current.info.Size():
		reset.Reason = "truncated"
		reset.PreviousUnavailable = true
	default:
		digest, err := precedingDigest(current.file, saved.NextByte)
		if err != nil {
			return 0, nil, err
		}
		if digest == saved.PrecedingSHA {
			return saved.NextByte, nil, nil
		}
		reset.Reason = "changed"
		reset.PreviousUnavailable = true
	}
	return 0, reset, nil
}

func unreadBytes(root *os.Root, saved cursor) *int64 {
	old, err := openReport(root, saved.File)
	if err != nil {
		return nil
	}
	defer old.file.Close()
	identity, err := fileIdentity(old.file)
	if err != nil || identity != saved.Identity || saved.NextByte > old.info.Size() {
		return nil
	}
	digest, err := precedingDigest(old.file, saved.NextByte)
	if err != nil || digest != saved.PrecedingSHA {
		return nil
	}
	unreadBytes := old.info.Size() - saved.NextByte
	return &unreadBytes
}

func precedingDigest(file io.ReaderAt, offsetByte int64) (string, error) {
	sizeBytes := min(offsetByte, digestTailBytes)
	tail := make([]byte, sizeBytes)
	if sizeBytes > 0 {
		if _, err := file.ReadAt(tail, offsetByte-sizeBytes); err != nil {
			return "", err
		}
	}
	digest := sha256.Sum256(tail)
	return hex.EncodeToString(digest[:]), nil
}

func (s *cursorStore) save(next cursor) error {
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".cursor-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	err = json.NewEncoder(temp).Encode(next)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write cursor: %w", err)
	}
	return os.Rename(temp.Name(), s.path)
}
