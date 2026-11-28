package check

import (
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Finding struct {
	Code       string
	Severity   string
	Message    string
	File       string
	Line       int
	Column     int
	Field      string
	FieldLine  int
	Incomplete bool
	Structural bool
}

var (
	diagnosticHeading  = regexp.MustCompile(`^(error|warning|help|note)(?:\[([A-Z0-9-]+)\])?: (.+)$`)
	diagnosticLocation = regexp.MustCompile(`^\s*[┌├]─ (.+):([1-9][0-9]*):([1-9][0-9]*)$`)
)

func readFindings(project string, result ProcessResult, fields map[string]embeddedScript, binary bool) []Finding {
	var findings []Finding
	var current *Finding
	for line := range strings.SplitSeq(result.Stderr, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if heading := diagnosticHeading.FindStringSubmatch(line); heading != nil {
			findings = append(findings, Finding{Severity: heading[1], Code: heading[2], Message: heading[3]})
			current = &findings[len(findings)-1]
			continue
		}
		if current == nil || current.File != "" {
			continue
		}
		position := diagnosticLocation.FindStringSubmatch(line)
		if position == nil {
			continue
		}
		file := sourcePath(project, position[1])
		if file == "" {
			continue
		}
		current.File = file
		current.Line, _ = strconv.Atoi(position[2])
		current.Column, _ = strconv.Atoi(position[3])
		if field, ok := fields[file]; ok {
			current.File = "mission.sqm"
			current.Field = field.field
			if !binary {
				current.FieldLine = field.line
			}
		}
	}
	kept := findings[:0]
	for _, finding := range findings {
		if strings.HasPrefix(finding.Code, "L-S") && finding.File != "" {
			kept = append(kept, finding)
			continue
		}
		if finding.Severity == "error" || strings.HasPrefix(finding.Code, "L-S") {
			finding.Incomplete = true
			kept = append(kept, finding)
		}
	}
	return kept
}

func sourcePath(project, location string) string {
	location = strings.ReplaceAll(location, `\`, "/")
	root := filepath.ToSlash(project) + "/"
	location = strings.TrimPrefix(location, root)
	location = strings.TrimPrefix(location, "/")
	file, ok := strings.CutPrefix(location, "addons/mission/source/")
	if !ok || file == "." || !filepath.IsLocal(filepath.FromSlash(file)) || path.Clean(file) != file {
		return ""
	}
	return file
}
