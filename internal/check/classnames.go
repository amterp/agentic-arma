package check

import (
	"fmt"
	"strings"
)

// ClassCatalog answers from a dump of one modset's classes.
type ClassCatalog interface {
	// Exists reports whether a config root has the class, at any scope and
	// in any case.
	Exists(root, name string) bool
	// HasPatch reports whether the modset defines an addon of this name.
	HasPatch(name string) bool
}

// ClassNameCoverage says which entities the class name rule looks at, for
// output that must not read as a check of every class name in a mission.
const ClassNameCoverage = "the types of objects, logic entities and icon markers. Not checked: triggers, waypoints, area markers, and class names inside scripts and attributes"

// classRoots maps an entity's data type to the config root its type names.
var classRoots = map[string]string{"object": "CfgVehicles", "logic": "CfgVehicles", "marker": "CfgMarkers"}

const maxNamedAddons = 5

func checkClassNames(body *config, binary bool, classes ClassCatalog) []Finding {
	line := func(entry configEntry) int {
		if binary {
			return 0
		}
		return entry.name.line
	}
	// A mission lists the addons it was saved with. One the dump lacks means
	// the dump is of another modset, where a missing class proves nothing.
	addons := body.unique("addons")
	var missing []string
	for _, addon := range addons.value.strings {
		if !classes.HasPatch(addon) {
			missing = append(missing, fmt.Sprintf("%q", addon))
		}
	}
	if len(missing) > 0 {
		named := missing[:min(len(missing), maxNamedAddons)]
		more := ""
		if len(missing) > len(named) {
			more = fmt.Sprintf(" and %d more", len(missing)-len(named))
		}
		finding := structuralFinding("S-CLASS-MODSET", missionSQM, addons.name.value, fmt.Sprintf(
			"the mission needs addons the dumped modset does not have: %s%s. Class names were not checked. Dump the classes of the modset the mission is built for",
			strings.Join(named, ", "), more), line(addons))
		finding.Incomplete = true
		return []Finding{finding}
	}
	var findings []Finding
	eachEntity(body, func(entity *config, path string) {
		dataType := strings.ToLower(entity.unique("dataType").value.text)
		root, checked := classRoots[dataType]
		class := entity.unique("type")
		if !checked || class.value.kind != stringToken || class.value.text == "" {
			return
		}
		// An area marker's type is its shape, which is not a config class.
		markerType := entity.unique("markerType")
		if dataType == "marker" && markerType.name.kind != endToken && !strings.EqualFold(markerType.value.text, "ICON") {
			return
		}
		if !classes.Exists(root, class.value.text) {
			findings = append(findings, structuralFinding("S-CLASS-UNKNOWN", missionSQM, path+"."+class.name.value,
				fmt.Sprintf("%s of the dumped modset has no class %q", root, class.value.text), line(class)))
		}
	})
	return findings
}
