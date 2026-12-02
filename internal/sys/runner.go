// Package sys runs the host tools kai drives (docker, openshell, gh). Everything goes through Runner so tests can fake it.
package sys

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
)

// Runner runs a command and returns its trimmed standard output.
type Runner interface {
	LookPath(name string) (string, error)
	Output(ctx context.Context, name string, args ...string) (string, error)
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

// Error carries a failed command's standard error.
type Error struct {
	Err    error
	Stderr string
}

func (e *Error) Error() string { return e.Err.Error() + ": " + e.Stderr }
func (e *Error) Unwrap() error { return e.Err }
