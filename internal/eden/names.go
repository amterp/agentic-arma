package eden

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/gamedata"
)

// sections maps an Eden kind to the class under Cfg3DEN that defines its
// attributes.
var sections = map[string]string{"object": "Object", "group": "Group", "trigger": "Trigger", "waypoint": "Waypoint",
	"logic": "Logic", "marker": "Marker", "comment": "Comment"}

// Name is one attribute the loaded game defines, under the name the
// editor's commands take, with the category the editor shows it in.
type Name struct {
	Attribute, Category string
}

// AttributeNames reads from the game's config the attributes the editor
// defines for a kind of entity and, for a logic entity, the ones its own
// class adds. The command name of an attribute is its data entry, or its
// property entry where it has no data entry.
func AttributeNames(ctx context.Context, page gamedata.Pager, kind, className string) ([]Name, error) {
	section, known := sections[kind]
	if !known {
		return nil, nil
	}
	var names []Name
	add := func(rows []protocol.ConfigRow, category string) {
		for _, row := range rows {
			for _, value := range row.Values {
				seen := slices.ContainsFunc(names, func(name Name) bool { return strings.EqualFold(name.Attribute, value.Text) })
				if value.Kind == "s" && value.Text != "" {
					if !seen {
						names = append(names, Name{value.Text, category})
					}
					break
				}
			}
		}
	}
	base := []string{"Cfg3DEN", section, "AttributeCategories"}
	categories, err := gamedata.ReadClasses(ctx, page, base, nil)
	if err != nil && !errors.Is(err, gamedata.ErrNoClass) {
		return nil, err
	}
	for _, category := range categories {
		rows, err := gamedata.ReadClasses(ctx, page, append(slices.Clone(base), category.ClassName, "Attributes"), []string{"data", "property"})
		if errors.Is(err, gamedata.ErrNoClass) {
			continue
		}
		if err != nil {
			return nil, err
		}
		add(rows, category.ClassName)
	}
	if kind == "logic" && className != "" {
		rows, err := gamedata.ReadClasses(ctx, page, []string{"CfgVehicles", className, "Attributes"}, []string{"property"})
		if err != nil && !errors.Is(err, gamedata.ErrNoClass) {
			return nil, err
		}
		add(rows, className)
		// The editor holds each of a module's older Arguments under the
		// module's class name, an underscore and the argument's.
		if rows, err = gamedata.ReadClasses(ctx, page, []string{"CfgVehicles", className, "Arguments"}, nil); err != nil && !errors.Is(err, gamedata.ErrNoClass) {
			return nil, err
		}
		for _, row := range rows {
			attribute := className + "_" + row.ClassName
			if !slices.ContainsFunc(names, func(name Name) bool { return strings.EqualFold(name.Attribute, attribute) }) {
				names = append(names, Name{attribute, className})
			}
		}
	}
	return names, nil
}
