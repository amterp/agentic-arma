package main

import (
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
)

func main() {
	deps := cli.Dependencies{
		HTTP:     &http.Client{Timeout: 30 * time.Second},
		CacheDir: os.UserCacheDir,
		HEMTT:    check.HEMTT{},
		Stdin:    os.Stdin,
		Game:     game.NewHost(),
		Clock:    game.Clock{Sleep: sleep, Now: time.Now},
		Env:      os.Getenv,
		NewID:    func() string { return strings.ToLower(rand.Text()[:10]) },
	}
	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, deps))
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
