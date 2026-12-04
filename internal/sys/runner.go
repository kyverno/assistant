// Package sys runs the host tools kai drives (docker, openshell, gh). Everything goes through Runner so tests can fake it.
package sys

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
)

// Runner runs host commands.
type Runner interface {
	LookPath(name string) (string, error)
	// Output runs a command and returns its trimmed standard output.
	Output(ctx context.Context, name string, args ...string) (string, error)
	// Stream runs a command and passes its standard output to read while it runs, for output too large to buffer.
	// Its standard error goes to stderr. It returns read's error joined with the command's.
	Stream(ctx context.Context, read func(io.Reader) error, stderr io.Writer, name string, args ...string) error
}

// Exec runs real commands.
type Exec struct{}

func (Exec) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (Exec) Output(ctx context.Context, name string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil && errb.Len() > 0 {
		return strings.TrimSpace(out.String()), &Error{Err: err, Stderr: strings.TrimSpace(errb.String())}
	}
	return strings.TrimSpace(out.String()), err
}

func (Exec) Stream(ctx context.Context, read func(io.Reader) error, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	rerr := read(out)
	// Drain what read left, so the command does not block on a full pipe and Wait can return.
	_, _ = io.Copy(io.Discard, out)
	return errors.Join(rerr, cmd.Wait())
}

// Error carries a failed command's standard error.
type Error struct {
	Err    error
	Stderr string
}

func (e *Error) Error() string { return e.Err.Error() + ": " + e.Stderr }
func (e *Error) Unwrap() error { return e.Err }
