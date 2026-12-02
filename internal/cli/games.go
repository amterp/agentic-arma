package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sync"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gameproc"
	"github.com/amterp/ra"
)

var errParallelPID = errors.New("a parallel game requires --pid")
var errSelectedGameGone = errors.New("the selected game exited")

func ownedGames(ctx context.Context, host game.Host) ([]game.Process, error) {
	if host == nil {
		return nil, errors.New("this machine's game processes cannot be listed")
	}
	sid, err := host.UserSID()
	if err != nil {
		return nil, err
	}
	processes, err := host.Processes(ctx)
	if err != nil {
		return nil, err
	}
	return gameproc.OwnedBy(processes, sid), nil
}

func findGame(processes []game.Process, pid uint32) (game.Process, bool) {
	for _, process := range processes {
		if process.PID == pid {
			return process, true
		}
	}
	return game.Process{}, false
}

type gamesCommand struct{ used *bool }

func registerGames(root *ra.Cmd, stdout io.Writer) gamesCommand {
	cmd := newCommand("games", "List this Windows user's running Arma 3 games and their PIDs, even before a bridge answers.", stdout)
	return gamesCommand{used: must(root.RegisterCmd(cmd))}
}

func (c gamesCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	processes, err := ownedGames(ctx, deps.Game)
	if err != nil {
		return liveError(stderr, "games", err)
	}
	local, err := deps.appData()
	if err != nil {
		return liveError(stderr, "games", err)
	}
	slices.SortFunc(processes, func(a, b game.Process) int {
		return cmp.Compare(a.PID, b.PID)
	})
	type entry struct {
		PID                  uint32 `json:"pid"`
		Session              uint32 `json:"session"`
		CreatedFiletime100ns uint64 `json:"created_filetime_100ns,string"`
		Parallel             string `json:"parallel,omitempty"`
		ProfileDir           string `json:"profile_dir,omitempty"`
		Play                 bool   `json:"play,omitempty"`
	}
	list := make([]entry, 0, len(processes))
	for _, process := range processes {
		row := entry{PID: process.PID, Session: process.Session, CreatedFiletime100ns: process.CreatedTicks}
		record, parallel, err := launchForProcess(local, process)
		if err != nil {
			fmt.Fprintf(stderr, "%s games: profile for pid %d: %v\n", name, process.PID, err)
		} else if record != nil {
			row.Parallel, row.Play = parallel, record.Play
			if record.ManagedProfile {
				row.ProfileDir = record.ReportDir
			}
		}
		list = append(list, row)
	}
	if !printJSON(stdout, stderr, "games", list) {
		return exitIncomplete
	}
	return 0
}

type gameSelection struct {
	deps   Dependencies
	dial   client.Dial
	native bool
	mu     sync.Mutex
	chosen game.Process
}

func bindGameSelection(deps Dependencies) Dependencies {
	native := deps.Bridge.Dial == nil
	if deps.Game == nil || native && runtime.GOOS != "windows" {
		return deps
	}
	bridge := deps.Bridge
	if native {
		bridge = client.NewLocal()
	}
	selection := &gameSelection{deps: deps, dial: bridge.Dial, native: native}
	bridge.Dial = selection.connect
	deps.Bridge, deps.selection = bridge, selection
	return deps
}

func (s *gameSelection) choose(processes []game.Process, pid uint32) (game.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chosen.PID != 0 {
		if pid != 0 && pid != s.chosen.PID {
			return game.Process{}, errors.New("this command already selected a different game")
		}
		if now, ok := findGame(processes, s.chosen.PID); !ok || !sameProcess(now, s.chosen) {
			return game.Process{}, fmt.Errorf("%w: %w (pid %d)", client.ErrUnavailable, errSelectedGameGone, s.chosen.PID)
		}
		return s.chosen, nil
	}
	if pid == 0 {
		switch len(processes) {
		case 0:
			return game.Process{}, nil
		case 1:
			local, err := s.deps.appData()
			if err != nil {
				return game.Process{}, err
			}
			if _, err := implicitLaunch(local, processes[0]); err != nil {
				return game.Process{}, err
			}
			pid = processes[0].PID
		default:
			return game.Process{}, gameproc.Ambiguous(processes)
		}
	}
	process, found := findGame(processes, pid)
	if !found && (s.native || len(processes) != 0) {
		return game.Process{}, fmt.Errorf("%w: no Arma 3 process for this user has PID %d", client.ErrUnavailable, pid)
	}
	s.chosen = process
	return process, nil
}

func (s *gameSelection) connect(ctx context.Context, pid uint32) (transport.Conn, uint32, error) {
	processes, err := ownedGames(ctx, s.deps.Game)
	if err != nil {
		return nil, 0, err
	}
	process, err := s.choose(processes, pid)
	if err != nil {
		return nil, 0, err
	}
	if process.PID == 0 {
		if !s.native {
			return s.dial(ctx, pid)
		}
		return nil, 0, fmt.Errorf("%w: %w", client.ErrUnavailable, gameproc.ErrNoGame)
	}
	conn, actual, err := s.dial(ctx, process.PID)
	if err != nil {
		return nil, actual, err
	}
	now, err := ownedGames(ctx, s.deps.Game)
	if current, found := findGame(now, process.PID); err != nil || !found || !sameProcess(current, process) || actual != process.PID {
		_ = conn.Close()
		return nil, actual, fmt.Errorf("%w: process identity changed for pid %d", client.ErrUnavailable, process.PID)
	}
	return conn, actual, nil
}

func sameProcess(a, b game.Process) bool {
	return a.PID == b.PID && a.CreatedTicks == b.CreatedTicks && a.OwnerSID == b.OwnerSID && a.Session == b.Session
}

func launchForPID(ctx context.Context, deps Dependencies, pid uint32) (*launchRecord, error) {
	if deps.Game == nil {
		return nil, nil
	}
	processes, err := ownedGames(ctx, deps.Game)
	if err != nil {
		return nil, err
	}
	process, found := findGame(processes, pid)
	if err := deps.selection.verify(process); err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	local, err := deps.appData()
	if err != nil {
		return nil, err
	}
	record, _, err := launchForProcess(local, process)
	return record, err
}

func (s *gameSelection) pid() uint32 {
	return s.process().PID
}

func (s *gameSelection) process() game.Process {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chosen
}

func (s *gameSelection) verify(process game.Process) error {
	if s != nil {
		chosen := s.process()
		if chosen.PID != 0 && !sameProcess(chosen, process) {
			return fmt.Errorf("%w (pid %d)", errSelectedGameGone, chosen.PID)
		}
	}
	return nil
}

func (s *gameSelection) pin(process game.Process) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chosen.PID == 0 {
		s.chosen = process
	}
}
