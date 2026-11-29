package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func LintScript(ctx context.Context, runner Runner, script string) ([]Finding, error) {
	findings, err := LintScripts(ctx, runner, []string{script})
	if err != nil {
		return nil, err
	}
	return findings[0], nil
}

// LintScripts checks each script for undefined local variables in one HEMTT
// run and returns the findings of each, in the order given. Each script is
// its own file, so a local defined in one is undefined in another, as it
// is when each is sent to the game on its own.
func LintScripts(ctx context.Context, runner Runner, scripts []string) ([][]Finding, error) {
	if runner == nil {
		return nil, ErrMissingHEMTT
	}
	project, err := os.MkdirTemp("", "aarma-lint-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(project)
	source, err := stageProject(project)
	if err != nil {
		return nil, err
	}
	indexes := map[string]int{}
	for i, script := range scripts {
		if !strings.HasSuffix(script, "\n") {
			script += "\n"
		}
		filename := "exec.sqf"
		if i > 0 {
			filename = fmt.Sprintf("exec_%d.sqf", i+1)
		}
		indexes[filename] = i
		if err := os.WriteFile(filepath.Join(source, filename), []byte(script), 0o600); err != nil {
			return nil, err
		}
	}
	result, err := runner.Run(ctx, project, "check", "--no-color")
	if err != nil {
		return nil, err
	}
	undefined := make([][]Finding, len(scripts))
	for _, finding := range readFindings(project, result, nil, false) {
		if i, staged := indexes[finding.File]; staged && finding.Code == "L-S13" && !finding.Incomplete {
			undefined[i] = append(undefined[i], finding)
			continue
		}
		if finding.Incomplete || finding.Severity == "error" {
			return nil, fmt.Errorf("HEMTT could not check the script: %s", finding.Message)
		}
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("HEMTT exited with status %d", result.ExitCode)
	}
	if count := compiledFiles.FindStringSubmatch(result.Stdout); count == nil || count[1] != strconv.Itoa(len(scripts)) {
		if len(scripts) > 1 {
			return nil, fmt.Errorf("HEMTT did not report compiling all %d staged scripts", len(scripts))
		}
		return nil, fmt.Errorf("HEMTT did not report compiling the staged script")
	}
	return undefined, nil
}
