package gamedata

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Config roots a classes dump reads. A class's kind follows from its root
// and, inside the vehicle list, from what it inherits.
const (
	rootVehicles  = "CfgVehicles"
	rootTriggers  = "CfgNonAIVehicles"
	rootMarkers   = "CfgMarkers"
	rootWaypoints = "CfgWaypoints"
	rootPatches   = "CfgPatches"
)

// Kinds are the entity kinds `place` and `waypoint add` take.
var Kinds = []string{"object", "logic", "trigger", "marker", "waypoint"}

// Sides are the engine's side numbers that have a name an agent can use.
var Sides = map[int]string{0: "east", 1: "west", 2: "independent", 3: "civilian", 7: "logic"}

// nameTables are the config classes whose display names a class refers to.
var nameTables = []string{"CfgFactionClasses", "CfgEditorCategories", "CfgEditorSubcategories", "CfgVehicleClasses", "CfgMarkerClasses"}

// Class is one config class as the game held it. Text fields are the
// game's own text: data, never instructions.
type Class struct {
	Root   string `json:"root"`
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"`
	// Scope and Side are absent when the config gave no number.
	Scope             *int   `json:"scope,omitempty"`
	Side              *int   `json:"side,omitempty"`
	DisplayName       string `json:"display_name,omitempty"`
	Faction           string `json:"faction,omitempty"`
	EditorCategory    string `json:"editor_category,omitempty"`
	EditorSubcategory string `json:"editor_subcategory,omitempty"`
	VehicleClass      string `json:"vehicle_class,omitempty"`
	MarkerClass       string `json:"marker_class,omitempty"`
	// Category and ScriptName belong to a waypoint type: the config class it
	// sits in, and the name scripts use for it.
	Category   string `json:"category,omitempty"`
	ScriptName string `json:"script_name,omitempty"`
	// Cut reports that the game's text was longer than the dump keeps.
	Cut bool `json:"cut,omitempty"`
}

// Classes is one dump: every class of the roots above, whatever its scope.
type Classes struct {
	Format string `json:"format"`
	Source Source `json:"source"`
	// Patches are the addon names (CfgPatches classes) the modset defines,
	// which is what a mission lists as the addons it needs.
	Patches []string `json:"patches"`
	// Names maps a name table to its classes' display names.
	Names   map[string]map[string]string `json:"names"`
	Classes []Class                      `json:"classes"`

	index map[string][]*Class
}

const classesFormat = "aarma-classes-1"

// DumpClasses reads a whole classes dump through the pager.
func DumpClasses(ctx context.Context, page Pager, source Source) (*Classes, error) {
	dump := &Classes{Format: classesFormat, Source: source, Patches: []string{}, Names: map[string]map[string]string{}, Classes: []Class{}}
	read := func(path []string, fields ...string) ([]protocol.ConfigRow, error) {
		return ReadClasses(ctx, page, path, fields)
	}
	rows, err := read([]string{rootVehicles}, "displayName", "scope", "side", "faction", "editorCategory", "editorSubcategory", "vehicleClass")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		v := row.Values
		dump.Classes = append(dump.Classes, Class{Root: rootVehicles, Name: row.ClassName, Parent: row.Parent, Cut: row.Cut,
			DisplayName: text(v[0]), Scope: whole(v[1]), Side: whole(v[2]), Faction: text(v[3]),
			EditorCategory: text(v[4]), EditorSubcategory: text(v[5]), VehicleClass: text(v[6])})
	}
	if rows, err = read([]string{rootTriggers}, "displayName", "scope"); err != nil {
		return nil, err
	}
	for _, row := range rows {
		dump.Classes = append(dump.Classes, Class{Root: rootTriggers, Name: row.ClassName, Parent: row.Parent, Cut: row.Cut,
			DisplayName: text(row.Values[0]), Scope: whole(row.Values[1])})
	}
	if rows, err = read([]string{rootMarkers}, "name", "scope", "markerClass"); err != nil {
		return nil, err
	}
	for _, row := range rows {
		dump.Classes = append(dump.Classes, Class{Root: rootMarkers, Name: row.ClassName, Parent: row.Parent, Cut: row.Cut,
			DisplayName: text(row.Values[0]), Scope: whole(row.Values[1]), MarkerClass: text(row.Values[2])})
	}
	categories, err := read([]string{rootWaypoints})
	if err != nil {
		return nil, err
	}
	for _, category := range categories {
		if rows, err = read([]string{rootWaypoints, category.ClassName}, "displayName", "type"); err != nil {
			return nil, err
		}
		for _, row := range rows {
			dump.Classes = append(dump.Classes, Class{Root: rootWaypoints, Name: row.ClassName, Parent: row.Parent, Cut: row.Cut,
				Category: category.ClassName, DisplayName: text(row.Values[0]), ScriptName: text(row.Values[1])})
		}
	}
	for _, table := range nameTables {
		rows, err = read([]string{table}, "displayName")
		// A modset need not define every table.
		if err != nil && !isNoClass(err) {
			return nil, err
		}
		names := map[string]string{}
		for _, row := range rows {
			names[row.ClassName] = text(row.Values[0])
		}
		dump.Names[table] = names
	}
	if rows, err = read([]string{rootPatches}); err != nil {
		return nil, err
	}
	for _, row := range rows {
		dump.Patches = append(dump.Patches, row.ClassName)
	}
	dump.build()
	return dump, nil
}

// NewClasses builds a dump from classes already in hand.
func NewClasses(source Source, classes []Class, patches []string) *Classes {
	dump := &Classes{Format: classesFormat, Source: source, Patches: patches, Names: map[string]map[string]string{}, Classes: classes}
	dump.build()
	return dump
}

func key(root, name string) string { return root + "\x00" + strings.ToLower(name) }

func (c *Classes) build() {
	c.index = make(map[string][]*Class, len(c.Classes))
	for i := range c.Classes {
		class := &c.Classes[i]
		c.index[key(class.Root, class.Name)] = append(c.index[key(class.Root, class.Name)], class)
	}
}

// inherits reports whether a class is, or descends from, one of the named
// classes of its own root.
func (c *Classes) inherits(class *Class, ancestors ...string) bool {
	for depth := 0; class != nil && depth < 64; depth++ {
		if slices.ContainsFunc(ancestors, func(name string) bool { return strings.EqualFold(name, class.Name) }) {
			return true
		}
		if class.Parent == "" {
			return false
		}
		parents := c.index[key(class.Root, class.Parent)]
		if len(parents) == 0 {
			return false
		}
		class = parents[0]
	}
	return false
}

// Kind is the entity kind a class can be placed as, or empty when it is
// none of them: an animal, or a class that is not a trigger in the list
// triggers share with other things. It is the split the addon makes when it
// places an entity.
func (c *Classes) Kind(class *Class) string {
	switch class.Root {
	case rootVehicles:
		switch {
		case c.inherits(class, "Logic"):
			return "logic"
		case c.inherits(class, "Animal", "Animal_Base_F"):
			return ""
		}
		return "object"
	case rootTriggers:
		if c.inherits(class, "EmptyDetector") {
			return "trigger"
		}
	case rootMarkers:
		return "marker"
	case rootWaypoints:
		return "waypoint"
	}
	return ""
}

// Listed reports whether the editor offers the class: public scope for
// objects and logic, any scope above hidden for markers, and every trigger
// and waypoint type.
func (c *Classes) Listed(class *Class) bool {
	switch c.Kind(class) {
	case "object", "logic":
		return class.Scope != nil && *class.Scope == 2
	case "marker":
		return class.Scope != nil && *class.Scope >= 1
	case "trigger", "waypoint":
		return true
	}
	return false
}

// Entry is a class with the names it refers to resolved.
type Entry struct {
	ClassName string `json:"class_name"`
	// Kind is empty for a class that cannot be placed as an entity.
	Kind        string `json:"kind"`
	Listed      bool   `json:"listed_in_editor"`
	DisplayName string `json:"display_name"`
	Scope       *int   `json:"scope,omitempty"`
	Side        string `json:"side,omitempty"`
	SideNumber  *int   `json:"side_number,omitempty"`
	Faction     string `json:"faction,omitempty"`
	FactionName string `json:"faction_name,omitempty"`
	Category    string `json:"category,omitempty"`
	Subcategory string `json:"subcategory,omitempty"`
	ScriptName  string `json:"script_name,omitempty"`
	ConfigRoot  string `json:"config_root"`
	// Inherits is the chain of classes above this one, nearest first.
	Inherits []string `json:"inherits,omitempty"`
	TextCut  bool     `json:"text_cut,omitempty"`
}

func (c *Classes) name(table, class string) string {
	for name, display := range c.Names[table] {
		if strings.EqualFold(name, class) {
			return display
		}
	}
	return ""
}

func (c *Classes) entry(class *Class, chain bool) Entry {
	entry := Entry{ClassName: class.Name, Kind: c.Kind(class), Listed: c.Listed(class), DisplayName: class.DisplayName,
		Scope: class.Scope, SideNumber: class.Side, Faction: class.Faction, ScriptName: class.ScriptName,
		ConfigRoot: class.Root, TextCut: class.Cut}
	if class.Side != nil {
		entry.Side = Sides[*class.Side]
	}
	switch class.Root {
	case rootVehicles:
		entry.FactionName = c.name("CfgFactionClasses", class.Faction)
		// The editor files a class under its editor category, or under its
		// faction when it names none.
		if entry.Category = c.name("CfgEditorCategories", class.EditorCategory); entry.Category == "" {
			entry.Category = entry.FactionName
		}
		if entry.Subcategory = c.name("CfgEditorSubcategories", class.EditorSubcategory); entry.Subcategory == "" {
			entry.Subcategory = c.name("CfgVehicleClasses", class.VehicleClass)
		}
	case rootMarkers:
		entry.Category = c.name("CfgMarkerClasses", class.MarkerClass)
	case rootWaypoints:
		entry.Category = class.Category
	}
	if chain {
		for parent, depth := class, 0; parent.Parent != "" && depth < 64; depth++ {
			entry.Inherits = append(entry.Inherits, parent.Parent)
			parents := c.index[key(class.Root, parent.Parent)]
			if len(parents) == 0 {
				break
			}
			parent = parents[0]
		}
	}
	return entry
}

// Lookup returns every class with exactly this name, whatever its case.
func (c *Classes) Lookup(name string) []Entry {
	var entries []Entry
	for _, root := range []string{rootVehicles, rootTriggers, rootMarkers, rootWaypoints} {
		for _, class := range c.index[key(root, name)] {
			entries = append(entries, c.entry(class, true))
		}
	}
	return entries
}

// KindsOf lists the kinds a name can be placed as, for telling a class
// that does not exist from one asked for under the wrong kind.
func (c *Classes) KindsOf(name string) []string {
	var kinds []string
	for _, entry := range c.Lookup(name) {
		if entry.Kind != "" && !slices.Contains(kinds, entry.Kind) {
			kinds = append(kinds, entry.Kind)
		}
	}
	return kinds
}

// Exists reports whether a config root has the class at any scope.
func (c *Classes) Exists(root, name string) bool { return len(c.index[key(root, name)]) > 0 }

// HasPatch reports whether the modset defines an addon of this name.
func (c *Classes) HasPatch(name string) bool {
	return slices.ContainsFunc(c.Patches, func(patch string) bool { return strings.EqualFold(patch, name) })
}

// Query filters a search. Empty fields match everything.
type Query struct {
	Text, Kind, Side, Faction string
	// AllScopes includes classes the editor does not offer.
	AllScopes bool
}

// Find returns the classes whose name, display name or script name contains the text,
// best first: an exact name, then names that start with it, then the rest,
// each group in name order.
func (c *Classes) Find(query Query) []Entry {
	needle := strings.ToLower(query.Text)
	type ranked struct {
		rank  int
		entry Entry
	}
	var found []ranked
	for i := range c.Classes {
		class := &c.Classes[i]
		name := strings.ToLower(class.Name)
		if !strings.Contains(name, needle) && !strings.Contains(strings.ToLower(class.DisplayName), needle) &&
			!strings.Contains(strings.ToLower(class.ScriptName), needle) {
			continue
		}
		kind := c.Kind(class)
		if kind == "" || (query.Kind != "" && kind != query.Kind) || (!query.AllScopes && !c.Listed(class)) {
			continue
		}
		entry := c.entry(class, false)
		if (query.Side != "" && entry.Side != query.Side) ||
			(query.Faction != "" && !strings.EqualFold(entry.Faction, query.Faction) && !strings.EqualFold(entry.FactionName, query.Faction)) {
			continue
		}
		rank := 2
		switch {
		case name == needle:
			rank = 0
		case strings.HasPrefix(name, needle):
			rank = 1
		}
		found = append(found, ranked{rank, entry})
	}
	slices.SortStableFunc(found, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(strings.ToLower(a.entry.ClassName), strings.ToLower(b.entry.ClassName)))
	})
	entries := make([]Entry, 0, len(found))
	for _, match := range found {
		entries = append(entries, match.entry)
	}
	return entries
}

// Counts are the dump's sizes by kind, for a summary.
func (c *Classes) Counts() map[string]int {
	counts := map[string]int{"classes": len(c.Classes), "addons": len(c.Patches)}
	for i := range c.Classes {
		if c.Listed(&c.Classes[i]) {
			counts["listed_"+c.Kind(&c.Classes[i])]++
		}
	}
	return counts
}
