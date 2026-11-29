//go:build !windows

package client

import (
	"context"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

func DialLocal(_ context.Context, _ uint32) (transport.Conn, uint32, error) {
	return nil, 0, ErrNotGameMachine
}
