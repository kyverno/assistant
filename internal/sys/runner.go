// Package sys runs the host tools kai drives (docker, openshell, gh). Everything goes through Runner so tests can fake it.
package sys

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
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

// CombinedRunner returns a command's combined standard output and standard error.
type CombinedRunner interface {
	Combined(ctx context.Context, name string, args ...string) (string, error)
}

// EnvRunner runs a command with a full environment (nil inherits the process environment).
type EnvRunner interface {
	OutputEnv(ctx context.Context, env []string, name string, args ...string) (string, error)
	CombinedEnv(ctx context.Context, env []string, name string, args ...string) (string, error)
}

// InteractiveRunner runs a command attached to the process terminal.
type InteractiveRunner interface {
	Interactive(ctx context.Context, name string, args ...string) error
}

// StartRunner starts a command without waiting, writing its output to log.
type StartRunner interface {
	Start(ctx context.Context, log io.Writer, name string, args ...string) error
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

func (Exec) Combined(ctx context.Context, name string, args ...string) (string, error) {
	return Exec{}.CombinedEnv(ctx, nil, name, args...)
}

func (Exec) OutputEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil && errb.Len() > 0 {
		return strings.TrimSpace(out.String()), &Error{Err: err, Stderr: strings.TrimSpace(errb.String())}
	}
	return strings.TrimSpace(out.String()), err
}

func (Exec) CombinedEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}

func (Exec) Interactive(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func (Exec) Start(ctx context.Context, log io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if log != nil {
		cmd.Stdout, cmd.Stderr = log, log
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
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
