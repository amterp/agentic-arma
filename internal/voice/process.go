package voice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// MaxStderrBytes is how much of an engine's stderr is kept for its error.
const MaxStderrBytes = 64 << 10

// Process is one engine run: a program, its arguments, a working directory,
// and what it reads on stdin.
type Process struct {
	Program string
	Args    []string
	Dir     string
	Stdin   []byte
	Timeout time.Duration
}

// Runner starts engine programs. Tests replace it.
type Runner interface {
	Run(ctx context.Context, p Process) (stderr []byte, err error)
}

// ExecRunner runs programs directly, with no shell. Stdout goes to the null
// device, stderr is kept up to MaxStderrBytes, and a non-zero exit is an
// error carrying the stderr.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, p Process) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Program, p.Args...)
	cmd.Dir = p.Dir
	cmd.WaitDelay = time.Second
	if p.Stdin != nil {
		cmd.Stdin = bytes.NewReader(p.Stdin)
	}
	stderr := &cappedBuffer{limit: MaxStderrBytes}
	cmd.Stderr = stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return stderr.Bytes(), fmt.Errorf("%s ran longer than %s", p.Program, p.Timeout)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return stderr.Bytes(), fmt.Errorf("%s exited with code %d: %s", p.Program, exit.ExitCode(), lastLines(stderr.Bytes()))
	}
	return stderr.Bytes(), err
}

// cappedBuffer keeps the first limit bytes and drops the rest, so a program
// that writes without end cannot fill memory.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(data []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(data[:min(len(data), room)])
	}
	return len(data), nil
}

func lastLines(stderr []byte) string {
	lines := bytes.Split(bytes.TrimSpace(stderr), []byte("\n"))
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return string(bytes.Join(lines, []byte(" | ")))
}
