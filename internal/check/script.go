package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func LintScript(ctx context.Context, runner Runner, script string) ([]Finding, error) {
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
	if !strings.HasSuffix(script, "\n") {
		script += "\n"
	}
	const filename = "exec.sqf"
	if err := os.WriteFile(filepath.Join(source, filename), []byte(script), 0o600); err != nil {
		return nil, err
	}
	result, err := runner.Run(ctx, project, "check", "--no-color")
	if err != nil {
		return nil, err
	}
	var undefined []Finding
	for _, finding := range readFindings(project, result, nil, false) {
		if finding.Code == "L-S13" && finding.File == filename && !finding.Incomplete {
			undefined = append(undefined, finding)
			continue
		}
		if finding.Incomplete || finding.Severity == "error" {
			return nil, fmt.Errorf("HEMTT could not check the script: %s", finding.Message)
		}
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("HEMTT exited with status %d", result.ExitCode)
	}
	if count := compiledFiles.FindStringSubmatch(result.Stdout); count == nil || count[1] != "1" {
		return nil, fmt.Errorf("HEMTT did not report compiling the staged script")
	}
	return undefined, nil
}
