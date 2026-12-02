package gamedata_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/gamedata"
)

func identity(mods ...gamedata.Mod) gamedata.Identity {
	return gamedata.Identity{VersionNumber: 222, Build: 1, Language: "English", Mods: mods}
}

func TestFingerprintFollowsWhatDecidesTheData(t *testing.T) {
	a, b := gamedata.Mod{Dir: "@a", Hash: "1"}, gamedata.Mod{Dir: "@b", Hash: "2"}
	base := identity(a, b)
	other := func(change func(*gamedata.Identity)) gamedata.Identity {
		changed := identity(a, b)
		change(&changed)
		return changed
	}
	for name, changed := range map[string]gamedata.Identity{
		"load order": identity(b, a),
		"a mod hash": identity(a, gamedata.Mod{Dir: "@b", Hash: "3"}),
		"language":   other(func(i *gamedata.Identity) { i.Language = "Czech" }),
		"build":      other(func(i *gamedata.Identity) { i.Build = 2 }),
	} {
		if changed.Fingerprint() == base.Fingerprint() {
			t.Errorf("a change of %s kept the fingerprint", name)
		}
	}
	renamed := identity(gamedata.Mod{Name: "shown name", Dir: "@a", Hash: "1"}, b)
	if renamed.Fingerprint() != base.Fingerprint() {
		t.Error("a mod's display name changed the fingerprint")
	}
}

func TestAModWithoutAHashIsNeverAMatch(t *testing.T) {
	game := identity(gamedata.Mod{Name: "Base", Dir: "A3", Official: true}, gamedata.Mod{Name: "Local", Dir: "@local"})
	source := gamedata.NewSource(game, time.Now())
	if got := source.Compare(game); got != gamedata.Unverified {
		t.Fatalf("compare: got %s", got)
	}
	official := identity(gamedata.Mod{Name: "Base", Dir: "A3", Official: true})
	if got := gamedata.NewSource(official, time.Now()).Compare(official); got != gamedata.Match {
		t.Fatalf("the base game has no hash and is identified by its build: got %s", got)
	}
}

// A walk must refuse any page that could have skipped or repeated an entry.
func TestReadClassesRefusesAPageItCannotTrust(t *testing.T) {
	row := func(index int) protocol.ConfigRow {
		return protocol.ConfigRow{Index: index, ClassName: "C", Values: []protocol.Value{}}
	}
	for name, pages := range map[string][]protocol.ConfigClassesReply{
		"cursor did not move":      {{Rows: []protocol.ConfigRow{}, NextIndex: -1, EntryCount: 4, More: true}},
		"row behind the cursor":    {{Rows: []protocol.ConfigRow{row(0)}, NextIndex: 0, EntryCount: 4, More: true}, {Rows: []protocol.ConfigRow{row(0)}, NextIndex: 1, EntryCount: 4, More: true}},
		"row past the cursor":      {{Rows: []protocol.ConfigRow{row(2)}, NextIndex: 1, EntryCount: 4, More: true}},
		"more with nothing left":   {{Rows: []protocol.ConfigRow{row(0)}, NextIndex: 3, EntryCount: 4, More: true}},
		"done with entries left":   {{Rows: []protocol.ConfigRow{row(0)}, NextIndex: 1, EntryCount: 4, More: false}},
		"entry count changed":      {{Rows: []protocol.ConfigRow{row(0)}, NextIndex: 0, EntryCount: 4, More: true}, {Rows: []protocol.ConfigRow{row(1)}, NextIndex: 4, EntryCount: 5, More: false}},
		"rows out of order":        {{Rows: []protocol.ConfigRow{row(1), row(0)}, NextIndex: 3, EntryCount: 4, More: false}},
		"wrong number of values":   {{Rows: []protocol.ConfigRow{{Index: 0, ClassName: "C", Values: []protocol.Value{{Kind: "nil"}}}}, NextIndex: 3, EntryCount: 4, More: false}},
		"cursor past the last one": {{Rows: []protocol.ConfigRow{}, NextIndex: 4, EntryCount: 4, More: false}},
	} {
		call := 0
		_, err := gamedata.ReadClasses(t.Context(), func(context.Context, protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error) {
			call++
			if call > len(pages) {
				t.Fatalf("%s: asked for a page after an invalid one", name)
			}
			return pages[call-1], nil
		}, []string{"Root"}, nil)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReadClassesHalvesAPageTooLargeToSend(t *testing.T) {
	var limits []int
	rows, err := gamedata.ReadClasses(t.Context(), func(_ context.Context, request protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error) {
		limits = append(limits, request.Limit)
		if request.Limit > 32 {
			return protocol.ConfigClassesReply{}, gamedata.ErrTooLarge
		}
		return protocol.ConfigClassesReply{Rows: []protocol.ConfigRow{{Index: 0, ClassName: "C", Values: []protocol.Value{}}}, NextIndex: 0, EntryCount: 1}, nil
	}, []string{"Root"}, nil)
	if err != nil || len(rows) != 1 || len(limits) != 3 || limits[2] != 32 {
		t.Fatalf("rows %v, limits %v, err %v", rows, limits, err)
	}
	_, err = gamedata.ReadClasses(t.Context(), func(context.Context, protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error) {
		return protocol.ConfigClassesReply{}, gamedata.ErrTooLarge
	}, []string{"Root"}, nil)
	if !errors.Is(err, gamedata.ErrTooLarge) {
		t.Fatalf("a row that never fits: %v", err)
	}
}

func TestStoreRefusesACacheInsideACheckout(t *testing.T) {
	checkout := t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(checkout, "sub", "cache")
	if _, err := gamedata.Open(cache); err != nil {
		t.Fatalf("refused a cache below an empty .git directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gamedata.Open(cache); err == nil || !strings.Contains(err.Error(), "git checkout") {
		t.Fatalf("opened a store inside a checkout: %v", err)
	}
	if _, err := gamedata.Open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestSavingAgainReplacesTheDumpAndPrefersTheRunningModset(t *testing.T) {
	store, err := gamedata.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := func(build int, classes ...string) *gamedata.Classes {
		id := identity()
		id.Build = build
		page := func(_ context.Context, request protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error) {
			reply := protocol.ConfigClassesReply{Rows: []protocol.ConfigRow{}, NextIndex: -1}
			if request.Path[0] == "CfgVehicles" {
				for i, name := range classes {
					values := make([]protocol.Value, len(request.Fields))
					for f := range values {
						values[f] = protocol.Value{Kind: "nil"}
					}
					reply.Rows = append(reply.Rows, protocol.ConfigRow{Index: i, ClassName: name, Values: values})
				}
				reply.NextIndex, reply.EntryCount = len(classes)-1, len(classes)
			}
			return reply, nil
		}
		built, err := gamedata.DumpClasses(t.Context(), page, gamedata.NewSource(id, time.Unix(int64(build), 0)))
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	save := func(d *gamedata.Classes) {
		if _, _, err := store.SaveClasses(d); err != nil {
			t.Fatal(err)
		}
	}
	first := dump(1, "Zed_One")
	save(first)
	save(dump(1, "Zed_One", "Zed_Two"))
	loaded, err := store.Classes("", "")
	if err != nil || !loaded.Exists("CfgVehicles", "zed_two") {
		t.Fatalf("the second save did not replace the first: %v", err)
	}
	second := dump(2, "Zed_Three")
	save(second)
	// The newest dump is the default, and the running game's wins over it.
	if loaded, err = store.Classes("", ""); err != nil || loaded.Source.ModsetFingerprint != second.Source.ModsetFingerprint {
		t.Fatalf("default dump: %v", err)
	}
	if loaded, err = store.Classes("", first.Source.ModsetFingerprint); err != nil || loaded.Source.ModsetFingerprint != first.Source.ModsetFingerprint {
		t.Fatalf("the running modset's dump was not preferred: %v", err)
	}
	if loaded, err = store.Classes(first.Source.ModsetFingerprint[:8], second.Source.ModsetFingerprint); err != nil || loaded.Source.ModsetFingerprint != first.Source.ModsetFingerprint {
		t.Fatalf("a named modset was not used: %v", err)
	}
	if _, err = store.Classes("", "none"); err != nil {
		t.Fatal(err)
	}
}

func TestDumpFunctionsKeepsTheLeadingCommentAndNoCode(t *testing.T) {
	rows := []protocol.FunctionRow{
		{Index: 0, Name: "ZED_fnc_block", Read: true, Head: "\n/*/ about\n   this */\nparams [\"_a\"];", SourceChars: 31},
		{Index: 1, Name: "ZED_fnc_lines", Read: true, Head: "// one\r\n// two\r\nhint \"x\";", SourceChars: 25},
		{Index: 2, Name: "ZED_fnc_none", Read: true, Head: "params [\"_a\"]; /* later */", SourceChars: 26},
		{Index: 3, Name: "ZED_fnc_long", Read: true, Cut: true, Head: "/* goes on", SourceChars: 9000},
		{Index: 4, Name: "ZED_fnc_linesLong", Read: true, Cut: true, Head: "// goes on", SourceChars: 9000},
		{Index: 5, Name: "ZED_fnc_mod", Path: `\zed\fn_mod.sqf`},
		{Index: 6, Name: "ZED_fnc_open", Read: true, Head: "/* never closed", SourceChars: 15},
		{Index: 7, Name: "ZED_fnc_linesCutAtNewline", Read: true, Cut: true, Head: "// goes on\n", SourceChars: 9000},
		{Index: 8, Name: "ZED_fnc_linesThenBlank", Read: true, Cut: true, Head: "// done\n\n", SourceChars: 9000},
	}
	dump, err := gamedata.DumpFunctions(t.Context(), func(_ context.Context, request protocol.FunctionHeadsRequest) (protocol.FunctionHeadsReply, error) {
		return protocol.FunctionHeadsReply{Rows: rows, NextIndex: 8, EntryCount: 9}, nil
	}, gamedata.NewSource(identity(), time.Unix(1, 0)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"ZED_fnc_block": {gamedata.HeaderPresent, "/*/ about\n   this */"}, "ZED_fnc_lines": {gamedata.HeaderPresent, "// one\r\n// two"},
		"ZED_fnc_none": {gamedata.HeaderAbsent, ""}, "ZED_fnc_long": {gamedata.HeaderCut, "/* goes on"},
		"ZED_fnc_linesLong": {gamedata.HeaderCut, "// goes on"}, "ZED_fnc_mod": {gamedata.HeaderNotRead, ""},
		"ZED_fnc_open":              {gamedata.HeaderPresent, "/* never closed"},
		"ZED_fnc_linesCutAtNewline": {gamedata.HeaderCut, "// goes on"}, "ZED_fnc_linesThenBlank": {gamedata.HeaderPresent, "// done"},
	}
	for _, function := range dump.Functions {
		if got := [2]string{function.HeaderState, function.Header}; got != want[function.Name] {
			t.Errorf("%s: got %q, want %q", function.Name, got, want[function.Name])
		}
	}
	if len(dump.Functions) != len(want) {
		t.Fatalf("%d functions", len(dump.Functions))
	}
}
