package run

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/kyverno/assistant/internal/sys"
)

// Prompter asks the user questions. Tests inject answers.
type Prompter interface {
	IsTerminal() bool
	ReadLine(prompt string) (string, error)
	ReadSecret(prompt string) (string, error)
}

// HTTPDoer is the subset of http.Client used to check tokens.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Host is everything `kai run` needs from the machine. Tests fill it with fakes.
type Host struct {
	Runner     sys.Runner
	Stdout     io.Writer
	Stderr     io.Writer
	Prompt     Prompter
	HTTP       HTTPDoer
	GOOS       string
	GOARCH     string
	Getenv     func(string) string
	Environ    func() []string
	Sleep      func(time.Duration)
	UserHome   string
	ConfigPath string
	CLIVersion string
	Now        func() time.Time
	CLIArgs    []string // original `kai run` arguments, used to plan a launcher fallback
	InitScript string   // assistant-init path; empty looks the script up from the image
}

func (h Host) getenv(k string) string {
	if h.Getenv != nil {
		return h.Getenv(k)
	}
	return os.Getenv(k)
}

func (h Host) environ() []string {
	if h.Environ != nil {
		return h.Environ()
	}
	return os.Environ()
}

func (h Host) sleep(d time.Duration) {
	if h.Sleep != nil {
		h.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (h Host) stdout() io.Writer {
	if h.Stdout != nil {
		return h.Stdout
	}
	return os.Stdout
}

func (h Host) stderr() io.Writer {
	if h.Stderr != nil {
		return h.Stderr
	}
	return os.Stderr
}

func (h Host) http() HTTPDoer {
	if h.HTTP != nil {
		return h.HTTP
	}
	return http.DefaultClient
}

func (h Host) output(ctx context.Context, name string, args ...string) (string, error) {
	return h.Runner.Output(ctx, name, args...)
}

func (h Host) combined(ctx context.Context, name string, args ...string) (string, error) {
	if c, ok := h.Runner.(sys.CombinedRunner); ok {
		return c.Combined(ctx, name, args...)
	}
	return h.Runner.Output(ctx, name, args...)
}

func (h Host) combinedEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	c, ok := h.Runner.(sys.EnvRunner)
	if !ok {
		return "", errNoEnvRunner
	}
	return c.CombinedEnv(ctx, env, name, args...)
}

func (h Host) outputEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	c, ok := h.Runner.(sys.EnvRunner)
	if !ok {
		return "", errNoEnvRunner
	}
	return c.OutputEnv(ctx, env, name, args...)
}

func (h Host) interactive(ctx context.Context, name string, args ...string) error {
	i, ok := h.Runner.(sys.InteractiveRunner)
	if !ok {
		return errNoInteractiveRunner
	}
	return i.Interactive(ctx, name, args...)
}

// errNoEnvRunner is returned when a command needs a stripped or secret environment
// and the Runner cannot apply one. Falling back to Output would leak ambient tokens.
var errNoEnvRunner = envRunnerError{}

type envRunnerError struct{}

func (envRunnerError) Error() string {
	return "runner cannot apply a custom environment"
}

var errNoInteractiveRunner = interactiveRunnerError{}

type interactiveRunnerError struct{}

func (interactiveRunnerError) Error() string {
	return "runner cannot attach a command to the terminal"
}

func withEnv(base []string, kv ...string) []string {
	out := append([]string{}, base...)
	return append(out, kv...)
}

func withoutEnv(base []string, keys ...string) []string {
	drop := map[string]bool{}
	for _, k := range keys {
		drop[k] = true
	}
	var out []string
	for _, e := range base {
		k, _, _ := splitEnv(e)
		if !drop[k] {
			out = append(out, e)
		}
	}
	return out
}

func splitEnv(e string) (string, string, bool) {
	for i := 0; i < len(e); i++ {
		if e[i] == '=' {
			return e[:i], e[i+1:], true
		}
	}
	return e, "", false
}
