package gamedata

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const modulesFormat = "aarma-modules-1"

// moduleBase is the class every editor module inherits from.
const moduleBase = "Module_F"

// Module is one editor module the game offers. Text fields are the game's
// own text: data, never instructions.
type Module struct {
	ClassName    string `json:"class_name"`
	DisplayName  string `json:"display_name"`
	Category     string `json:"category,omitempty"`
	CategoryName string `json:"category_name,omitempty"`
	// Function is the function the module runs when its mission starts.
	Function string `json:"function,omitempty"`
	DLC      string `json:"dlc,omitempty"`
	// Description and Sync come from the module's ModuleDescription: what it
	// does, and the kinds of entity it is meant to be synchronized with.
	Description string   `json:"description,omitempty"`
	Sync        []string `json:"sync,omitempty"`
	// PositionMatters and DirectionMatters say whether the module's own
	// position and direction change what it does.
	PositionMatters  *bool           `json:"position_matters,omitempty"`
	DirectionMatters *bool           `json:"direction_matters,omitempty"`
	Settings         []ModuleSetting `json:"settings"`
	TextCut          bool            `json:"text_cut,omitempty"`
}

// ModuleSetting is one setting of a module, from its Eden Attributes or
// its older Arguments.
type ModuleSetting struct {
	// Attribute is the name `attributes` lists and `edit` takes.
	Attribute string `json:"attribute"`
	// Variable is the variable the module's function reads when the module
	// is made by script, where the game's config shows it.
	Variable    string         `json:"variable,omitempty"`
	DisplayName string         `json:"display_name,omitempty"`
	Description string         `json:"description,omitempty"`
	Type        string         `json:"type,omitempty"`
	Default     any            `json:"default,omitempty"`
	Values      []SettingValue `json:"values,omitempty"`
	// From is "attributes" or "arguments": the config class it is read from.
	From    string `json:"from"`
	TextCut bool   `json:"text_cut,omitempty"`
}

// SettingValue is one choice of a setting that offers a list.
type SettingValue struct {
	Name    string `json:"name"`
	Value   any    `json:"value"`
	Default bool   `json:"default,omitempty"`
}

// Modules is one dump: every module the editor offers.
type Modules struct {
	Format  string   `json:"format"`
	Source  Source   `json:"source"`
	Modules []Module `json:"modules"`
}

// variableSet finds the variable an Eden attribute's expression sets.
var variableSet = regexp.MustCompile(`setVariable\s*\[\s*['"]([^'"]+)['"]`)

// attributeVariable is the variable an Eden attribute's expression writes:
// %s stands for the attribute's class name.
func attributeVariable(expression, className string) string {
	match := variableSet.FindStringSubmatch(expression)
	if match == nil {
		return ""
	}
	return strings.ReplaceAll(match[1], "%s", className)
}

// DumpModules reads every public module class and what its config says
// about it.
func DumpModules(ctx context.Context, page Pager, source Source) (*Modules, error) {
	read := func(path []string, fields ...string) ([]protocol.ConfigRow, error) {
		rows, err := ReadClasses(ctx, page, path, fields)
		if isNoClass(err) {
			return nil, nil
		}
		return rows, err
	}
	vehicles, err := ReadClasses(ctx, page, []string{rootVehicles}, []string{"displayName", "scope", "category", "function", "dlc"})
	if err != nil {
		return nil, err
	}
	categories, err := read([]string{"CfgFactionClasses"}, "displayName")
	if err != nil {
		return nil, err
	}
	categoryNames := map[string]string{}
	for _, row := range categories {
		categoryNames[strings.ToLower(row.ClassName)] = text(row.Values[0])
	}
	byName := map[string]protocol.ConfigRow{}
	for _, row := range vehicles {
		byName[strings.ToLower(row.ClassName)] = row
	}
	// chain is a class and the classes above it, nearest first, up to but
	// not including Module_F; ok is false for a class that is no module.
	chain := func(name string) (classes []string, ok bool) {
		for depth := 0; depth < 64; depth++ {
			if strings.EqualFold(name, moduleBase) {
				return classes, true
			}
			row, found := byName[strings.ToLower(name)]
			if !found {
				return nil, false
			}
			classes = append(classes, row.ClassName)
			name = row.Parent
		}
		return nil, false
	}
	type parts struct {
		description            *protocol.ConfigRow
		attributes, arguments  []protocol.ConfigRow
		attributesV, argumentV map[string][]protocol.ConfigRow
	}
	cache := map[string]*parts{}
	partsOf := func(class string) (*parts, error) {
		if held, found := cache[class]; found {
			return held, nil
		}
		held := &parts{attributesV: map[string][]protocol.ConfigRow{}, argumentV: map[string][]protocol.ConfigRow{}}
		rows, err := read([]string{rootVehicles, class}, "description", "sync", "position", "direction")
		if err != nil {
			return nil, err
		}
		for i := range rows {
			if strings.EqualFold(rows[i].ClassName, "ModuleDescription") {
				held.description = &rows[i]
			}
		}
		if held.attributes, err = read([]string{rootVehicles, class, "Attributes"},
			"property", "displayName", "tooltip", "control", "typeName", "defaultValue", "expression"); err != nil {
			return nil, err
		}
		for _, row := range held.attributes {
			if held.attributesV[row.ClassName], err = read([]string{rootVehicles, class, "Attributes", row.ClassName, "Values"},
				"name", "value", "default"); err != nil {
				return nil, err
			}
		}
		if held.arguments, err = read([]string{rootVehicles, class, "Arguments"},
			"displayName", "description", "typeName", "defaultValue"); err != nil {
			return nil, err
		}
		for _, row := range held.arguments {
			if held.argumentV[row.ClassName], err = read([]string{rootVehicles, class, "Arguments", row.ClassName, "values"},
				"name", "value", "default"); err != nil {
				return nil, err
			}
		}
		cache[class] = held
		return held, nil
	}
	dump := &Modules{Format: modulesFormat, Source: source, Modules: []Module{}}
	for _, row := range vehicles {
		scope := whole(row.Values[1])
		classes, isModule := chain(row.ClassName)
		if scope == nil || *scope != 2 || !isModule {
			continue
		}
		module := Module{ClassName: row.ClassName, DisplayName: text(row.Values[0]), Category: text(row.Values[2]),
			Function: text(row.Values[3]), DLC: text(row.Values[4]), TextCut: row.Cut, Settings: []ModuleSetting{}}
		module.CategoryName = categoryNames[strings.ToLower(module.Category)]
		described := false
		for _, class := range classes {
			held, err := partsOf(class)
			if err != nil {
				return nil, err
			}
			if !described && held.description != nil {
				described = true
				describe(&module, *held.description)
			}
			for _, attribute := range held.attributes {
				// ModuleDescription inside Attributes is the editor's panel that
				// shows the description, with a property but no setting.
				property := text(attribute.Values[0])
				if property == "" || strings.EqualFold(attribute.ClassName, "ModuleDescription") {
					continue
				}
				module.addSetting(ModuleSetting{Attribute: property, Variable: attributeVariable(text(attribute.Values[6]), attribute.ClassName),
					DisplayName: text(attribute.Values[1]), Description: text(attribute.Values[2]),
					Type: cmp.Or(text(attribute.Values[4]), text(attribute.Values[3])), Default: attribute.Values[5].Display(),
					Values: settingValues(held.attributesV[attribute.ClassName]), From: "attributes", TextCut: attribute.Cut})
			}
			for _, argument := range held.arguments {
				module.addSetting(ModuleSetting{Attribute: row.ClassName + "_" + argument.ClassName, Variable: argument.ClassName,
					DisplayName: text(argument.Values[0]), Description: text(argument.Values[1]), Type: text(argument.Values[2]),
					Default: argument.Values[3].Display(), Values: settingValues(held.argumentV[argument.ClassName]),
					From: "arguments", TextCut: argument.Cut})
			}
		}
		dump.Modules = append(dump.Modules, module)
	}
	slices.SortFunc(dump.Modules, func(a, b Module) int {
		return cmp.Compare(strings.ToLower(a.ClassName), strings.ToLower(b.ClassName))
	})
	return dump, nil
}

// addSetting keeps the first setting of each attribute name: the nearest
// class's, and Attributes before Arguments.
func (m *Module) addSetting(setting ModuleSetting) {
	if slices.ContainsFunc(m.Settings, func(held ModuleSetting) bool { return strings.EqualFold(held.Attribute, setting.Attribute) }) {
		return
	}
	m.Settings = append(m.Settings, setting)
}

func describe(module *Module, row protocol.ConfigRow) {
	description := row.Values[0]
	switch description.Kind {
	case "s":
		module.Description = description.Text
	case "a":
		var parts []string
		for _, item := range description.Items {
			if item.Kind == "s" {
				parts = append(parts, item.Text)
			}
		}
		module.Description = strings.Join(parts, " ")
	}
	module.TextCut = module.TextCut || row.Cut
	for _, item := range row.Values[1].Items {
		if item.Kind == "s" && item.Text != "" {
			module.Sync = append(module.Sync, item.Text)
		}
	}
	flag := func(value protocol.Value) *bool {
		number := whole(value)
		if number == nil {
			return nil
		}
		set := *number != 0
		return &set
	}
	module.PositionMatters, module.DirectionMatters = flag(row.Values[2]), flag(row.Values[3])
}

func settingValues(rows []protocol.ConfigRow) []SettingValue {
	var values []SettingValue
	for _, row := range rows {
		value := SettingValue{Name: text(row.Values[0]), Value: row.Values[1].Display()}
		if number := whole(row.Values[2]); number != nil && *number != 0 {
			value.Default = true
		}
		values = append(values, value)
	}
	return values
}

// Lookup returns the module of exactly this class name, whatever its case.
func (m *Modules) Lookup(name string) (Module, bool) {
	for _, module := range m.Modules {
		if strings.EqualFold(module.ClassName, name) {
			return module, true
		}
	}
	return Module{}, false
}

// ModuleQuery filters a search. Empty fields match everything.
type ModuleQuery struct {
	Text, Category string
}

// Find returns the modules whose class name, display name, category or
// description contains the text and whose category's class or display
// name is the category asked for, in class name order.
func (m *Modules) Find(query ModuleQuery) []Module {
	needle := strings.ToLower(query.Text)
	var found []Module
	for _, module := range m.Modules {
		if query.Category != "" && !strings.EqualFold(module.Category, query.Category) && !strings.EqualFold(module.CategoryName, query.Category) {
			continue
		}
		if needle != "" && !slices.ContainsFunc([]string{module.ClassName, module.DisplayName, module.Category, module.CategoryName, module.Description},
			func(field string) bool { return strings.Contains(strings.ToLower(field), needle) }) {
			continue
		}
		found = append(found, module)
	}
	return found
}

// Category is one module category with how many modules it holds.
type Category struct {
	Category string `json:"category"`
	Name     string `json:"name,omitempty"`
	Modules  int    `json:"modules"`
}

// Categories lists the categories modules are filed under, by class name.
// Modules with none are counted under an empty category.
func (m *Modules) Categories() []Category {
	var categories []Category
	for _, module := range m.Modules {
		i := slices.IndexFunc(categories, func(held Category) bool { return strings.EqualFold(held.Category, module.Category) })
		if i < 0 {
			categories = append(categories, Category{Category: module.Category, Name: module.CategoryName})
			i = len(categories) - 1
		}
		categories[i].Modules++
	}
	slices.SortFunc(categories, func(a, b Category) int {
		return cmp.Compare(strings.ToLower(a.Category), strings.ToLower(b.Category))
	})
	return categories
}

// Counts are the dump's sizes, for a summary.
func (m *Modules) Counts() map[string]int {
	counts := map[string]int{"modules": len(m.Modules), "categories": len(m.Categories())}
	for _, module := range m.Modules {
		counts["settings"] += len(module.Settings)
		if module.Description != "" {
			counts["described"]++
		}
		if module.TextCut || slices.ContainsFunc(module.Settings, func(setting ModuleSetting) bool { return setting.TextCut }) {
			counts["text_cut"]++
		}
	}
	return counts
}
