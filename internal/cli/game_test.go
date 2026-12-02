package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/eden"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamesuite"
	snap "github.com/amterp/go-snap"
)

// TestGame runs launch, stop and close-window against a scripted machine.
// Each case's HOST section sets what the machine looks like; CALLS records
// everything the command asked it to change.
func TestGame(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true, Quoted: true}, {Name: "HOST", List: true}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "CALLS"}, {Name: "VERDICT"}, {Name: "EXIT", Int: true}},
		// The fake game's frames and every wait run on synctest's clock.
		Run: func(t *testing.T, c *snap.Case) { synctest.Test(t, func(t *testing.T) { runGameCase(t, c) }) },
	}
	snap.Run(t, "testdata/game", &suite)
}

// longTempDir is t.TempDir in its long form. Hosted Windows runners hand
// out the temp directory through an 8.3 short name, and the commands
// report paths they resolved, which a snapshot could then not match to
// the test's root.
func longTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func runGameCase(t *testing.T, c *snap.Case) {
	root := longTempDir(t)
	for _, dir := range []string{"tools/@aarma", "mods/@one", "mods/@two words é", "mods/@semi;colon", "missions/fixture.VR", "local", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"game/arma3_x64.exe", "elsewhere/arma3_x64.exe", "tools/aarma.exe", "missions/fixture.VR/mission.sqm", "missions/fixture.VR/init.sqf", "tools/missions/conformance.VR/mission.sqm"} {
		path := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	for _, variable := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(variable, filepath.Join(root, "tmp"))
	}

	bridge := bridgetest.NewGame()
	bridge.Record(filepath.Join(root, "local", "aarma", "playthroughs"), time.Now)
	defer bridge.StopRecording()
	host := &fakeHost{bridge: bridge, root: root, now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), session: game.Session{ID: 1, LoggedOn: true, UserSID: "S-1-5-21-1000", SteamRunning: true}, closeCode: game.ClosePosted, exitsWhenAsked: true}
	for _, line := range c.List("HOST") {
		host.script(t, strings.Fields(line))
	}
	if host.appears != nil {
		gameDir := "game"
		if args := c.List("ARGS"); slices.Contains(args, "--game-dir") {
			gameDir = args[slices.Index(args, "--game-dir")+1]
		}
		host.appears.Image = filepath.Join(root, gameDir, game.ExecutableName)
	}
	bridge.Evaluate = host.evaluate
	host.modelMission()
	framesCtx, stopFrames := context.WithCancel(t.Context())
	framesDone := make(chan struct{})
	go func() {
		defer close(framesDone)
		for frame := 1; framesCtx.Err() == nil; frame++ {
			// As the real game does while it opens a mission.
			if host.reentersEditor && (frame == 500 || frame == 1500) {
				bridge.Enter(protocol.Eden)
			}
			bridge.Frame()
			bridge.Clock.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}()
	defer func() { stopFrames(); <-framesDone }()

	deps := cli.Dependencies{
		Game:   host,
		Bridge: bridge.Client(),
		Clock: game.Clock{
			Sleep: func(ctx context.Context, d time.Duration) error {
				host.now = host.now.Add(d)
				time.Sleep(d)
				return ctx.Err()
			},
			Now: func() time.Time { return host.now },
		},
		Env:   func(string) string { return "" },
		NewID: func() string { host.ids++; return "id" + strconv.Itoa(host.ids) },
		// The game holds every mission file it has read.
		Files: cli.FileSystem{WriteLocked: func(string) (bool, error) { return true, nil }},
	}
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), c.List("ARGS"), &stdout, &stderr, deps)
	// Snapshots hold one spelling of a path for every system: below the
	// test's directory the separator is "/", and a drive's root is "/".
	// A message that quotes a path doubles its backslashes.
	clean := func(s string) string {
		for _, separator := range []string{`\\`, `\`} {
			spelled := strings.ReplaceAll(root, `\`, separator)
			below := regexp.MustCompile(regexp.QuoteMeta(spelled) + `[^\s"';,]*`)
			s = below.ReplaceAllStringFunc(s, func(path string) string {
				return "<ROOT>" + strings.ReplaceAll(strings.TrimPrefix(path, spelled), separator, "/")
			})
		}
		if volume := filepath.VolumeName(root); volume != "" {
			s = strings.ReplaceAll(s, strconv.Quote(volume+`\`), `"/"`)
		}
		return scratchName.ReplaceAllString(s, "aarma-suite-N")
	}
	if left, _ := filepath.Glob(filepath.Join(root, "local", "aarma", "profile", "Users", "*", "missions", "*")); len(left) != 0 && code == 0 {
		t.Errorf("the run left links in the profile's missions folder: %v", left)
	}
	c.Out("STDOUT", clean(stdout.String()))
	c.Out("STDERR", clean(stderr.String()))
	c.Out("CALLS", clean(host.calls.String()))
	c.Out("VERDICT", clean(verdictSummary(t, filepath.Join(root, "game-suite-verdict.json"))))
	c.OutInt("EXIT", code)
}

var scratchName = regexp.MustCompile(`aarma-suite-\d+`)

// verdictSummary reads the verdict file a game-suite run wrote and keeps what
// a reader would act on; the per-case detail of passing cases is left out.
func verdictSummary(t *testing.T, path string) string {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var report gamesuite.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatalf("the verdict file is not valid JSON: %v", err)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "verdict: %s\n", report.Verdict)
	if report.Reason != "" {
		fmt.Fprintf(&out, "reason: %s\n", report.Reason)
	}
	if report.GameVersion != "" {
		fmt.Fprintf(&out, "game: %s\n", report.GameVersion)
	}
	fmt.Fprintf(&out, "cases: %d, pass %d, fail %d, not_run %d, not_applicable %d\n",
		len(report.Cases), report.Counts[gamesuite.Pass],
		report.Counts[gamesuite.Fail], report.Counts[gamesuite.NotRun], report.Counts[gamesuite.NotApplicable])
	for _, result := range report.Cases {
		if result.Kind == "wire" && result.Result != gamesuite.Pass && result.Result != gamesuite.NotRun {
			fmt.Fprintf(&out, "%s: %s: %s\n", result.Result, result.Name, result.Detail)
		}
	}
	if report.Lap != nil {
		fmt.Fprintf(&out, "lap: %s %s\n", report.Lap.Result, report.Lap.Detail)
		for _, step := range report.Lap.Steps {
			fmt.Fprintf(&out, "  %s %s: %s\n", step.Lap, step.Name, step.Result)
		}
	}
	return out.String()
}

type fakeHost struct {
	bridge      *bridgetest.Game
	scenes      []bridgetest.Scene
	wrongNumber bool
	// released is whether the scenario steps have let the walker go.
	released bool
	// Once the suite's verdict is on disk, another process takes its PID.
	pidReused bool
	// taskPID is the process the scheduler reports for a task's action,
	// when it is not the game that appears.
	taskPID        *uint32
	reentersEditor bool
	root           string
	ids            int
	initMarker     string
	now            time.Time
	calls          strings.Builder
	session        game.Session

	sessionErr, lockErr, registerErr, deleteErr, openErr error
	noRegistry                                           bool
	games                                                []game.Process
	appears                                              *game.Process
	appearsAfter, gamesCalls                             int
	taskRan                                              bool
	actionCode                                           *uint32
	closeCode                                            int
	closeUnfinished                                      bool
	exitsWhenAsked                                       bool
}

func (h *fakeHost) script(t *testing.T, words []string) {
	t.Helper()
	number := func(i int) uint32 {
		n, err := strconv.Atoi(words[i])
		if err != nil {
			t.Fatalf("HOST line %q: %v", strings.Join(words, " "), err)
		}
		return uint32(n)
	}
	if words[0] == "resolution" {
		h.bridge.Resolution = words[1]
		return
	}
	switch strings.Join(words[:2], " ") {
	case "desktop nobody":
		h.session = game.Session{ID: 1}
	case "desktop other-user":
		h.session.UserSID = "S-1-5-21-2000"
	case "desktop unknown":
		h.sessionErr = errors.New("access is denied")
	case "desktop no-steam":
		h.session.SteamRunning = false
	case "registry empty":
		h.noRegistry = true
	case "lock busy":
		h.lockErr = errors.New("timed out waiting for it")
	case "game running", "game elsewhere", "game other-user":
		process := game.Process{PID: number(2), Session: number(3), CreatedTicks: 100 + uint64(number(2)),
			Image: filepath.Join(h.root, "game", game.ExecutableName), OwnerSID: "S-1-5-21-1000"}
		switch words[1] {
		case "elsewhere":
			process.Image = filepath.Join(h.root, "elsewhere", game.ExecutableName)
		case "other-user":
			process.OwnerSID = "S-1-5-21-2000"
		}
		h.games = append(h.games, process)
	case "game appears":
		h.appears = &game.Process{PID: number(2), Session: number(3), CreatedTicks: 900, OwnerSID: "S-1-5-21-1000"}
		h.appearsAfter = int(number(4))
	case "task exists":
		h.registerErr = game.ErrTaskExists
	case "task refused":
		h.registerErr = errors.New("access is denied")
	case "task undeletable":
		h.deleteErr = errors.New("access is denied")
	case "task pid":
		pid := number(2)
		h.taskPID = &pid
	case "task exit-code":
		code := number(2)
		h.actionCode = &code
	case "close result":
		h.closeCode = int(number(2))
	case "close unfinished":
		h.closeUnfinished = true
	case "game ignores-close":
		h.exitsWhenAsked = false
	case "game replaced":
		h.openErr = game.ErrNotSameProcess
	case "bridge silent":
		h.bridge.Enter(protocol.Mode("loading"))
	case "bridge reenters-editor":
		h.reentersEditor = true
	case "game pid-reused":
		h.pidReused = true
	case "bridge wrong-number":
		h.wrongNumber = true
	default:
		t.Fatalf("unknown HOST line %q", strings.Join(words, " "))
	}
}

// modelMission makes the fake game treat a mission folder as the game was
// measured to: Eden reads the unit's name from the mission file when it
// opens one and writes it on save, and a preview runs the init script of
// the folder Eden has open with the entities Eden holds.
func (h *fakeHost) modelMission() {
	eden := &h.bridge.Eden
	profile := filepath.Join(h.root, "local", "aarma", "profile")
	eden.MissionsDir = filepath.Join(profile, "Users", eden.ProfileName, "missions")
	report := filepath.Join(profile, "arma3_fake.rpt")
	if err := os.MkdirAll(filepath.Dir(eden.MissionsDir), 0o700); err != nil {
		panic(err)
	}
	if err := os.WriteFile(report, nil, 0o600); err != nil {
		panic(err)
	}
	// The stand-in mission file names a scene the host keeps, since a
	// copy of the file must open as the same scene.
	eden.OnSave = func() {
		// A save with nothing edited writes the bytes the last one did.
		if scene := eden.Scene(); len(h.scenes) == 0 || !reflect.DeepEqual(scene, h.scenes[len(h.scenes)-1]) {
			h.scenes = append(h.scenes, scene)
		}
		_ = os.WriteFile(filepath.Join(eden.MissionDir, "mission.sqm"), []byte("scene="+strconv.Itoa(len(h.scenes)-1)), 0o600)
	}
	eden.OnOpen = func(missionDir string) {
		if body, err := os.ReadFile(filepath.Join(missionDir, "mission.sqm")); err == nil {
			if number, saved := strings.CutPrefix(string(body), "scene="); saved {
				if index, err := strconv.Atoi(number); err == nil && index < len(h.scenes) {
					eden.SetScene(h.scenes[index])
				}
			}
		}
	}
	eden.OnPreview = func() {
		h.initMarker = ""
		body, _ := os.ReadFile(filepath.Join(eden.MissionDir, "init.sqf"))
		if found := initMarker.FindSubmatch(body); found != nil {
			h.initMarker = string(found[1])
			log, err := os.OpenFile(report, os.O_APPEND|os.O_WRONLY, 0o600)
			if err == nil {
				fmt.Fprintf(log, "12:00:00 \"aarma fixture init: %s\"\n", h.initMarker)
				_ = log.Close()
			}
		}
	}
	eden.OnScreenshot = func(fileName string) bool {
		path := filepath.Join(profile, "Users", eden.ProfileName, "Screenshots", filepath.FromSlash(strings.ReplaceAll(fileName, `\`, "/")))
		return os.MkdirAll(filepath.Dir(path), 0o700) == nil && os.WriteFile(path, []byte(fixedPNG), 0o600) == nil
	}
}

var initMarker = regexp.MustCompile(`"aarma_fixture_init", "(\w+)"`)
var lapCondition = regexp.MustCompile(`isEqualTo "(\w+)"`)

// evaluate answers as the engine does.
func (h *fakeHost) evaluate(script string) bridgetest.Result {
	value := func(sqfType, text string) bridgetest.Result { return bridgetest.Result{Type: sqfType, Value: &text} }
	unitName := h.bridge.Eden.Entities[bridgetest.FixtureEntityID]["name"].Text
	switch {
	case strings.Contains(script, `do3DENAction "MissionSave"`):
		h.bridge.SaveFromEditor()
		return value("BOOL", "true")
	case strings.Contains(script, "aarma_go = true"):
		h.released = true
		return value("BOOL", "true")
	case strings.Contains(script, "aarma_car"):
		mode, _ := h.bridge.State()
		seated := false
		for id, held := range h.bridge.Eden.Entities {
			if held["name"].Text == "aarma_car" {
				seated = len(h.bridge.Eden.Crew(id)) == 1
			}
		}
		riderInit := ""
		for _, held := range h.bridge.Eden.Entities {
			if held["name"].Text == "aarma_rider" {
				riderInit = held["init"].Text
			}
		}
		return value("BOOL", strconv.FormatBool(mode == protocol.Preview && seated && riderInit == "this moveInCargo aarma_car;"))
	case strings.Contains(script, "overcast"):
		mode, _ := h.bridge.State()
		holds := func(attribute string, want any) bool {
			held, _ := h.bridge.Eden.MissionAttribute(eden.Intel, attribute)
			return fmt.Sprint(held.Display()) == fmt.Sprint(want)
		}
		fog, _ := h.bridge.Eden.MissionAttribute(eden.Intel, eden.IntelFog)
		return value("BOOL", strconv.FormatBool(mode == protocol.Preview && holds(eden.IntelDate, []int{2031, 3, 9}) && holds(eden.IntelTimeH, 5.5) &&
			holds(eden.IntelOvercast, 0.75) && len(fog.Items) == 3 && fmt.Sprint(fog.Items[0].Display()) == "0.25" &&
			holds(eden.IntelRainForced, true) && holds(eden.IntelRain, 0.5)))
	case strings.Contains(script, "switchableUnits"):
		mode, _ := h.bridge.State()
		holds := func(unitName, attribute string) bool {
			for id, held := range h.bridge.Eden.Entities {
				if held["name"].Text == unitName {
					return h.bridge.Eden.Entities[id][attribute].Bool
				}
			}
			return false
		}
		init := ""
		for _, held := range h.bridge.Eden.Entities {
			if held["name"].Text == "aarma_bystander" {
				init = held["init"].Text
			}
		}
		return value("BOOL", strconv.FormatBool(mode == protocol.Preview && holds("aarma_bystander", eden.Player) && holds("aarma_owner", eden.Playable) &&
			!holds("aarma_walker", eden.Playable) && init == "aarma_init_ran = this;"))
	case strings.Contains(script, "aarma_walker"):
		mode, _ := h.bridge.State()
		wantsReleased := strings.Contains(script, `!isNil "aarma_go_fired"`)
		return value("BOOL", strconv.FormatBool(mode == protocol.Preview && h.scenarioIsSetUp() && h.released == wantsReleased))
	case strings.Contains(script, "aarma_trigger_"):
		mode, _ := h.bridge.State()
		held := mode == protocol.Preview
		for _, must := range triggerMustFire.FindAllStringSubmatch(script, -1) {
			held = held && h.triggerFires(must[1])
		}
		for _, mustNot := range triggerMustNotFire.FindAllStringSubmatch(script, -1) {
			held = held && !h.triggerFires(mustNot[1])
		}
		return value("BOOL", strconv.FormatBool(held))
	case strings.Contains(script, "aarma_fixture_init"):
		wanted := lapCondition.FindStringSubmatch(script)
		mode, _ := h.bridge.State()
		return value("BOOL", strconv.FormatBool(wanted != nil && mode == protocol.Preview && h.initMarker == wanted[1] && unitName == wanted[1] &&
			h.placedUnitIsOnRoute(script, "placed_"+wanted[1])))
	// The suite's scenario test: the fixture's player is alive and stays so.
	case strings.TrimSpace(script) == "alive player && isPlayer player" || strings.TrimSpace(script) == "!alive player":
		mode, _ := h.bridge.State()
		inPreview := mode == protocol.Preview
		return value("BOOL", strconv.FormatBool(inPreview == !strings.HasPrefix(strings.TrimSpace(script), "!")))
	case strings.Contains(script, `get3DENAttribute "name"`):
		return value("ARRAY", "["+strconv.Quote(unitName)+"]")
	case strings.Contains(script, "productVersion"):
		return value("STRING", `"Arma 3 fake"`)
	case script == "1234567" && h.wrongNumber:
		return value("SCALAR", "1.23457e+06")
	}
	return bridgetest.EngineAnswer(script)
}

// scenarioIsSetUp says whether the fake's mission would behave as the
// scenario steps require: the first waypoint of the walker's two is tied to
// a trigger that waits for the variable the steps set, and a trigger around
// another soldier fires for its owner alone, who stands outside it.
func (h *fakeHost) scenarioIsSetUp() bool {
	editor := h.bridge.Eden
	number := func(value protocol.Value) float64 {
		parsed, _ := strconv.ParseFloat(value.Text, 64)
		return parsed
	}
	rows := editor.Rows()
	named := func(name string) (protocol.EdenEntity, bool) {
		index := slices.IndexFunc(rows, func(row protocol.EdenEntity) bool { return row.Name == name })
		if index < 0 {
			return protocol.EdenEntity{}, false
		}
		return rows[index], true
	}
	walker, hasWalker := named("aarma_walker")
	owner, hasOwner := named("aarma_owner")
	var route []protocol.EdenEntity
	for _, row := range rows {
		if row.Kind == "waypoint" && row.GroupID == walker.GroupID {
			route = append(route, row)
		}
	}
	slices.SortFunc(route, func(a, b protocol.EdenEntity) int { return a.Index - b.Index })
	waits, owned := false, false
	for _, trigger := range rows {
		held := editor.Entities[trigger.EntityID]
		if trigger.Kind != "trigger" {
			continue
		}
		if held[eden.TriggerOnActivation].Text == "aarma_go_fired = true;" && strings.Contains(held[eden.TriggerCondition].Text, `"aarma_go"`) {
			waits = len(route) == 2 && editor.Linked("WaypointActivation", route[0].EntityID, trigger.EntityID)
		}
		size := held[eden.TriggerSize]
		if held[eden.TriggerOnActivation].Text == "aarma_owner_fired = true;" && held[eden.TriggerCondition].Text == "this" &&
			held[eden.TriggerActivation].Text == "NONE" && held[eden.TriggerOwnerActivation].Text == "VEHICLE" && len(size.Items) == 3 {
			inside := func(unit protocol.EdenEntity) bool {
				east := (number(unit.PositionATLM.Items[0]) - number(trigger.PositionATLM.Items[0])) / number(size.Items[0])
				north := (number(unit.PositionATLM.Items[1]) - number(trigger.PositionATLM.Items[1])) / number(size.Items[1])
				return east*east+north*north <= 1
			}
			bystander := slices.ContainsFunc(rows, func(row protocol.EdenEntity) bool {
				return row.ClassName == "B_Soldier_F" && row.EntityID != owner.EntityID && inside(row)
			})
			owned = editor.Linked("TriggerOwner", owner.EntityID, trigger.EntityID) && bystander && !inside(owner)
		}
	}
	return hasWalker && hasOwner && waits && owned
}

var triggerMustFire = regexp.MustCompile(`!isNil "(\w+)"`)
var triggerMustNotFire = regexp.MustCompile(`\{ isNil "(\w+)" \}`)

// triggerFires says whether a preview of the fake's mission would set
// variable: some trigger sets it on activation, has the condition `this`,
// is activated by the presence of the west side, and has a soldier inside
// its unrotated ellipse. Every soldier in the fake is west.
func (h *fakeHost) triggerFires(variable string) bool {
	number := func(value protocol.Value) float64 {
		parsed, _ := strconv.ParseFloat(value.Text, 64)
		return parsed
	}
	rows := h.bridge.Eden.Rows()
	for _, trigger := range rows {
		held := h.bridge.Eden.Entities[trigger.EntityID]
		size := held[eden.TriggerSize]
		if trigger.Kind != "trigger" || held[eden.TriggerOnActivation].Text != variable+" = true;" || held[eden.TriggerCondition].Text != "this" ||
			held[eden.TriggerActivation].Text != "WEST" || number(held[eden.TriggerPresence]) != 0 || len(size.Items) != 3 {
			continue
		}
		for _, unit := range rows {
			if unit.ClassName != "B_Soldier_F" || number(size.Items[0]) <= 0 || number(size.Items[1]) <= 0 {
				continue
			}
			east := (number(unit.PositionATLM.Items[0]) - number(trigger.PositionATLM.Items[0])) / number(size.Items[0])
			north := (number(unit.PositionATLM.Items[1]) - number(trigger.PositionATLM.Items[1])) / number(size.Items[1])
			if east*east+north*north <= 1 {
				return true
			}
		}
	}
	return false
}

var lapWaypoint = regexp.MustCompile(`distance2D \[(\d+),(\d+)\]`)

// placedUnitIsOnRoute answers the part of the lap's condition about the
// unit the lap placed: it is in the fixture unit's group, and that group
// has a waypoint where the condition looks for one.
func (h *fakeHost) placedUnitIsOnRoute(condition, placedName string) bool {
	at := lapWaypoint.FindStringSubmatch(condition)
	if at == nil {
		return false
	}
	rows := h.bridge.Eden.Rows()
	fixtureGroup, placedGroup, onRoute := -1, -2, false
	for _, row := range rows {
		if row.EntityID == bridgetest.FixtureEntityID {
			fixtureGroup = row.GroupID
		}
		if row.Name == placedName {
			placedGroup = row.GroupID
		}
	}
	for _, row := range rows {
		if row.Kind == "waypoint" && row.GroupID == fixtureGroup && row.PositionATLM.Kind == "a" &&
			strings.Contains(condition, `waypointType _x == "MOVE"`) && row.ClassName == "Move" &&
			wholeMeters(row.PositionATLM.Items[0]) == at[1] && wholeMeters(row.PositionATLM.Items[1]) == at[2] {
			onRoute = true
		}
	}
	return fixtureGroup == placedGroup && onRoute
}

// wholeMeters is a coordinate as the condition writes it, or "" when the
// coordinate is not a whole number of meters.
func wholeMeters(axis protocol.Value) string {
	whole, fraction, _ := strings.Cut(axis.Text, ".")
	if strings.Trim(fraction, "0") != "" {
		return ""
	}
	return whole
}

func (h *fakeHost) Lock(context.Context) (func(), error) {
	return func() {}, h.lockErr
}

func (h *fakeHost) UserSID() (string, error) { return "S-1-5-21-1000", nil }

func (h *fakeHost) DesktopSession(context.Context) (game.Session, error) {
	return h.session, h.sessionErr
}

func (h *fakeHost) Processes(context.Context) ([]game.Process, error) {
	found := append([]game.Process(nil), h.games...)
	if h.taskRan && h.appears != nil {
		h.gamesCalls++
		if h.gamesCalls > h.appearsAfter {
			appeared := *h.appears
			if h.pidReused {
				if _, err := os.Stat(filepath.Join(h.root, "game-suite-verdict.json")); err == nil {
					appeared.CreatedTicks++
				}
			}
			found = append(found, appeared)
		}
	}
	return found, nil
}

func (h *fakeHost) Open(process game.Process) (game.Handle, error) {
	if h.openErr != nil {
		return nil, h.openErr
	}
	return &fakeHandle{host: h, process: process}, nil
}

func (h *fakeHost) RunTask(_ context.Context, name, definition string, session uint32) (game.TaskRun, error) {
	if h.registerErr != nil {
		fmt.Fprintf(&h.calls, "register task %s: refused\n", name)
		return nil, h.registerErr
	}
	var task struct {
		Principal struct {
			UserID    string `xml:"UserId"`
			LogonType string
			RunLevel  string
		} `xml:"Principals>Principal"`
		Triggers *struct{}
		Actions  []struct {
			Command, Arguments, WorkingDirectory string
		} `xml:"Actions>Exec"`
	}
	if err := xml.Unmarshal([]byte(strings.Replace(definition, `encoding="UTF-16"`, "", 1)), &task); err != nil {
		return nil, fmt.Errorf("the task definition is not valid XML: %w", err)
	}
	fmt.Fprintf(&h.calls, "register and run task %s in session %d: user %s, %s, %s, triggers %v, actions %d\n",
		name, session, task.Principal.UserID, task.Principal.LogonType, task.Principal.RunLevel, task.Triggers != nil, len(task.Actions))
	for _, action := range task.Actions {
		fmt.Fprintf(&h.calls, "  command: %s\n  arguments: %s\n  directory: %s\n", action.Command, action.Arguments, action.WorkingDirectory)
	}
	// The game opens the mission its command line names.
	if arguments := strings.Split(task.Actions[0].Arguments, `"`); strings.HasPrefix(name, "aarma-launch-") && len(arguments) > 2 {
		if mission := arguments[len(arguments)-2]; filepath.Base(mission) == "mission.sqm" {
			h.bridge.Eden.MissionDir = filepath.Dir(mission)
		}
	}
	h.taskRan = true
	return &fakeTask{host: h, name: name, closes: strings.HasPrefix(name, "aarma-close-")}, nil
}

func (h *fakeHost) GameDir() (string, error) {
	if h.noRegistry {
		return "", errors.New("no registry value")
	}
	return filepath.Join(h.root, "game"), nil
}

func (h *fakeHost) Executable() (string, error) {
	return filepath.Join(h.root, "tools", "aarma.exe"), nil
}
func (h *fakeHost) LocalAppData() (string, error) { return filepath.Join(h.root, "local"), nil }
func (h *fakeHost) Documents() (string, error)    { return filepath.Join(h.root, "documents"), nil }

func (h *fakeHost) CloseMainWindow(process game.Process) int {
	fmt.Fprintf(&h.calls, "close main window of pid %d created %d image %s\n", process.PID, process.CreatedTicks, process.Image)
	return h.closeCode
}

type fakeTask struct {
	host   *fakeHost
	name   string
	closes bool
}

func (task *fakeTask) ActionPID() uint32 {
	switch {
	case task.host.taskPID != nil:
		return *task.host.taskPID
	case task.host.appears != nil:
		return task.host.appears.PID
	}
	return 4242
}

func (task *fakeTask) ExitCode(context.Context, time.Duration) (uint32, bool, error) {
	if task.closes {
		return uint32(task.host.closeCode), !task.host.closeUnfinished, nil
	}
	if task.host.actionCode != nil {
		return *task.host.actionCode, true, nil
	}
	return 0, false, nil
}

func (task *fakeTask) Delete() error {
	if task.host.deleteErr != nil {
		fmt.Fprintf(&task.host.calls, "delete task %s: refused\n", task.name)
		return task.host.deleteErr
	}
	fmt.Fprintf(&task.host.calls, "delete task %s\n", task.name)
	return nil
}

type fakeHandle struct {
	host    *fakeHost
	process game.Process
	ended   bool
}

func (handle *fakeHandle) Wait(_ context.Context, limit time.Duration) (bool, error) {
	if handle.ended || (handle.host.exitsWhenAsked && handle.host.taskRan && handle.host.closeCode == game.ClosePosted) {
		handle.host.now = handle.host.now.Add(2500 * time.Millisecond)
		return true, nil
	}
	handle.host.now = handle.host.now.Add(limit)
	return false, nil
}

func (handle *fakeHandle) End() error {
	fmt.Fprintf(&handle.host.calls, "end process %d\n", handle.process.PID)
	handle.ended = true
	return nil
}

func (handle *fakeHandle) Close() {}
