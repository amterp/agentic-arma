package check

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	missionSQM     = "mission.sqm"
	descriptionExt = "description.ext"
)

func (body *config) unique(name string) configEntry {
	var result configEntry
	if body == nil || body.hasDelete {
		return result
	}
	for _, entry := range body.entries {
		if !entry.name.is(wordToken, name) {
			continue
		}
		if result.name.kind != endToken {
			return configEntry{}
		}
		result = entry
	}
	return result
}

func (entry configEntry) plainClass() *config {
	if entry.parent == "" {
		return entry.class
	}
	return nil
}

func (entry configEntry) integer() (int64, bool) {
	if entry.value.kind != numberToken {
		return 0, false
	}
	base := 10
	unsigned := strings.TrimLeft(entry.value.text, "+-")
	if strings.HasPrefix(strings.ToLower(unsigned), "0x") {
		base = 0
	}
	value, err := strconv.ParseInt(entry.value.text, base, 64)
	return value, err == nil
}

func (body *config) classes() []configEntry {
	if body == nil || body.hasDelete {
		return nil
	}
	counts := make(map[string]int, len(body.entries))
	for _, entry := range body.entries {
		counts[strings.ToLower(entry.name.value)]++
	}
	var classes []configEntry
	for _, entry := range body.entries {
		if entry.plainClass() != nil && counts[strings.ToLower(entry.name.value)] == 1 {
			classes = append(classes, entry)
		}
	}
	return classes
}

var entityClassName = regexp.MustCompile(`(?i)^Item[0-9]+$`)

// eachEntity calls visit for every editor entity of the mission's four
// scenarios, parents before children, with the entity's field path.
func eachEntity(body *config, visit func(entity *config, path string)) {
	var walk func(*config, string)
	walk = func(entities *config, prefix string) {
		for _, entity := range entities.classes() {
			if !entityClassName.MatchString(entity.name.value) {
				continue
			}
			path := prefix + "." + entity.name.value
			visit(entity.class, path)
			children := entity.class.unique("Entities")
			walk(children.plainClass(), path+"."+children.name.value)
		}
	}
	for _, name := range []string{"Intro", "Mission", "OutroLoose", "OutroWin"} {
		scenario := body.unique(name)
		entities := scenario.plainClass().unique("Entities")
		walk(entities.plainClass(), scenario.name.value+"."+entities.name.value)
	}
}

func checkEntityIDs(body *config, binary bool) []Finding {
	editor := body.unique("EditorData").plainClass()
	provider := editor.unique("ItemIDProvider").plainClass()
	counter, hasCounter := provider.unique("nextID").integer()

	var findings []Finding
	seen := map[int64]string{}
	eachEntity(body, func(entity *config, entityPath string) {
		id := entity.unique("id")
		value, ok := id.integer()
		if !ok {
			return
		}
		line := id.name.line
		if binary {
			line = 0
		}
		field := entityPath + "." + id.name.value
		if value < 0 || (hasCounter && value >= counter) {
			message := fmt.Sprintf("entity ID %d must be nonnegative", value)
			if hasCounter {
				message = fmt.Sprintf("entity ID %d is outside [0, %d)", value, counter)
			}
			findings = append(findings, structuralFinding("S-ID-RANGE", missionSQM, field, message, line))
		}
		if first, exists := seen[value]; exists {
			message := fmt.Sprintf("entity ID %d is already used by %s", value, first)
			findings = append(findings, structuralFinding("S-ID-DUPLICATE", missionSQM, field, message, line))
		} else {
			seen[value] = field
		}
	})
	return findings
}

func checkFunctionFiles(body *config, files map[string]bool) []Finding {
	functions := body.unique("CfgFunctions")
	var findings []Finding
	var visit func(configEntry, string, int)
	visit = func(entry configEntry, prefix string, depth int) {
		body := entry.plainClass()
		if body == nil || body.hasDelete {
			return
		}
		field := prefix + entry.name.value
		if depth == 3 {
			file := body.unique("file")
			if script, local := missionScriptPath(file.value); local && !files[script] {
				message := fmt.Sprintf("mission script %s is missing", file.value.text)
				findings = append(findings, structuralFinding("S-SCRIPT-MISSING", descriptionExt, field+"."+file.name.value, message, file.name.line))
			}
			return
		}
		if depth == 2 && body.unique("requiredAddons").name.kind != endToken {
			return
		}
		for _, child := range body.classes() {
			visit(child, field+".", depth+1)
		}
	}
	visit(functions, "", 0)
	return findings
}

var scriptPathComponent = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_. -]*$`)

func missionScriptPath(value configValue) (string, bool) {
	if value.kind != stringToken {
		return "", false
	}
	file := strings.ToLower(strings.ReplaceAll(value.text, `\`, "/"))
	file = strings.TrimPrefix(file, "./")
	if path.Ext(file) != ".sqf" {
		return "", false
	}
	for component := range strings.SplitSeq(file, "/") {
		if !scriptPathComponent.MatchString(component) || strings.HasSuffix(component, ".") ||
			strings.HasSuffix(component, " ") {
			return "", false
		}
	}
	return file, true
}

func structuralFinding(code, file, field, message string, line int) Finding {
	return Finding{
		Structural: true, Code: code, Severity: "error", File: file,
		Field: field, Message: message, Line: line,
	}
}

func configFinding(file string, problem *configError, binary bool) Finding {
	line := problem.line
	if binary {
		line = 0
	}
	code := "S-CONFIG-SYNTAX"
	if problem.directive {
		code = "S-CONFIG-PREPROCESSING"
	}
	finding := structuralFinding(code, file, "", problem.message, line)
	finding.Incomplete = true
	return finding
}
