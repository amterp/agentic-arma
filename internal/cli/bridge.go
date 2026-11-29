package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/ra"
)

const exitIndeterminate = 4

type liveCommand struct {
	used    *bool
	pid     *int64
	timeout *string
	script  *string
	lint    *bool
}

func registerLive(root *ra.Cmd, stdout io.Writer, op protocol.Operation, description string) liveCommand {
	cmd := newCommand(op.Capability, description, stdout)
	command := liveCommand{
		used: must(root.RegisterCmd(cmd)),
		pid: must(ra.NewInt64("pid").SetOptional(true).SetFlagOnly(true).
			SetMin(1, true).SetMax(1<<32-1, true).SetUsage("Arma 3 process ID.").Register(cmd)),
		timeout: must(ra.NewString("timeout").SetDefault("5s").SetFlagOnly(true).
			SetUsage("Time allowed for the command, with units.").Register(cmd)),
	}
	if op.Name == protocol.Exec.Name {
		command.script = must(ra.NewString("script").SetUsage("SQF expression. Use --script=- to read stdin.").Register(cmd))
		command.lint = registerScriptLint(cmd)
	}
	return command
}

func (c liveCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	op := "status"
	minTimeout := client.MinStatusTimeout
	if c.script != nil {
		op = "exec"
		minTimeout = client.MinExecTimeout
	}
	duration, err := time.ParseDuration(*c.timeout)
	if err == nil {
		err = client.ValidateTimeout(duration, minTimeout)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: invalid --timeout: %q\n", name, op, err.Error())
		return exitUsage
	}
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	target := client.Target{PID: uint32(*c.pid), Timeout: duration}
	if c.script == nil {
		status, err := bridge.Status(ctx, target)
		if err != nil {
			return liveError(stderr, op, err)
		}
		if err := json.NewEncoder(stdout).Encode(status); err != nil {
			return liveError(stderr, op, err)
		}
		return 0
	}
	script, err := readScript(*c.script, deps.Stdin)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %q\n", name, op, err.Error())
		return exitUsage
	}
	if *c.lint {
		now := bridge.Clock.Now
		deadline := now().Add(duration)
		liveCtx, cancel := context.WithTimeout(ctx, deadline.Sub(now()))
		defer cancel()
		ctx = liveCtx
		remaining, code := lintBeforeExec(ctx, stdout, stderr, op, deps.HEMTT, script, now, deadline)
		if code != 0 {
			return code
		}
		target.Timeout = remaining
	}
	reply, err := bridge.Exec(ctx, target, script)
	if err != nil {
		if errors.Is(err, client.ErrEncodedScriptSize) {
			fmt.Fprintf(stderr, "%s %s: %q\n", name, op, err.Error())
			return exitUsage
		}
		var unknown *client.Indeterminate
		if errors.As(err, &unknown) {
			outcome := struct {
				ID      string `json:"id"`
				Outcome string `json:"outcome"`
				Message string `json:"message"`
			}{unknown.ID, "indeterminate", unknown.Error()}
			if err := json.NewEncoder(stdout).Encode(outcome); err != nil {
				fmt.Fprintf(stderr, "%s exec: indeterminate request %q: %q\n", name, unknown.ID, err.Error())
			}
			return exitIndeterminate
		}
		return liveError(stderr, op, err)
	}
	if err := json.NewEncoder(stdout).Encode(displayExec(reply)); err != nil {
		fmt.Fprintf(stderr, "%s exec: could not display result for request %q: %q\n", name, reply.ID, err.Error())
		return exitIncomplete
	}
	if reply.Outcome == protocol.Rejected || reply.Outcome == protocol.Aborted || reply.ScriptError == protocol.ErrorsObserved {
		return 1
	}
	if reply.Outcome == protocol.ResultTooLarge {
		return exitIncomplete
	}
	return 0
}

type execOutput struct {
	protocol.ExecReply
	Errors    []protocol.ScriptError `json:"errors"`
	ErrorNote string                 `json:"error_note,omitempty"`
}

func displayExec(reply protocol.ExecReply) execOutput {
	output := execOutput{ExecReply: reply, Errors: reply.Errors}
	if output.Errors == nil {
		output.Errors = []protocol.ScriptError{}
	}
	switch {
	case reply.Outcome == protocol.Aborted:
		output.ErrorNote = "The abort error window stays open until a later frame detects the abort and may include unrelated errors. An empty error list does not establish success."
	case reply.Outcome == protocol.Completed && reply.SQFType == "nil" && reply.ScriptError != protocol.ErrorsObserved:
		output.ErrorNote = "SQF returned nil. " + undefinedVariableNote
	case reply.Outcome != protocol.Rejected && len(reply.Errors) == 0:
		output.ErrorNote = "An empty error list does not establish success. An undefined variable in unscheduled SQF can produce no error event."
	}
	return output
}

func liveError(stderr io.Writer, op string, err error) int {
	fmt.Fprintf(stderr, "%s %s: %q\n", name, op, err.Error())
	return exitIncomplete
}

func readScript(argument string, stdin io.Reader) (string, error) {
	if argument == "-" {
		if stdin == nil {
			return "", errors.New("stdin is unavailable")
		}
		body, err := io.ReadAll(io.LimitReader(stdin, transport.MaxBodyBytes+1))
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		argument = string(body)
	}
	switch {
	case strings.TrimSpace(argument) == "":
		return "", errors.New("SQF script is empty")
	case len(argument) > transport.MaxBodyBytes:
		return "", transport.ErrFrameSize
	case !utf8.ValidString(argument) || strings.ContainsRune(argument, 0):
		return "", transport.ErrFrameText
	default:
		return argument, nil
	}
}
