package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gameproc"
	snap "github.com/amterp/go-snap"
)

// TestOperations runs the commands that act through the bridge's typed
// operations against the fake game. A case's SCENE lines set the game up
// and say what happens beside the command; each RUN is one command.
func TestOperations(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "SCENE", List: true}},
		Actions: []snap.Action{{Name: "RUN", Args: -1}},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true},
			{Name: "EXIT", PerStep: true, Int: true}, {Name: "GAME"},
		},
		Run: func(t *testing.T, c *snap.Case) {
			synctest.Test(t, func(t *testing.T) { runOperationsCase(t, c) })
		},
	}
	snap.Run(t, "testdata/operations", &suite)
}

var elapsed = regexp.MustCompile(`"elapsed_ms":\d+`)

// inventedEditorAttributes gives the fake game invented editor attributes
// for objects and for one module class: one named by its data entry, one by
// its property entry, one the fake's entities do not hold, and a category
// with no attributes.
func inventedEditorAttributes(root *bridgetest.ConfigClass) {
	categories := root.Class("Cfg3DEN", "").Class("Object", "").Class("AttributeCategories", "")
	identity := categories.Class("Zed_Identity", "").Class("Attributes", "")
	identity.Class("Zed_Name", "").Text("data", "name").Text("property", "Zed_NameProperty")
	identity.Class("Zed_Init", "").Text("property", "init")
	identity.Class("Zed_Skill", "").Text("data", "skill")
	categories.Class("Zed_State", "").Class("Attributes", "").Class("Zed_Fuel", "").Text("data", "fuel")
	categories.Class("Zed_Empty", "")
	logic := root.Class("Cfg3DEN", "").Class("Logic", "").Class("AttributeCategories", "")
	logic.Class("Zed_Identity", "").Class("Attributes", "").Class("Zed_Name", "").Text("data", "name")
	vehicles := root.Class("CfgVehicles", "")
	vehicles.Class("Logic", "").Number("scope", 1).Number("side", 7)
	module := vehicles.Class("Zed_Module", "Logic").Number("scope", 2)
	module.Class("Attributes", "").Class("Zed_Radius", "").Text("property", "#zedRadius")
	module.Class("Arguments", "").Class("Zed_Mode", "").Text("displayName", "Mode")
}

// inventedModules gives the fake game invented editor modules: one with
// Eden attributes and older arguments, one that inherits all of it, one
// whose description is a list, one whose description is longer than a dump
// keeps, and two classes that are no public module.
func inventedModules(root *bridgetest.ConfigClass) {
	var vehicles *bridgetest.ConfigClass
	for _, entry := range root.Entries {
		if entry.Name == "CfgVehicles" {
			vehicles = entry.Class
		}
	}
	if vehicles == nil {
		vehicles = root.Class("CfgVehicles", "")
		vehicles.Class("All", "").Number("scope", 0)
		vehicles.Class("Logic", "All").Number("scope", 1).Number("side", 7)
	}
	vehicles.Class("Module_F", "Logic").Number("scope", 1)
	vehicles.Class("Zed_Range_Base", "Module_F").Number("scope", 1).Text("displayName", "Range base")
	vehicles.Class("Zed_Lamp", "Logic").Number("scope", 2).Text("displayName", "Lamp logic")
	rangeModule := vehicles.Class("Zed_Range_Module", "Zed_Range_Base").Number("scope", 2).Text("displayName", "Range Officer").
		Text("category", "ZedRange").Text("function", "ZED_fnc_moduleRange")
	rangeModule.Class("ModuleDescription", "").Text("description", "Runs a firing range. Units synchronized with it shoot at its targets.").
		Array("sync", protocol.Value{Kind: "s", Text: "AnyPerson"}).Number("position", 1).Number("direction", 0)
	attributes := rangeModule.Class("Attributes", "")
	attributes.Class("Zed_Header", "").Text("control", "SubCategoryNoHeader2").Text("description", "A heading, not a setting.")
	attributes.Class("ModuleDescription", "").Text("property", "ModuleInfo").Text("control", "ModuleInfo")
	lanes := attributes.Class("Zed_Lanes", "").Text("property", "Zed_Range_Module_Lanes").Text("displayName", "Lanes").
		Text("tooltip", "How many lanes are open.").Text("control", "Combo").Text("typeName", "NUMBER").Text("defaultValue", "2").
		Text("expression", "_this setVariable ['%s',_value,true];")
	values := lanes.Class("Values", "")
	values.Class("One", "").Text("name", "One lane").Number("value", 1)
	values.Class("Two", "").Text("name", "Two lanes").Number("value", 2).Number("default", 1)
	attributes.Class("Zed_Score", "").Text("property", "#zedScore").Text("displayName", "Score code").Text("control", "EditCodeMulti5").
		Text("expression", "_this setVariable ['#zedScore',compile _value];")
	arguments := rangeModule.Class("Arguments", "")
	target := arguments.Class("Zed_Target", "").Text("displayName", "Target").Text("description", "What the targets are made of.").
		Text("typeName", "STRING").Text("defaultValue", "steel")
	choices := target.Class("values", "")
	choices.Class("Steel", "").Text("name", "Steel plates").Text("value", "steel").Number("default", 1)
	choices.Class("Paper", "").Text("name", "Paper").Text("value", "paper")
	vehicles.Class("Zed_Range_Module_Night", "Zed_Range_Module").Number("scope", 2).Text("displayName", "Range Officer (night)").
		Text("category", "ZedRange")
	vehicles.Class("Zed_Siren_Module", "Module_F").Number("scope", 2).Text("displayName", "Siren").Text("dlc", "Zed").
		Class("ModuleDescription", "").Array("description", protocol.Value{Kind: "s", Text: "Sounds a siren."},
		protocol.Value{Kind: "s", Text: "Synchronize it with a trigger."})
	vehicles.Class("Zed_Archive_Module", "Module_F").Number("scope", 2).Text("displayName", "Archive").
		Class("ModuleDescription", "").Text("description", "Keeps a record. "+strings.Repeat("Every entry is kept in order. ", 10))
	root.Class("CfgFactionClasses", "").Class("ZedRange", "").Text("displayName", "Ranges")
}

// inventedCatalog gives the fake game a small modset of invented classes:
// enough of each kind to tell the kinds, scopes and name tables apart.
func inventedCatalog(root *bridgetest.ConfigClass) {
	vehicles := root.Class("CfgVehicles", "")
	vehicles.Class("All", "").Number("scope", 0)
	vehicles.Class("Logic", "All").Number("scope", 1).Number("side", 7)
	vehicles.Class("Animal", "All").Number("scope", 1)
	vehicles.Class("Zed_Rifleman", "All").Number("scope", 2).Number("side", 1).Text("displayName", "Rifleman").
		Text("faction", "ZED_Blue").Text("editorSubcategory", "ZedSub_Men")
	vehicles.Class("Zed_Rifleman_Base", "All").Number("scope", 1).Number("side", 1).Text("displayName", "Rifleman (base)").Text("faction", "ZED_Blue")
	vehicles.Class("Zed_Gunner", "Zed_Rifleman").Number("scope", 2).Number("side", 0).Text("displayName", "Gunner").
		Text("faction", "ZED_Red").Text("vehicleClass", "ZedMen")
	vehicles.Class("Zed_Crate", "All").Number("scope", 2).Number("side", 3).Text("displayName", "Rifle crate").Text("editorCategory", "ZedCat_Supplies")
	vehicles.Class("Zed_Module", "Logic").Number("scope", 2).Number("side", 7).Text("displayName", "Rifle range module")
	vehicles.Class("Zed_Goat", "Animal").Number("scope", 2).Text("displayName", "Goat")
	triggers := root.Class("CfgNonAIVehicles", "")
	triggers.Class("EmptyDetector", "").Number("scope", 2).Text("displayName", "Trigger")
	triggers.Class("Zed_Bird", "").Number("scope", 2)
	markers := root.Class("CfgMarkers", "")
	markers.Class("zed_dot", "").Number("scope", 1).Text("name", "Dot").Text("markerClass", "ZedDraw")
	markers.Class("zed_hidden", "").Number("scope", 0).Text("name", "Hidden")
	root.Class("CfgWaypoints", "").Class("Default", "").Class("ZedSweep", "").Text("displayName", "Sweep").Text("type", "ZSWEEP")
	root.Class("CfgFactionClasses", "").Class("ZED_Blue", "").Text("displayName", "Blue Company")
	root.Class("CfgEditorCategories", "").Class("ZedCat_Supplies", "").Text("displayName", "Supplies")
	root.Class("CfgEditorSubcategories", "").Class("ZedSub_Men", "").Text("displayName", "Infantry")
	root.Class("CfgVehicleClasses", "").Class("ZedMen", "").Text("displayName", "Men")
	root.Class("CfgMarkerClasses", "").Class("ZedDraw", "").Text("displayName", "Drawing")
	places := root.Class("CfgWorlds", "").Class("VR", "").Class("Names", "")
	at := func(east, north float32) []protocol.Value {
		return []protocol.Value{protocol.Number(east), protocol.Number(north)}
	}
	places.Class("Zed_Harbor", "").Text("name", "Zed Harbor").Array("position", at(1000, 2000)...).Text("type", "NameVillage").
		Number("radiusA", 150).Number("radiusB", 100).Number("angle", 30)
	places.Class("Zed_Peak", "").Text("name", "Peak 301").Array("position", at(1300, 2400)...).Text("type", "Hill").
		Number("radiusA", 50).Number("radiusB", 50)
	places.Class("Zed_Nowhere", "").Text("name", "No position").Text("type", "NameLocal")
	for _, entry := range root.Entries {
		if entry.Name == "CfgPatches" {
			entry.Class.Class("Zed_Units", "")
		}
	}
}

func runOperationsCase(t *testing.T, c *snap.Case) {
	root := t.TempDir()
	missionDir := filepath.Join(root, "mission.vr")
	missionFile := filepath.Join(missionDir, "mission.sqm")
	profileDir := filepath.Join(root, "profile")
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	write := func(path, body string, modified time.Time) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	write(missionFile, "version=1;\n", old)

	fake := bridgetest.NewGame()
	fake.Eden.MissionDir = missionDir
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	evaluations := 0
	readyAfter := 1
	fake.Evaluate = func(script string) bridgetest.Result {
		value := func(sqfType, text string) bridgetest.Result { return bridgetest.Result{Type: sqfType, Value: &text} }
		evaluations++
		switch script {
		case "ready":
			if evaluations >= readyAfter {
				return value("BOOL", "true")
			}
			return value("BOOL", "false")
		case "boom":
			return bridgetest.Result{Aborted: true, Errors: []protocol.ScriptError{{Message: "Generic error in expression", Line: "1", PositionBytes: "2"}}}
		case "five":
			return value("SCALAR", "5")
		case "maybe":
			return value("BOOL", "maybe")
		case "lost":
			return bridgetest.Result{LoseReply: true}
		}
		return bridgetest.EngineAnswer(script)
	}
	const png = fixedPNG
	// Things that happen beside the command stop with the test.
	besideCtx, stopBeside := context.WithCancel(t.Context())
	var beside sync.WaitGroup
	defer func() { stopBeside(); beside.Wait() }()
	var later []func()
	lint := false
	delayed := func(delay time.Duration, act func()) func() {
		return func() {
			defer beside.Done()
			select {
			case <-time.After(delay):
				act()
			case <-besideCtx.Done():
			}
		}
	}
	after := func(text string, act func()) {
		delay, err := time.ParseDuration(text)
		if err != nil {
			t.Fatal(err)
		}
		later = append(later, delayed(delay, act))
	}
	beforeRun := map[int][]string{}
	hemtt := false
	for _, line := range c.List("SCENE") {
		words := strings.Fields(line)
		switch words[0] {
		case "lint":
			lint = true
		case "mode":
			switch words[1] {
			case "debriefing":
				fake.Enter(protocol.Preview)
			case "debriefing-outside-editor":
				fake.Enter(protocol.SinglePlay)
				words[1] = "debriefing"
			}
			fake.Enter(protocol.Mode(words[1]))
		case "mode-after":
			after(words[1], func() { fake.Enter(protocol.Mode(words[2])) })
		case "scenery":
			count, err := strconv.Atoi(words[1])
			if err != nil {
				t.Fatal(err)
			}
			fake.Eden.AddScenery(count, 9, "Tile")
		case "oversized-scene-name":
			fake.Eden.AddScenery(1, 9, strings.Repeat("界", 90000))
		case "placed-position-changes":
			fake.Eden.PlacePosition = func(position protocol.Value) protocol.Value {
				position.Items[2] = protocol.Number(1)
				return position
			}
		case "placed-height-rounds":
			// The step the game showed at 257 m above sea level.
			fake.Eden.PlacePosition = func(position protocol.Value) protocol.Value {
				heightM, _ := strconv.ParseFloat(position.Items[2].Text, 32)
				position.Items = slices.Clone(position.Items)
				position.Items[2] = protocol.Number(float32(heightM) - 1.52587890625e-05)
				return position
			}
		case "hemtt":
			// A mission with no script: HEMTT reports its version and
			// that it compiled nothing.
			hemtt = true
		case "catalog":
			inventedCatalog(&fake.Config)
		case "editor-attributes":
			inventedEditorAttributes(&fake.Config)
		case "modules":
			inventedModules(&fake.Config)
		case "music":
			moods := fake.Config.Class("CfgMusicClasses", "")
			moods.Class("ZedMellow", "").Text("displayName", "Mellow")
			moods.Class("ZedBright", "").Text("displayName", "Bright")
			tracks := fake.Config.Class(protocol.MusicConfigClass, "")
			tracks.Array("tracks")
			quiet := tracks.Class("Zed_Quiet", "").Text("name", "Quiet Walk").Text("musicClass", "ZedMellow")
			quiet.SourceAddons = []string{"Zed_Audio", "Zed_Quiet_Patch"}
			quiet.SourceMod = "@zed"
			bell := tracks.Class("Zed_Bell", "").Text("name", "Morning Bell").Number("duration", 30.5).Text("musicClass", "ZedBright").Text("dlc", "Zed_DLC")
			bell.SourceAddons = []string{"Zed_Bell_Audio"}
			tracks.Class("Zed_Clear", "").Text("name", "Clear Skies").Number("duration", 78).Text("musicClass", "zedmellow")
		case "config-entries-per-page":
			fake.ConfigEntriesPerPage, _ = strconv.Atoi(words[1])
		case "before-run":
			// "before-run <n> <event>": the event happens just before the
			// n-th command, counting from 1.
			step, err := strconv.Atoi(words[1])
			if err != nil {
				t.Fatal(err)
			}
			beforeRun[step] = append(beforeRun[step], words[2])
		case "old-addon":
			fake.Capabilities = []string{"status", "exec"}
		case "addon-without-music":
			for _, op := range protocol.Operations {
				if op.Name != protocol.MusicTracks.Name {
					fake.Capabilities = append(fake.Capabilities, op.Capability)
				}
			}
		case "addon-without-camera":
			fake.Capabilities = []string{"status", "exec", "screenshot"}
		case "addon-without-origin":
			for _, op := range protocol.Operations {
				if op.Name != protocol.PreviewOrigin.Name {
					fake.Capabilities = append(fake.Capabilities, op.Capability)
				}
			}
		case "lose":
			fake.Eden.LoseReplyTo = words[1]
		case "hold-clock":
			fake.Eden.HoldClock = true
			after(words[1], fake.StartClock)
		case "preview-does-not-start":
			fake.Eden.PreviewFails = true
		case "no-mission-dir":
			fake.Eden.MissionDir = ""
		case "ready-after":
			readyAfter = len(words[1])
		case "after":
			// "after <operation> <event>": the event happens once, when
			// that operation has replied.
			var event func()
			switch words[2] {
			case "eden-reopens":
				event = func() { fake.Enter(protocol.Eden) }
			case "someone-starts-preview":
				event = func() { fake.Enter(protocol.Preview) }
			case "preview-restarts":
				event = func() { fake.Enter(protocol.Eden); fake.Enter(protocol.Preview) }
			case "someone-saves":
				event = func() {
					fake.Eden.OnSave = func() { write(missionFile, "version=3;\n", now) }
					fake.SaveFromEditor()
				}
			default:
				t.Fatalf("unknown SCENE line %q", line)
			}
			fake.Eden.After = func(operation string) {
				if operation == words[1] {
					fake.Eden.After = nil
					event()
				}
			}
		case "save":
			switch words[1] {
			case "writes":
				fake.Eden.OnSave = func() { write(missionFile, "version=2;\n", now) }
			case "same-bytes":
				fake.Eden.OnSave = func() { write(missionFile, "version=1;\n", now) }
			case "nothing":
			}
		case "screenshot":
			path := func(name string) string {
				return filepath.Join(profileDir, "Users", "player", "Screenshots", filepath.FromSlash(strings.ReplaceAll(name, `\`, "/")))
			}
			switch words[1] {
			case "whole":
				fake.Eden.OnScreenshot = func(name string) bool { write(path(name), png, now); return true }
			case "partial-then-whole":
				fake.Eden.OnScreenshot = func(name string) bool {
					write(path(name), png[:10], now)
					beside.Add(1)
					go delayed(time.Second, func() { write(path(name), png, now) })()
					return true
				}
			case "none":
			case "refused":
				fake.Eden.OnScreenshot = func(string) bool { return false }
			}
		default:
			t.Fatalf("unknown SCENE line %q", line)
		}
	}

	framesCtx, stopFrames := context.WithCancel(t.Context())
	framesDone := make(chan struct{})
	go func() {
		defer close(framesDone)
		for framesCtx.Err() == nil {
			fake.Frame()
			fake.Clock.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}()
	defer func() { stopFrames(); <-framesDone }()
	for _, act := range later {
		beside.Add(1)
		go act()
	}

	deps := cli.Dependencies{
		Bridge: fake.Client(),
		Clock: game.Clock{
			Sleep: func(ctx context.Context, d time.Duration) error {
				now = now.Add(d)
				time.Sleep(d)
				return ctx.Err()
			},
			Now: func() time.Time { return now },
		},
		NewID:         func() string { return "ID1" },
		LogProfileDir: func(bool) (string, error) { return profileDir, nil },
		AppData:       func() (string, error) { return filepath.Join(root, "local"), nil },
		CacheDir:      func() (string, error) { return filepath.Join(root, "cache"), nil },
	}
	if hemtt {
		deps.HEMTT = runnerFunc(func(_ context.Context, _ string, args ...string) (check.ProcessResult, error) {
			if args[0] == "--version" {
				return check.ProcessResult{Stdout: "hemtt fixture-version\n"}, nil
			}
			return check.ProcessResult{Stdout: "INFO Compiled 0 sqf files\n"}, nil
		})
	}
	lintRuns := 0
	if lint {
		deps.HEMTT = scriptLintRunner(t, func(script string) check.ProcessResult {
			lintRuns++
			if script != "ready\n" {
				t.Errorf("unexpected staged condition: %q", script)
			}
			return check.ProcessResult{Stdout: "INFO Compiled 1 sqf files\n"}
		})
	}
	clean := func(s string) string {
		s = strings.ReplaceAll(s, strings.ReplaceAll(root, `\`, `\\`), "<ROOT>")
		s = strings.ReplaceAll(s, root, "<ROOT>")
		s = strings.ReplaceAll(s, `\\`, "/")
		return elapsed.ReplaceAllString(strings.ReplaceAll(s, `\`, "/"), `"elapsed_ms":N`)
	}
	for i, step := range c.Steps() {
		for _, event := range beforeRun[i+1] {
			switch event {
			case "mod-added":
				fake.Info.Mods = append(fake.Info.Mods, protocol.GameMod{Name: "Invented Mod", Dir: "@invented", Hash: "00000000000000000000000000000000000000aa"})
			case "mod-without-hash":
				fake.Info.Mods = append(fake.Info.Mods, protocol.GameMod{Name: "Local Mod", Dir: "@local"})
			case "world-changes":
				fake.Info.WorldName = "zedland"
			case "class-removed":
				fake.Config = bridgetest.ConfigClass{}
			case "game-closes":
				noGame := fake.Client()
				noGame.Dial = func(context.Context, uint32) (transport.Conn, uint32, error) { return nil, 0, gameproc.ErrNoGame }
				deps.Bridge = noGame
			case "game-at-menu":
				fake.Enter(bridgetest.MainMenu)
			case "dump-changes":
				// What a newer or damaged dump looks like to this version.
				files, _ := filepath.Glob(filepath.Join(root, "cache", "aarma", "gamedata-v1", "modsets", "*", "classes.json"))
				for _, file := range files {
					write(file, `{"format":"some-later-format"}`, now)
				}
			default:
				t.Fatalf("unknown event %q", event)
			}
		}
		var stdout, stderr bytes.Buffer
		args := slices.Clone(step.Args)
		for i, arg := range args {
			// A value whose read-back does not fit one reply frame.
			if arg == "TEN-THOUSAND-ZEROS" {
				args[i] = "[" + strings.Repeat("0,", 9999) + "0]"
			}
		}
		code := cli.Run(t.Context(), args, &stdout, &stderr, deps)
		step.Out("STDOUT", clean(stdout.String()))
		step.Out("STDERR", clean(stderr.String()))
		step.OutInt("EXIT", code)
	}
	if lint && lintRuns != 1 {
		t.Errorf("HEMTT ran %d times, want 1", lintRuns)
	}
	state, saves := fake.State()
	body, err := os.ReadFile(missionFile)
	if err != nil {
		t.Fatal(err)
	}
	c.Out("GAME", "mode "+string(state)+", saves "+saves+", mission file "+strings.TrimSpace(string(body)))
}

// fixedPNG is a 2x2 gray PNG. An encoder's output size differs between Go
// versions, and the snapshots record the file's size.
const fixedPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x02\x00\x00\x00\x02\b\x00\x00\x00\x00W\xddR\xf8" +
	"\x00\x00\x00\x13IDATx\x9c\x00\x06\x00\xf9\xff\x02\x00\x00\x02\x00\x00\x03\x00\x00\x18\x00\x05\xe8\xca\xf11" +
	"\x00\x00\x00\x00IEND\xaeB`\x82"
