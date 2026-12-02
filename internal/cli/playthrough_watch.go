package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/gameproc"
	"github.com/amterp/agentic-arma/internal/playthrough"
	"github.com/amterp/ra"
)

const (
	// watchPollPeriod is how often a watch reads what the game has added.
	watchPollPeriod = 250 * time.Millisecond
	// watchBeatPeriod is how often a watch tells the game it is there. It
	// is well inside protocol.WatchAliveSeconds, so a few lost heartbeats
	// do not make the game say nobody is watching.
	watchBeatPeriod = 5 * time.Second
	// watchBeatLimit bounds one heartbeat, so a game that is loading costs
	// a watch nothing but that heartbeat.
	watchBeatLimit = time.Second
	// watchGoneAfter is how long a recording may stay as it is, with no
	// game answering, before the watch takes the game to be gone.
	watchGoneAfter = 10 * time.Second
)

// Why a watch ended.
const (
	watchMissionClosed    = "mission_closed"
	watchRecordingChanged = "recording_changed"
	watchGameGone         = "game_gone"
	watchEvents           = "events"
	watchWaitElapsed      = "wait_elapsed"
)

type watchFlags struct {
	cmd         *ra.Cmd
	id          *string
	afterLine   *int
	wait        *string
	kinds       *[]string
	requests    *bool
	samples     *bool
	still       *string
	quiet       *string
	entity      *string
	side        *string
	noText      *bool
	noHeartbeat *bool
	pid         *int64

	screenshotsDir *string
}

func registerWatchFlags(cmd *ra.Cmd) watchFlags {
	return watchFlags{
		cmd: cmd,
		id: must(ra.NewString("id").SetOptional(true).SetFlagOnly(true).
			SetUsage("The playthrough to follow. Without it: the one the game is recording, or the next it starts.").Register(cmd)),
		afterLine: must(ra.NewInt("after-line").SetDefault(0).SetOptional(true).SetFlagOnly(true).SetMin(0, true).
			SetUsage("Give only what recording lines after this one produced: last_line of the watch before, which named the same --id.").Register(cmd)),
		wait: must(ra.NewString("wait").SetOptional(true).SetFlagOnly(true).
			SetUsage("End as soon as anything was given, or after this long with nothing, such as 30s. Without it the watch runs until the recording ends.").Register(cmd)),
		kinds: must(ra.NewStringSlice("kind").SetOptional(true).SetFlagOnly(true).
			SetUsage("Only events of this kind, such as kill, feedback or task_state. Repeat for several.").Register(cmd)),
		requests: must(ra.NewBool("requests").SetFlagOnly(true).
			SetUsage("Of the player's messages, only requests: those that start with \"!\". Given beside any --kind; with none, nothing else is.").Register(cmd)),
		samples: must(ra.NewBool("samples").SetFlagOnly(true).
			SetUsage("Also give the raw samples (kinds sample_player, sample_units, sample_vehicles, sample_groups), a row per entity. They are most of a recording.").Register(cmd)),
		still: must(ra.NewString("still").SetOptional(true).SetFlagOnly(true).
			SetUsage(fmt.Sprintf("Also give an event of kind still when a living group's leader has moved less than %d m in this long, such as 120s. Once per stop.", playthrough.StillRadiusM)).Register(cmd)),
		quiet: must(ra.NewString("quiet").SetOptional(true).SetFlagOnly(true).
			SetUsage("Also give an event of kind quiet when nobody has been killed for this long, such as 180s. Once, and again after the next kill.").Register(cmd)),
		entity: must(ra.NewString("entity").SetOptional(true).SetFlagOnly(true).
			SetUsage("Of the events that name an entity, only those naming one whose name, class or ID contains this text, whatever its case.").Register(cmd)),
		side: must(ra.NewString("side").SetOptional(true).SetFlagOnly(true).SetEnumConstraint([]string{"WEST", "EAST", "GUER", "CIV"}).
			SetUsage("Of the events that name an entity, only those naming one recorded on this side. A vehicle has the side its crew had when it was first seen.").Register(cmd)),
		noText:         chatNoTextFlag(cmd),
		screenshotsDir: feedbackScreenshotsFlag(cmd),
		noHeartbeat: must(ra.NewBool("no-heartbeat").SetFlagOnly(true).
			SetUsage("Do not tell the game that an agent is watching. The player's requests are then answered with \"no agent is watching\".").Register(cmd)),
		pid: must(ra.NewInt64("pid").SetOptional(true).SetFlagOnly(true).SetMin(1, true).SetMax(maxPID, true).
			SetUsage("Arma 3 process ID, for the heartbeat.").Register(cmd)),
	}
}

// watchBeat is what one beat learned.
type watchBeat struct {
	// answered is whether a game answered.
	answered    bool
	recordingID string
	// err is why the game did not take a watch_alive request.
	err       error
	targetErr error
}

type watchLine struct {
	Line  int                    `json:"line"`
	Event playthrough.WatchEvent `json:"untrusted_game_output"`
}

type watchStarted struct {
	Watch string `json:"watch"`
	ID    string `json:"playthrough"`
	Note  string `json:"note"`
}

type watchEnded struct {
	Watch    string      `json:"watch"`
	Reason   string      `json:"reason"`
	ID       string      `json:"playthrough,omitempty"`
	LastLine int         `json:"last_line"`
	Ending   *endingInfo `json:"ending,omitempty"`
}

func optionalSpan(flag, text string) (time.Duration, error) {
	if text == "" {
		return 0, nil
	}
	d, err := span(flag, text)
	if err == nil && d == 0 {
		err = fmt.Errorf("--%s wants a length of time above zero, not %q", flag, text)
	}
	return d, err
}

func (f watchFlags) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies, store playthrough.Store) (int, error) {
	wait, err := optionalSpan("wait", *f.wait)
	still, stillErr := optionalSpan("still", *f.still)
	quiet, quietErr := optionalSpan("quiet", *f.quiet)
	if err := errors.Join(err, stillErr, quietErr); err != nil {
		return exitUsage, err
	}
	// A line number means something in one recording only, and the game
	// may have begun another since the watch that gave it.
	if *f.afterLine > 0 && *f.id == "" {
		return exitUsage, errors.New("--after-line needs --id, the playthrough the line number came from: the started and ended lines of the watch before name it")
	}
	options := playthrough.WatchOptions{Kinds: *f.kinds, Requests: *f.requests, Samples: *f.samples, ChatNoText: *f.noText,
		StillS: still.Seconds(), QuietS: quiet.Seconds(), Entity: *f.entity, Side: *f.side}
	w := &watch{f: f, deps: deps, store: store, stdout: stdout, stderr: stderr, options: options, id: *f.id,
		beating: !*f.noHeartbeat && options.PrintsRequests(), beats: make(chan watchBeat, 1)}
	started := deps.Clock.Now()
	// A heartbeat still on its way when the watch ends is given up.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A recording named by its ID is read before the game hears anything,
	// so reading a finished one never says that an agent is watching.
	if w.id != "" {
		if reason, err := w.read(); err != nil || reason != "" {
			return w.end(reason, err)
		}
	}
	w.last = w.beat(ctx)
	w.nextBeat = deps.Clock.Now().Add(watchBeatPeriod)
	if w.last.err != nil {
		fmt.Fprintf(stderr, "%s playthrough watch: the game did not take the heartbeat, so it tells the player that no agent is watching: %v\n", name, w.last.err)
	}
	for {
		w.heartbeat(ctx)
		if *f.id == "" && w.last.targetErr != nil {
			if errors.Is(w.last.targetErr, errSelectedGameGone) {
				return w.end(watchGameGone, nil)
			}
			return w.end("", w.last.targetErr)
		}
		reason, err := w.poll(ctx)
		if err != nil || reason != "" {
			return w.end(reason, err)
		}
		now := deps.Clock.Now()
		switch {
		case wait > 0 && w.printed:
			return w.end(watchEvents, nil)
		case w.file != nil && !w.last.answered && now.Sub(w.grewAt) >= watchGoneAfter:
			return w.end(watchGameGone, nil)
		case wait > 0 && now.Sub(started) >= wait:
			return w.end(watchWaitElapsed, nil)
		}
		if err := deps.Clock.Sleep(ctx, watchPollPeriod); err != nil {
			w.close()
			return exitIncomplete, err
		}
	}
}

// watch is one run of the command.
type watch struct {
	f       watchFlags
	deps    Dependencies
	store   playthrough.Store
	stdout  io.Writer
	stderr  io.Writer
	options playthrough.WatchOptions

	screenshots feedbackScreenshots

	// id is the recording followed; empty until one is found.
	id      string
	file    *os.File
	tail    playthrough.Tail
	watcher *playthrough.Watcher
	closed  bool
	printed bool
	// grewAt is when the recording last gave new bytes.
	grewAt time.Time

	beating  bool
	last     watchBeat
	nextBeat time.Time
	inFlight bool
	beats    chan watchBeat

	// newest and newestSizeBytes are the newest recording seen while no
	// game named one, and its length then.
	newest          string
	newestSizeBytes int64
	known           map[string]bool
}

// beat asks the game which recording it is writing, which also says that a
// game is there while a paused mission writes nothing. A watch that would
// print a request then tells the game that an agent is watching, unless it
// follows a recording named by its ID that the game is not writing.
func (w *watch) beat(ctx context.Context) watchBeat {
	bridge := w.deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	d := drive.Driver{Bridge: bridge, PID: uint32(*w.f.pid), Sleep: w.deps.Clock.Sleep, Now: w.deps.Clock.Now,
		Deadline: w.deps.Clock.Now().Add(watchBeatLimit)}
	status, err := d.Status(ctx)
	if err != nil {
		if errors.Is(err, gameproc.ErrSeveralGames) || errors.Is(err, errParallelPID) || errors.Is(err, errSelectedGameGone) {
			return watchBeat{targetErr: err}
		}
		return watchBeat{}
	}
	if !w.beating || (*w.f.id != "" && status.RecordingID != *w.f.id) {
		return watchBeat{answered: true, recordingID: status.RecordingID}
	}
	reply, err := drive.Send[protocol.ActionRequest, protocol.WatchAliveReply](ctx, d, status, protocol.WatchAlive,
		func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} }, protocol.WatchAlive)
	if err != nil {
		return watchBeat{answered: true, recordingID: status.RecordingID, err: err}
	}
	return watchBeat{answered: true, recordingID: reply.RecordingID}
}

// heartbeat sends a beat when one is due and takes the answer of one sent
// earlier. A beat runs beside the reading, which a slow game must not hold
// up.
func (w *watch) heartbeat(ctx context.Context) {
	select {
	case w.last = <-w.beats:
		w.inFlight = false
	default:
	}
	if now := w.deps.Clock.Now(); !w.inFlight && !now.Before(w.nextBeat) {
		w.inFlight, w.nextBeat = true, now.Add(watchBeatPeriod)
		go func() { w.beats <- w.beat(ctx) }()
	}
}

// poll finds the recording to follow if none is followed yet, reads what
// was added to it, and says why the watch is over, if it is.
func (w *watch) poll(ctx context.Context) (string, error) {
	if w.id == "" {
		id, err := w.find(ctx)
		if err != nil || id == "" {
			return "", err
		}
		w.id = id
	}
	// The game's word is taken before the read, so the read that follows
	// holds everything written to a recording the game has left.
	changed := w.last.answered && w.last.recordingID != w.id
	reason, err := w.read()
	if err == nil && reason == "" && changed {
		reason = watchRecordingChanged
	}
	return reason, err
}

func (w *watch) find(ctx context.Context) (string, error) {
	if w.last.answered {
		return w.last.recordingID, nil
	}
	pid := uint32(*w.f.pid)
	if selection := w.deps.selection; pid == 0 && selection != nil {
		processes, err := ownedGames(ctx, w.deps.Game)
		if err != nil || len(processes) > 1 || len(processes) == 0 && selection.native {
			return "", nil
		}
		if len(processes) == 1 {
			process, err := selection.choose(processes, 0)
			if err != nil {
				return "", nil
			}
			pid = process.PID
		}
	}
	entries, err := w.store.Entries()
	if err != nil || len(entries) == 0 {
		w.known = map[string]bool{}
		return "", err
	}
	if w.known == nil {
		w.known = map[string]bool{}
		for _, entry := range entries {
			w.known[entry.ID] = true
		}
	}
	var newest string
	for _, entry := range entries {
		if pid != 0 {
			header, _, err := w.store.Header(entry.ID)
			if err != nil || header.PID != int(pid) {
				continue
			}
		}
		newest = entry.ID
		break
	}
	if newest == "" {
		return "", nil
	}
	if !w.known[newest] {
		return newest, nil
	}
	// A directory listing can hold a stale length for a file being
	// written, so the length is read from the file.
	file, err := w.store.Open(newest)
	if err != nil {
		return "", nil
	}
	defer file.Close()
	sizeBytes, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return "", nil
	}
	if newest == w.newest && sizeBytes > w.newestSizeBytes {
		return newest, nil
	}
	w.newest, w.newestSizeBytes = newest, sizeBytes
	return "", nil
}

// read gives what the recording gained since the last read.
func (w *watch) read() (string, error) {
	if w.file == nil {
		file, err := w.store.Open(w.id)
		if errors.Is(err, fs.ErrNotExist) {
			if *w.f.id != "" {
				return "", fmt.Errorf("no playthrough %s in %s. List them with: aarma playthrough list", w.id, w.store.Dir)
			}
			// The game names a recording a moment before its file is there.
			return "", nil
		}
		if err != nil {
			return "", err
		}
		w.file, w.grewAt = file, w.deps.Clock.Now()
	}
	data, err := io.ReadAll(w.file)
	if err != nil {
		return "", err
	}
	if len(data) > 0 {
		w.grewAt = w.deps.Clock.Now()
	}
	records, err := w.tail.Feed(data)
	if err != nil {
		return "", fmt.Errorf("%s: %w", w.id, err)
	}
	if w.watcher == nil && w.tail.Started() {
		rec := w.tail.Recording()
		w.watcher = playthrough.NewWatcher(rec.Header, rec.Open, w.options)
		w.screenshots = feedbackScreenshots{deps: w.deps, explicit: *w.f.screenshotsDir, id: w.id}
		if err := w.print(watchStarted{"started", w.id, playthroughNote}); err != nil {
			return "", err
		}
	}
	for _, record := range records {
		for _, event := range w.watcher.Add(record) {
			if event.FileLine <= *w.f.afterLine {
				continue
			}
			w.screenshots.resolve(&event.TimelineEvent)
			if err := w.print(watchLine{event.FileLine, event}); err != nil {
				return "", err
			}
			w.printed = true
		}
		if record.Event.K == playthrough.KindClose && !record.UnknownKind {
			w.closed = true
		}
	}
	if w.closed {
		return watchMissionClosed, nil
	}
	return "", nil
}

func (w *watch) print(value any) error {
	text, err := json.Marshal(value)
	if err == nil {
		_, err = w.stdout.Write(append(text, '\n'))
	}
	if err != nil {
		return fmt.Errorf("could not write the result: %w", err)
	}
	return nil
}

func (w *watch) close() {
	if w.file != nil {
		w.file.Close()
	}
}

func (w *watch) end(reason string, err error) (int, error) {
	defer w.close()
	if err != nil {
		code := exitIncomplete
		if errors.Is(err, playthrough.ErrNotRecording) || errors.As(err, new(*playthrough.UnsupportedFormatError)) || strings.HasPrefix(err.Error(), "no playthrough ") {
			code = exitFailed
		}
		return code, err
	}
	ended := watchEnded{Watch: "ended", Reason: reason, ID: w.id, LastLine: w.tail.Lines()}
	// A mission that is still running has no ending to tell.
	if w.watcher != nil && reason != watchEvents && reason != watchWaitElapsed {
		ending := recordedEnding(w.watcher.Timeline().Ending)
		ended.Ending = &ending
	}
	if err := w.print(ended); err != nil {
		return exitIncomplete, err
	}
	return 0, nil
}
