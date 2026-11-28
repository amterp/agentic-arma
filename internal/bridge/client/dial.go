package client

import (
	"context"
	"errors"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

var ErrBusy = errors.New("game bridge is busy")
var ErrUnavailable = errors.New("game bridge is unavailable")

type Dial func(ctx context.Context, pid uint32) (transport.Conn, uint32, error)
