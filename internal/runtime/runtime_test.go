package runtime

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type fake struct {
	out map[string]string
}

func (f fake) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }
func (f fake) Output(_ context.Context, name string, args ...string) (string, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	if v, ok := f.out[key]; ok {
		return v, nil
	}
	return "", errors.New("failed: " + key)
}
func (f fake) Stream(context.Context, func(io.Reader) error, io.Writer, string, ...string) error {
	return errors.New("not used")
}
func (f fake) Combined(ctx context.Context, name string, args ...string) (string, error) {
	return f.Output(ctx, name, args...)
}

func TestSandboxParsing(t *testing.T) {
	list := "NAME STATUS\nassistant-maint Ready\nassistant-contrib Stopped\n"
	if SandboxRow(list, "assistant-maint") == "" || !SandboxReady(list, "assistant-maint") {
		t.Fatal("maintainer should be ready")
	}
	if !SandboxStopped(list, "assistant-contrib") {
		t.Fatal("contributor should be stopped")
	}
	if got := SandboxNames(list); len(got) != 2 || got[0] != "assistant-maint" {
		t.Fatalf("%v", got)
	}
}

func TestResourceVersion(t *testing.T) {
	if got := ResourceVersion("id: x\nresource_version: 7\n"); got != "7" {
		t.Errorf("got %q", got)
	}
	if got := ResourceVersion("id: x\n"); got != "1" {
		t.Errorf("default: %q", got)
	}
}

func TestProfileListed(t *testing.T) {
	o := OpenShell{R: fake{out: map[string]string{
		"openshell profile list --type provider": "ID TYPE\nassistant-repo-github provider\n",
	}}}
	if !o.ProfileListed(context.Background(), "assistant-repo-github") {
		t.Fatal("expected listed")
	}
	if o.ProfileListed(context.Background(), "missing") {
		t.Fatal("missing profile")
	}
}

func TestProviderCreateFailClosedWithoutEnvRunner(t *testing.T) {
	o := OpenShell{R: fake{out: map[string]string{}}}
	_, err := o.ProviderCreate(context.Background(), []string{"REPO_GITHUB_TOKEN=secret"}, "assistant-repo-github", "REPO_GITHUB_TOKEN")
	if err == nil || !strings.Contains(err.Error(), "cannot apply a custom environment") {
		t.Fatalf("got %v", err)
	}
}

func TestForwardListed(t *testing.T) {
	o := OpenShell{R: fake{out: map[string]string{
		"openshell forward list": "ID SANDBOX HOST PORT\n1 assistant-maint 127.0.0.1 9219\n",
	}}}
	if !o.ForwardListed(context.Background(), "assistant-maint", "9219") {
		t.Fatal("expected forward")
	}
}
