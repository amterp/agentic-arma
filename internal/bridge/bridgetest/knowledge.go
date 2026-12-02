package bridgetest

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// ConfigClass is one class of the game's config: its entries in config
// order, and the sibling class it inherits from.
type ConfigClass struct {
	Name, Parent string
	Entries      []ConfigEntry
	SourceAddons []string
	SourceMod    string
}

// ConfigEntry is a class or a property. A property's Value is a text, a
// number or an array.
type ConfigEntry struct {
	Name  string
	Class *ConfigClass
	Value protocol.Value
}

// Class adds a child class and returns it, so a test can build a tree.
func (c *ConfigClass) Class(name, parent string) *ConfigClass {
	child := &ConfigClass{Name: name, Parent: parent}
	c.Entries = append(c.Entries, ConfigEntry{Name: name, Class: child})
	return child
}

func (c *ConfigClass) Text(name, value string) *ConfigClass {
	c.Entries = append(c.Entries, ConfigEntry{Name: name, Value: protocol.Value{Kind: "s", Text: value}})
	return c
}

func (c *ConfigClass) Number(name string, value float32) *ConfigClass {
	c.Entries = append(c.Entries, ConfigEntry{Name: name, Value: protocol.Number(value)})
	return c
}

func (c *ConfigClass) Array(name string, items ...protocol.Value) *ConfigClass {
	c.Entries = append(c.Entries, ConfigEntry{Name: name, Value: protocol.Value{Kind: "a", Items: items}})
	return c
}

// child finds a direct class without regard to case, as the engine does.
func (c *ConfigClass) child(name string) *ConfigClass {
	for _, entry := range c.Entries {
		if entry.Class != nil && strings.EqualFold(entry.Name, name) {
			return entry.Class
		}
	}
	return nil
}

// property resolves a property through the classes this one inherits from.
func (c *ConfigClass) property(siblings *ConfigClass, name string) (protocol.Value, bool) {
	for class := c; class != nil; class = siblings.child(class.Parent) {
		for _, entry := range class.Entries {
			if entry.Class == nil && strings.EqualFold(entry.Name, name) {
				return entry.Value, true
			}
		}
		if class.Parent == "" {
			break
		}
	}
	return protocol.Value{}, false
}

// ConformanceLongText is the fixture text that a page cuts: the cut falls
// between its two accented letters.
var ConformanceLongText = strings.Repeat("x", 255) + "éé" + strings.Repeat("y", 50)

// newConfig is the config the addon itself adds to the game: its patch
// entry and the class the conformance cases read.
func newConfig() ConfigClass {
	var root ConfigClass
	root.Class("CfgPatches", "").Class("aarma_main", "").Text("name", "agentic-arma")
	fixture := root.Class("aarma_conformance", "")
	fixture.Number("first", 1)
	fixture.Class("Alpha", "").Text("label", "alpha").Number("amount", 3).Array("list",
		protocol.Number(1), protocol.Value{Kind: "s", Text: "two"},
		protocol.Value{Kind: "a", Items: []protocol.Value{protocol.Number(3), protocol.Number(4)}})
	fixture.Text("between", "a property between two classes")
	fixture.Class("Beta", "Alpha").Text("label", "bêta ünï")
	fixture.Class("Gamma", "").Text("label", ConformanceLongText)
	fixture.Number("last", 2)
	return root
}

func newGameInfo() protocol.GameInfoReply {
	return protocol.GameInfoReply{VersionNumber: 222, Build: 154089, Branch: "Stable", Language: "English",
		WorldName: "vr", WorldSizeM: protocol.Number(8192),
		Mods: []protocol.GameMod{{Name: "@aarma", Dir: "@aarma", Hash: "0000000000000000000000000000000000000001"},
			{Name: "Arma 3", Dir: "A3", Official: true}}}
}

func cutText(text string, max int, cut *bool) protocol.Value {
	if utf8.RuneCountInString(text) > max {
		*cut = true
		text = string([]rune(text)[:max])
	}
	return protocol.Value{Kind: "s", Text: text}
}

// configValue applies the bounds the addon puts on a value it reads.
func configValue(value protocol.Value, cut *bool) protocol.Value {
	switch value.Kind {
	case "s":
		return cutText(value.Text, protocol.MaxConfigText, cut)
	case "a":
		return configArray(value.Items, protocol.MaxConfigArray, true, cut)
	}
	return value
}

func configArray(items []protocol.Value, max int, nested bool, cut *bool) protocol.Value {
	if len(items) > max {
		*cut = true
		items = items[:max]
	}
	out := protocol.Value{Kind: "a", Items: []protocol.Value{}}
	for _, item := range items {
		switch {
		case item.Kind == "a" && nested:
			item = configArray(item.Items, protocol.MaxConfigNested, false, cut)
		case item.Kind == "s":
			item = cutText(item.Text, protocol.MaxConfigNestedText, cut)
		case item.Kind != "n":
			*cut = true
			item = protocol.Value{Kind: "nil"}
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func (g *Game) operateKnowledge(op protocol.Operation, body []byte, result protocol.Result,
	valid func(...bool) bool, reply func(any), reject func(string)) {
	if op.Name == protocol.GameInfo.Name {
		if valid() {
			info := g.Info
			info.Result = result
			reply(info)
		}
		return
	}
	if op.Name == protocol.FunctionHeads.Name {
		g.functionHeads(body, result, valid, reply)
		return
	}
	var request protocol.ConfigClassesRequest
	if !valid(json.Unmarshal(body, &request) == nil, request.Valid()) {
		return
	}
	music := op.Name == protocol.MusicTracks.Name
	if music && (len(request.Path) != 1 || request.Path[0] != protocol.MusicConfigClass) {
		reject(protocol.InvalidArguments)
		return
	}
	class := &g.Config
	for _, name := range request.Path {
		if class = class.child(name); class == nil {
			reject(protocol.UnknownConfigClass)
			return
		}
	}
	answer := protocol.ConfigClassesReply{Result: result, Rows: []protocol.ConfigRow{}, NextIndex: request.AfterIndex,
		EntryCount: len(class.Entries)}
	bytes, examined := 0, 0
	for answer.NextIndex+1 < len(class.Entries) {
		entry := class.Entries[answer.NextIndex+1]
		if entry.Class != nil {
			if len(answer.Rows) >= request.Limit {
				break
			}
			row := protocol.ConfigRow{Index: answer.NextIndex + 1, ClassName: entry.Name, Parent: entry.Class.Parent, Values: []protocol.Value{}}
			for _, field := range request.Fields {
				var value protocol.Value
				var found bool
				switch {
				case music && field == protocol.MusicSourceAddonsField:
					value, found = protocol.Value{Kind: "a"}, true
					for _, addon := range entry.Class.SourceAddons {
						value.Items = append(value.Items, protocol.Value{Kind: "s", Text: addon})
					}
				case music && field == protocol.MusicSourceModField:
					value, found = protocol.Value{Kind: "s", Text: entry.Class.SourceMod}, true
				default:
					value, found = entry.Class.property(class, field)
				}
				if !found {
					value = protocol.Value{Kind: "nil"}
				}
				row.Values = append(row.Values, configValue(value, &row.Cut))
			}
			encoded, _ := json.Marshal(row)
			if len(answer.Rows) > 0 && bytes+len(encoded) > protocol.MaxConfigPageBytes {
				break
			}
			answer.Rows = append(answer.Rows, row)
			bytes += len(encoded)
		}
		answer.NextIndex++
		examined++
		// The engine's time budget, which a test stands in for by a count.
		if examined >= protocol.MaxConfigEntries || (g.ConfigEntriesPerPage > 0 && examined >= g.ConfigEntriesPerPage) {
			break
		}
	}
	answer.More = answer.NextIndex+1 < len(class.Entries)
	reply(answer)
}

// Function is one registered function. Source is its file's text, which
// the addon reads only when the file ships with the game.
type Function struct {
	Name, Path, Source string
	ShipsWithGame      bool
}

// ConformanceFunction is the addon's own function the cases ask for: a
// mod's file, so it is listed and not read.
const ConformanceFunction = "aarma_fnc_hello"

func newFunctions() []Function {
	return []Function{
		{Name: "ZED_fnc_first", Path: `a3\zed_f\fn_first.sqf`, ShipsWithGame: true,
			Source: "/*\n\tDescription:\n\tAn invented function.\n*/\nparams [\"_a\"];\n_a"},
		{Name: ConformanceFunction, Path: `\z\aarma\addons\main\functions\fn_hello.sqf`, Source: "never read"},
		{Name: "ZED_fnc_second", Path: `a3\zed_f\fn_second.sqf`, ShipsWithGame: true, Source: "params [\"_b\"];\n_b"},
		// The one game function the cases ask for by name, with invented text.
		{Name: "BIS_fnc_findSafePos", Path: `A3\functions_f\misc\fn_findSafePos.sqf`, ShipsWithGame: true,
			Source: "/*\n\tAn invented header.\n*/\n[]"},
	}
}

func (g *Game) functionHeads(body []byte, result protocol.Result, valid func(...bool) bool, reply func(any)) {
	var request protocol.FunctionHeadsRequest
	if !valid(json.Unmarshal(body, &request) == nil, request.Valid()) {
		return
	}
	answer := protocol.FunctionHeadsReply{Result: result, Rows: []protocol.FunctionRow{}, NextIndex: request.AfterIndex,
		EntryCount: len(g.Functions)}
	bytes, examined := 0, 0
	for answer.NextIndex+1 < len(g.Functions) {
		function := g.Functions[answer.NextIndex+1]
		if len(function.Name) >= len(request.Prefix) && strings.EqualFold(function.Name[:len(request.Prefix)], request.Prefix) {
			if len(answer.Rows) >= request.Limit {
				break
			}
			row := protocol.FunctionRow{Index: answer.NextIndex + 1, Name: function.Name, Path: function.Path}
			if utf8.RuneCountInString(row.Path) > protocol.MaxFunctionPath {
				row.Path = ""
			} else if function.ShipsWithGame {
				row.Read, row.SourceChars = true, utf8.RuneCountInString(function.Source)
				row.Head = cutText(function.Source, request.HeadChars, &row.Cut).Text
			}
			encoded, _ := json.Marshal(row)
			if len(answer.Rows) > 0 && bytes+len(encoded) > protocol.MaxConfigPageBytes {
				break
			}
			answer.Rows = append(answer.Rows, row)
			bytes += len(encoded)
		}
		answer.NextIndex++
		examined++
		if examined >= protocol.MaxConfigEntries || (g.ConfigEntriesPerPage > 0 && examined >= g.ConfigEntriesPerPage) {
			break
		}
	}
	answer.More = answer.NextIndex+1 < len(g.Functions)
	reply(answer)
}
