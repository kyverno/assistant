package run

import (
	"context"
	"errors"
	"io"
	"testing"
)

// baseRunner implements sys.Runner only, not EnvRunner.
type baseRunner struct{}

func (baseRunner) LookPath(string) (string, error) { return "/usr/bin/gh", nil }
func (baseRunner) Output(context.Context, string, ...string) (string, error) {
	return "ambient-token", nil
}
func (baseRunner) Stream(context.Context, func(io.Reader) error, io.Writer, string, ...string) error {
	return errors.New("not used")
}

func TestOutputEnvFailClosed(t *testing.T) {
	h := Host{Runner: baseRunner{}}
	_, err := h.outputEnv(context.Background(), []string{"PATH=/usr/bin"}, "gh", "auth", "token")
	if err == nil || err.Error() != "runner cannot apply a custom environment" {
		t.Fatalf("got %v", err)
	}
}

func TestCombinedEnvFailClosed(t *testing.T) {
	h := Host{Runner: baseRunner{}}
	_, err := h.combinedEnv(context.Background(), []string{"REPO_GITHUB_TOKEN=secret"}, "openshell", "provider", "create")
	if err == nil || err.Error() != "runner cannot apply a custom environment" {
		t.Fatalf("got %v", err)
	}
}
