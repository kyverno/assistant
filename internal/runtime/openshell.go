// Package runtime wraps the docker and openshell commands kai run drives, behind sys.Runner.
package runtime

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kyverno/assistant/internal/sys"
)

// OpenShell is the OpenShell CLI.
type OpenShell struct {
	R sys.Runner
}

func (o OpenShell) combined(ctx context.Context, args ...string) (string, error) {
	if c, ok := o.R.(sys.CombinedRunner); ok {
		return c.Combined(ctx, "openshell", args...)
	}
	return o.R.Output(ctx, "openshell", args...)
}

func (o OpenShell) combinedEnv(ctx context.Context, env []string, args ...string) (string, error) {
	c, ok := o.R.(sys.EnvRunner)
	if !ok {
		return "", fmt.Errorf("openshell runner cannot apply a custom environment")
	}
	return c.CombinedEnv(ctx, env, "openshell", args...)
}

// Version is the first line of `openshell --version`.
func (o OpenShell) Version(ctx context.Context) string {
	v, _ := o.R.Output(ctx, "openshell", "--version")
	line, _, _ := strings.Cut(v, "\n")
	return line
}

// Status reports whether the gateway is reachable.
func (o OpenShell) Status(ctx context.Context) error {
	_, err := o.R.Output(ctx, "openshell", "status")
	return err
}

// SandboxList is `openshell sandbox list`.
func (o OpenShell) SandboxList(ctx context.Context) string {
	out, _ := o.R.Output(ctx, "openshell", "sandbox", "list")
	return out
}

// SandboxRow is the list line for name, or "".
func SandboxRow(list, name string) string {
	for _, line := range strings.Split(list, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == name {
			return line
		}
	}
	return ""
}

// SandboxNames is the first column of every sandbox after the header.
func SandboxNames(list string) []string {
	var names []string
	lines := strings.Split(list, "\n")
	if len(lines) == 0 {
		return nil
	}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) > 0 {
			names = append(names, f[0])
		}
	}
	return names
}

// SandboxReady reports whether name's last field is Ready.
func SandboxReady(list, name string) bool {
	f := strings.Fields(SandboxRow(list, name))
	return len(f) > 0 && f[len(f)-1] == "Ready"
}

// SandboxStopped reports whether the row mentions Stopped.
func SandboxStopped(list, name string) bool {
	return strings.Contains(SandboxRow(list, name), "Stopped")
}

// ProfileListed reports whether `profile list --type provider` names id in the first column.
func (o OpenShell) ProfileListed(ctx context.Context, id string) bool {
	out, _ := o.R.Output(ctx, "openshell", "profile", "list", "--type", "provider")
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == id {
			return true
		}
	}
	return false
}

// ProfileExport is `openshell profile export id`.
func (o OpenShell) ProfileExport(ctx context.Context, id string) string {
	out, _ := o.R.Output(ctx, "openshell", "profile", "export", id)
	return out
}

// ResourceVersion reads resource_version from a profile export, defaulting to 1.
func ResourceVersion(export string) string {
	for _, line := range strings.Split(export, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "resource_version:"); ok {
			v = strings.TrimSpace(v)
			if v != "" {
				return v
			}
		}
	}
	return "1"
}

// SyncProfile imports a provider profile, or updates it when it is already registered.
func (o OpenShell) SyncProfile(ctx context.Context, file, id string) error {
	if !o.ProfileListed(ctx, id) {
		out, err := o.combined(ctx, "profile", "import", "-f", file)
		if err != nil {
			return fmt.Errorf("%s", indent(out))
		}
		return nil
	}
	dir, err := os.MkdirTemp("", "kai-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	body, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "profile.yaml")
	content := "resource_version: " + ResourceVersion(o.ProfileExport(ctx, id)) + "\n" + string(body)
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	out, err := o.combined(ctx, "profile", "update", "-f", tmp, id)
	if err != nil {
		return fmt.Errorf("%s", indent(out))
	}
	return nil
}

// ProviderExists is `openshell provider get name`.
func (o OpenShell) ProviderExists(ctx context.Context, name string) bool {
	_, err := o.R.Output(ctx, "openshell", "provider", "get", name)
	return err == nil
}

// ProviderCreate stores a credential. The secret travels in env, never as an argument.
func (o OpenShell) ProviderCreate(ctx context.Context, env []string, name, cred string) (string, error) {
	return o.combinedEnv(ctx, env, "provider", "create", "--name", name, "--type", name, "--credential", cred)
}

// ProviderDelete ignores a missing provider, as the launcher does.
func (o OpenShell) ProviderDelete(ctx context.Context, name string) {
	_, _ = o.R.Output(ctx, "openshell", "provider", "delete", name)
}

// ProfileDelete ignores a missing profile.
func (o OpenShell) ProfileDelete(ctx context.Context, name string) {
	_, _ = o.R.Output(ctx, "openshell", "profile", "delete", name)
}

// SandboxStart starts a stopped sandbox.
func (o OpenShell) SandboxStart(ctx context.Context, name string) error {
	_, err := o.R.Output(ctx, "openshell", "sandbox", "start", name)
	return err
}

// SandboxDelete deletes a sandbox.
func (o OpenShell) SandboxDelete(ctx context.Context, name string) {
	_, _ = o.R.Output(ctx, "openshell", "sandbox", "delete", name)
}

// SandboxGet is `openshell sandbox get name`.
func (o OpenShell) SandboxGet(ctx context.Context, name string) string {
	out, _ := o.combined(ctx, "sandbox", "get", name)
	return out
}

// SandboxCreate starts creating a sandbox in the background, writing the log to log.
func (o OpenShell) SandboxCreate(ctx context.Context, log io.Writer, name, image, policy string, providers []string, kind string) error {
	args := []string{"sandbox", "create", "--name", name, "--from", image}
	for _, p := range providers {
		args = append(args, "--provider", p)
	}
	args = append(args, "--policy", policy, "--no-auto-providers", "--", "kyverno-main", kind)
	if s, ok := o.R.(sys.StartRunner); ok {
		return s.Start(ctx, log, "openshell", args...)
	}
	_, err := o.combined(ctx, args...)
	return err
}

// PolicySet re-applies the network policy.
func (o OpenShell) PolicySet(ctx context.Context, policy, name string) error {
	_, err := o.R.Output(ctx, "openshell", "policy", "set", "--policy", policy, "--wait", name)
	return err
}

// ProviderAttach attaches a provider to a sandbox.
func (o OpenShell) ProviderAttach(ctx context.Context, sandbox, provider string) {
	_, _ = o.R.Output(ctx, "openshell", "sandbox", "provider", "attach", sandbox, provider)
}

// ProviderDetach detaches a provider from a sandbox.
func (o OpenShell) ProviderDetach(ctx context.Context, sandbox, provider string) {
	_, _ = o.R.Output(ctx, "openshell", "sandbox", "provider", "detach", sandbox, provider)
}

// SandboxProviderListed reports whether the sandbox already has provider.
func (o OpenShell) SandboxProviderListed(ctx context.Context, sandbox, provider string) bool {
	out, _ := o.R.Output(ctx, "openshell", "sandbox", "provider", "list", sandbox)
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == provider {
			return true
		}
	}
	return false
}

// Exec runs a command in the sandbox without a TTY.
func (o OpenShell) Exec(ctx context.Context, sandbox string, args ...string) (string, error) {
	all := append([]string{"sandbox", "exec", "-n", sandbox, "--no-tty", "--"}, args...)
	return o.combined(ctx, all...)
}

// Download copies a file out of the sandbox.
func (o OpenShell) Download(ctx context.Context, sandbox, src, dest string) error {
	_, err := o.R.Output(ctx, "openshell", "sandbox", "download", sandbox, src, dest)
	return err
}

// Upload copies a file into the sandbox.
func (o OpenShell) Upload(ctx context.Context, sandbox, src, dest string) error {
	_, err := o.R.Output(ctx, "openshell", "sandbox", "upload", sandbox, src, dest)
	return err
}

// ForwardListed reports whether a forward for sandbox on port is already up.
func (o OpenShell) ForwardListed(ctx context.Context, sandbox, port string) bool {
	out, _ := o.R.Output(ctx, "openshell", "forward", "list")
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && f[1] == sandbox && f[3] == port {
			return true
		}
	}
	return false
}

// ForwardStart forwards 127.0.0.1:port to the sandbox dashboard.
func (o OpenShell) ForwardStart(ctx context.Context, port, sandbox string) error {
	_, err := o.R.Output(ctx, "openshell", "forward", "start", "127.0.0.1:"+port, sandbox, "-d")
	return err
}

// Attach opens the chat in the sandbox.
func (o OpenShell) Attach(ctx context.Context, sandbox, kind string, extra []string) error {
	args := []string{"sandbox", "exec", "-n", sandbox, "--tty", "--", "kyverno-start", "--profile", kind}
	args = append(args, extra...)
	if i, ok := o.R.(sys.InteractiveRunner); ok {
		return i.Interactive(ctx, "openshell", args...)
	}
	_, err := o.R.Output(ctx, "openshell", args...)
	return err
}

func indent(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("    ")
		b.WriteString(line)
	}
	return b.String()
}
