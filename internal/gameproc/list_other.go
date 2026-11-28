//go:build !windows

package gameproc

import "errors"

func List() ([]Process, error) {
	return nil, errors.New("finding the game requires the Windows machine it runs on")
}
