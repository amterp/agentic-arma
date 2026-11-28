package main

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/amterp/agentic-arma/internal/cli"
)

func main() {
	deps := cli.Dependencies{
		HTTP:     &http.Client{Timeout: 30 * time.Second},
		CacheDir: os.UserCacheDir,
	}
	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, deps))
}
