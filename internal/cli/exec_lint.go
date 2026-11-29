package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/ra"
)

const undefinedVariableNote = "An undefined variable can return nil without a script error. --lint checks local variables only."

func registerScriptLint(cmd *ra.Cmd) *bool {
	return must(ra.NewBool("lint").SetFlagOnly(true).
		SetUsage("Check for undefined local variables with HEMTT before sending the script.").Register(cmd))
}

type scriptLintFinding struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
}

type scriptLintResult struct {
	Outcome  string              `json:"outcome"`
	Sent     bool                `json:"sent"`
	Polls    *int                `json:"polls,omitempty"`
	Findings []scriptLintFinding `json:"findings,omitempty"`
	Message  string              `json:"message,omitempty"`
}

func lintBeforeExec(ctx context.Context, stdout, stderr io.Writer, command string, runner check.Runner,
	script string, now func() time.Time, deadline time.Time) (time.Duration, int) {
	lintCtx, cancel := context.WithTimeout(ctx, deadline.Sub(now()))
	defer cancel()
	fmt.Fprintln(stderr, "HEMTT may download its own reference data.")
	findings, err := check.LintScript(lintCtx, runner, script)
	output := scriptLintResult{Outcome: "lint_incomplete", Sent: false}
	if command == "wait" {
		output.Polls = new(int)
	}
	code := exitIncomplete
	remaining := deadline.Sub(now())
	switch {
	case lintCtx.Err() != nil:
		output.Message = "The lint preflight stopped: " + lintCtx.Err().Error()
	case err != nil:
		output.Message = err.Error()
	case len(findings) > 0:
		output.Outcome = "lint_failed"
		code = exitFailed
		for _, finding := range findings {
			output.Findings = append(output.Findings, scriptLintFinding{
				Code: finding.Code, Message: finding.Message, Line: finding.Line, Column: finding.Column,
			})
		}
	case remaining < client.MinExecTimeout:
		output.Message = "The lint preflight left too little time to run the script."
	default:
		return remaining, 0
	}
	if !printJSON(stdout, stderr, command, output) {
		return 0, exitIncomplete
	}
	return 0, code
}
