package protocol

import (
	"fmt"
	"slices"
)

var (
	GameInfo      = read[ActionRequest, GameInfoReply]("game_info", "aarma_fnc_gameInfo", AllModes)
	ConfigClasses = read[ConfigClassesRequest, ConfigClassesReply]("config_classes", "aarma_fnc_configClasses", AllModes)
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

// Check reports whether a page is one the request could have produced, so
// a walk that trusts it neither skips nor repeats an entry.
func (reply ConfigClassesReply) Check(request ConfigClassesRequest) error {
	invalid := func(why string) error { return fmt.Errorf("the game returned an invalid config page: %s", why) }
	switch {
	case reply.Rows == nil || len(reply.Rows) > request.Limit:
		return invalid("row count")
	case reply.EntryCount < 0 || reply.NextIndex >= reply.EntryCount || reply.NextIndex < request.AfterIndex:
		return invalid("cursor out of range")
	case reply.More != (reply.NextIndex+1 < reply.EntryCount):
		return invalid("more does not agree with the cursor")
	case reply.More && reply.NextIndex == request.AfterIndex:
		return invalid("the cursor did not advance")
	case reply.NextIndex-request.AfterIndex > MaxConfigEntries:
		return invalid("too many entries in one page")
	}
	last := request.AfterIndex
	for _, row := range reply.Rows {
		if row.Index <= last || row.Index > reply.NextIndex || row.ClassName == "" || len(row.Values) != len(request.Fields) {
			return invalid(fmt.Sprintf("row at entry %d", row.Index))
		}
		last = row.Index
	}
	return nil
}
