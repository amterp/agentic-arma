package client

import (
	"context"
	"errors"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

var ErrBusy = errors.New("game bridge is busy")
var ErrUnavailable = errors.New("game bridge is unavailable")

// ErrNotGameMachine is what a dial returns where no game can run.
var ErrNotGameMachine = errors.New("live bridge commands require the Windows CLI on the game machine")

type Dial func(ctx context.Context, pid uint32) (transport.Conn, uint32, error)
