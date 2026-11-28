package localstate

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var ErrLocked = errors.New("file is locked")

func OpenLock(root *os.Root, name string) (*os.File, error) {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := Lock(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func ReadJSON(root *os.Root, name string, maxBytes int64, result any) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return fmt.Errorf("%q must be a regular state file of at most %d bytes", name, maxBytes)
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(body)
	if int64(len(body)) > maxBytes || len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("invalid state object")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after state object")
	}
	return nil
}

func WriteJSON(root *os.Root, name string, value any) error {
	temp := filepath.Join(filepath.Dir(name), ".state-"+rand.Text())
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(temp, name)
}
