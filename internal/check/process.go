package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

const maxToolOutput = 16 << 20

var ErrMissingHEMTT = errors.New("HEMTT is required. Install hemtt and put it on PATH")

type ProcessResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

type Runner interface {
	Run(ctx context.Context, dir string, args ...string) (ProcessResult, error)
}

type HEMTT struct{}

func (HEMTT) Run(ctx context.Context, dir string, args ...string) (ProcessResult, error) {
	program, err := exec.LookPath("hemtt")
	if errors.Is(err, exec.ErrNotFound) {
		return ProcessResult{}, ErrMissingHEMTT
	}
	if err != nil {
		return ProcessResult{}, fmt.Errorf("find HEMTT: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	stdout, stderr := &limitedBuffer{}, &limitedBuffer{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return ProcessResult{}, fmt.Errorf("HEMTT: %w", ctx.Err())
	}
	if stdout.truncated || stderr.truncated {
		return ProcessResult{}, fmt.Errorf("HEMTT output exceeded %d bytes", maxToolOutput)
	}
	result := ProcessResult{Stdout: stdout.data.String(), Stderr: stderr.data.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	if err != nil {
		return ProcessResult{}, fmt.Errorf("run HEMTT: %w", err)
	}
	return result, nil
}

type limitedBuffer struct {
	data      bytes.Buffer
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), maxToolOutput-b.data.Len())
	b.truncated = b.truncated || n < len(p)
	_, _ = b.data.Write(p[:n])
	return len(p), nil
}
