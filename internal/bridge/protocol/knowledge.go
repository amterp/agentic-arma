package protocol

import (
	"fmt"
	"slices"
	"strings"
)

var (
	GameInfo      = read[ActionRequest, GameInfoReply]("game_info", "aarma_fnc_gameInfo", AllModes)
	ConfigClasses = read[ConfigClassesRequest, ConfigClassesReply]("config_classes", "aarma_fnc_configClasses", AllModes)
	FunctionHeads = read[FunctionHeadsRequest, FunctionHeadsReply]("function_heads", "aarma_fnc_functionHeads", AllModes)
	MusicTracks   = read[ConfigClassesRequest, ConfigClassesReply]("music_tracks", "aarma_fnc_configClasses", AllModes)
)

const (
	MaxConfigPath     = 8
	MaxConfigFields   = 16
	MaxConfigName     = 64
	MaxConfigPage     = 128
	MaxConfigBudgetMs = 20
	// MaxConfigEntries bounds the entries one page may pass over, so a run
	// of properties cannot hold a frame.
	MaxConfigEntries = 2048
	// A text is cut to MaxConfigText characters. An array keeps its first
	// MaxConfigArray items; an array inside it keeps MaxConfigNested items
	// that are numbers or texts of at most MaxConfigNestedText characters.
	// Together they bound a row, so one row always fits a reply.
	MaxConfigText       = 256
	MaxConfigArray      = 16
	MaxConfigNested     = 4
	MaxConfigNestedText = 64
	// MaxConfigPageBytes is where a page stops adding rows.
	MaxConfigPageBytes = 120_000

	UnknownConfigClass = "no config class has this path"

	MusicConfigClass       = "CfgMusic"
	MusicSourceAddonsField = "$sourceAddons"
	MusicSourceModField    = "$sourceMod"

	MaxFunctionPage      = 32
	MaxFunctionPrefix    = 64
	MaxFunctionHeadChars = 4096
	// MaxFunctionPath is the longest file path a row carries. A function
	// with a longer one is listed without its path and is not read.
	MaxFunctionPath = 256
)

// GameInfoReply identifies the game build and what it has loaded. The
// client derives fingerprints from it; the addon computes nothing.
type GameInfoReply struct {
	Result
	// VersionNumber is the engine's version times 100: 222 for 2.22.
	VersionNumber int       `json:"version_number,string"`
	Build         int       `json:"build,string"`
	Branch        string    `json:"branch"`
	Language      string    `json:"language"`
	WorldName     string    `json:"world_name"`
	WorldSizeM    Value     `json:"world_size_m"`
	Mods          []GameMod `json:"mods"`
}

// GameMod is one loaded mod, in the engine's load order.
type GameMod struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	// Hash is empty when the engine has none for the mod.
	Hash     string `json:"hash"`
	Official bool   `json:"official"`
}

func (mod *GameMod) UnmarshalJSON(body []byte) error {
	type row GameMod
	return decodeEdenRecord(body, (*row)(mod))
}

// ConfigClassesRequest reads the classes directly inside one config class.
// Path names that class from the config root. Fields are property names
// whose values each row carries, in this order.
type ConfigClassesRequest struct {
	Action
	Path   []string `json:"path"`
	Fields []string `json:"fields"`
	// AfterIndex is the last entry already accounted for, or -1.
	AfterIndex int `json:"after_index"`
	Limit      int `json:"limit"`
	BudgetMs   int `json:"budget_ms"`
}

func validConfigNames(names []string, min, max int) bool {
	if len(names) < min || len(names) > max {
		return false
	}
	return !slices.ContainsFunc(names, func(name string) bool { return name == "" || len(name) > MaxConfigName })
}

func (r ConfigClassesRequest) Valid() bool {
	return validConfigNames(r.Path, 1, MaxConfigPath) && r.Fields != nil && validConfigNames(r.Fields, 0, MaxConfigFields) &&
		r.AfterIndex >= -1 && r.AfterIndex <= MaxEdenID && r.Limit >= 1 && r.Limit <= MaxConfigPage &&
		r.BudgetMs >= 1 && r.BudgetMs <= MaxConfigBudgetMs
}

// ConfigClassesReply is one page. NextIndex is the last entry accounted
// for: a class whose row is here, or a property passed over. A class that
// did not fit is not accounted for and opens the next page.
type ConfigClassesReply struct {
	Result
	Rows       []ConfigRow `json:"rows"`
	NextIndex  int         `json:"next_index,string"`
	EntryCount int         `json:"entry_count,string"`
	More       bool        `json:"more"`
}

type ConfigRow struct {
	Index     int    `json:"index,string"`
	ClassName string `json:"class_name"`
	// Parent is the class this one inherits from, or empty.
	Parent string  `json:"parent"`
	Values []Value `json:"values"`
	// Cut reports that a text or an array in Values was shortened.
	Cut bool `json:"cut"`
}

func (row *ConfigRow) UnmarshalJSON(body []byte) error {
	type plain ConfigRow
	return decodeEdenRecord(body, (*plain)(row))
}

// checkPage reports whether a page's cursor is one a request for the
// entries after afterIndex could have produced. rowIndexes are the entries
// its rows stand for, with false for a row that is not valid in itself.
func checkPage(rowIndexes []int, rowsValid bool, limit, afterIndex, nextIndex, entryCount int, more bool) error {
	invalid := func(why string) error { return fmt.Errorf("the game returned an invalid page: %s", why) }
	switch {
	case rowIndexes == nil || len(rowIndexes) > limit:
		return invalid("row count")
	case entryCount < 0 || nextIndex >= entryCount || nextIndex < afterIndex:
		return invalid("cursor out of range")
	case more != (nextIndex+1 < entryCount):
		return invalid("more does not agree with the cursor")
	case more && nextIndex == afterIndex:
		return invalid("the cursor did not advance")
	case nextIndex-afterIndex > MaxConfigEntries:
		return invalid("too many entries in one page")
	case !rowsValid:
		return invalid("a row is not one the request asked for")
	}
	last := afterIndex
	for _, index := range rowIndexes {
		if index <= last || index > nextIndex {
			return invalid(fmt.Sprintf("row at entry %d", index))
		}
		last = index
	}
	return nil
}

// Check reports whether a page is one the request could have produced, so
// a walk that trusts it neither skips nor repeats an entry.
func (reply ConfigClassesReply) Check(request ConfigClassesRequest) error {
	var indexes []int
	valid := true
	if reply.Rows != nil {
		indexes = []int{}
	}
	for _, row := range reply.Rows {
		indexes = append(indexes, row.Index)
		valid = valid && row.ClassName != "" && len(row.Values) == len(request.Fields)
	}
	return checkPage(indexes, valid, request.Limit, request.AfterIndex, reply.NextIndex, reply.EntryCount, reply.More)
}

// FunctionHeadsRequest reads one page of the game's registered functions:
// each one's name, the file the game resolved for it, and the first
// HeadChars characters of that file. No path is sent: the addon reads only
// files the game registered as functions, and of those only files inside
// addons that ship with the game.
type FunctionHeadsRequest struct {
	Action
	// Prefix keeps the functions whose name starts with it, in any case.
	Prefix string `json:"prefix"`
	// AfterIndex is the last list entry already accounted for, or -1.
	AfterIndex int `json:"after_index"`
	Limit      int `json:"limit"`
	BudgetMs   int `json:"budget_ms"`
	HeadChars  int `json:"head_chars"`
}

func (r FunctionHeadsRequest) Valid() bool {
	return len(r.Prefix) <= MaxFunctionPrefix && r.AfterIndex >= -1 && r.AfterIndex <= MaxEdenID &&
		r.Limit >= 1 && r.Limit <= MaxFunctionPage && r.BudgetMs >= 1 && r.BudgetMs <= MaxConfigBudgetMs &&
		r.HeadChars >= 1 && r.HeadChars <= MaxFunctionHeadChars
}

// FunctionHeadsReply is one page, with the cursor of a config page: an
// entry is accounted for when its row is here or its name did not match.
type FunctionHeadsReply struct {
	Result
	Rows       []FunctionRow `json:"rows"`
	NextIndex  int           `json:"next_index,string"`
	EntryCount int           `json:"entry_count,string"`
	More       bool          `json:"more"`
}

type FunctionRow struct {
	Index int    `json:"index,string"`
	Name  string `json:"name"`
	// Path is the file as the game resolved it, or empty when it has none
	// or one too long to carry.
	Path string `json:"path"`
	// Read is false for a file that is not inside an addon shipped with
	// the game: a mod's, a mission's or a profile's. Head is then empty.
	Read        bool   `json:"read"`
	Head        string `json:"head"`
	SourceChars int    `json:"source_chars,string"`
	// Cut reports that the file is longer than Head.
	Cut bool `json:"cut"`
}

func (row *FunctionRow) UnmarshalJSON(body []byte) error {
	type plain FunctionRow
	return decodeEdenRecord(body, (*plain)(row))
}

func (reply FunctionHeadsReply) Check(request FunctionHeadsRequest) error {
	var indexes []int
	valid := true
	if reply.Rows != nil {
		indexes = []int{}
	}
	for _, row := range reply.Rows {
		indexes = append(indexes, row.Index)
		valid = valid && row.Name != "" && (row.Read || (row.Head == "" && row.SourceChars == 0 && !row.Cut)) &&
			len([]rune(row.Head)) <= request.HeadChars && len(row.Name) >= len(request.Prefix) &&
			strings.EqualFold(row.Name[:len(request.Prefix)], request.Prefix)
	}
	return checkPage(indexes, valid, request.Limit, request.AfterIndex, reply.NextIndex, reply.EntryCount, reply.More)
}
