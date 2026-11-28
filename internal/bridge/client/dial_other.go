//go:build !windows

package client

import (
	"context"
	"errors"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

func DialLocal(_ context.Context, _ uint32) (transport.Conn, uint32, error) {
	return nil, 0, errors.New("live bridge commands require the Windows CLI on the game machine")
}
