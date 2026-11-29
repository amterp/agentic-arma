package client

import (
	"errors"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/winio"
	"github.com/amterp/agentic-arma/internal/gameproc"
)

// With no game, callers such as sync must be able to tell that nothing can
// be holding a mission open, as they can when a game has no bridge pipe.
func TestDialLocalWithoutAGameIsUnavailable(t *testing.T) {
	sid, err := winio.CurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	processes, err := gameproc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(gameproc.OwnedBy(processes, sid.String())) != 0 {
		t.Skip("a game of this user is running")
	}
	_, _, err = DialLocal(t.Context(), 0)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, gameproc.ErrNoGame) {
		t.Fatalf("DialLocal with no game: %v, want ErrUnavailable and ErrNoGame", err)
	}
}
