package check

import (
	"fmt"
	"strings"
)

type embeddedScript struct {
	field string
	code  string
	line  int
}

func extractScripts(body *config) ([]embeddedScript, error) {
	var scripts []embeddedScript
	var visit func(*config, string, bool) error
	visit = func(body *config, prefix string, trigger bool) error {
		for _, entry := range body.entries {
			if entry.name.is(wordToken, "dataType") && entry.value.kind == stringToken && strings.EqualFold(entry.value.text, "Trigger") {
				trigger = true
				break
			}
		}
		for _, entry := range body.entries {
			field := prefix + entry.name.value
			if entry.class != nil {
				if err := visit(entry.class, field+".", trigger || strings.EqualFold(entry.name.value, "Sensors")); err != nil {
					return err
				}
				continue
			}
			if entry.value.kind == endToken {
				continue
			}
			switch strings.ToLower(entry.name.value) {
			case "condition", "onactivation", "ondeactivation":
				if !trigger {
					continue
				}
			case "init", "expcond", "expactiv", "expdesactiv":
			default:
				continue
			}
			if entry.value.kind != stringToken {
				return fmt.Errorf("mission.sqm:%d %s must be a string for offline checking", entry.name.line, entry.name.value)
			}
			if strings.TrimSpace(entry.value.text) != "" {
				scripts = append(scripts, embeddedScript{field: field, code: entry.value.text, line: entry.name.line})
			}
		}
		return nil
	}
	err := visit(body, "", false)
	return scripts, err
}
