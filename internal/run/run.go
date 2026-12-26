// Package run is `kai run`: the work container/assistant used to do, in Go.
package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kyverno/assistant/internal/assets"
	"github.com/kyverno/assistant/internal/config"
	"github.com/kyverno/assistant/internal/doctor"
	"github.com/kyverno/assistant/internal/image"
	"github.com/kyverno/assistant/internal/runtime"
	"github.com/kyverno/assistant/internal/version"
)

type session struct {
	h        Host
	flags    Flags
	prof     profile
	sandbox  string
	image    string
	dashPort string
	repo     string
	login    string
	os       runtime.OpenShell
	docker   runtime.Docker
	workDir  string
	policy   string
	backup   string
	ready    []string
	digest   bool
	slackTok string
	slackCh  string
	slackAt  string
	slackTZ  string
}

// Execute runs `kai run` with parsed flags.
func Execute(ctx context.Context, h Host, flags Flags) error {
	if flags.Help {
		_, err := fmt.Fprint(h.stdout(), Help())
		return err
	}
	if err := checkOrg(flags, h.getenv); err != nil {
		return err
	}
	if flags.Build {
		return fmt.Errorf("--build needs a clone of kyverno/assistant: run `make run ARGS=...` there instead")
	}
	cfg := config.File{}
	if h.ConfigPath != "" {
		c, err := config.Load(h.ConfigPath)
		if err != nil {
			return err
		}
		cfg = c
	}
	cliFlags := flags
	if flags.Profile == "" {
		flags.Profile = cfg.Profile
	}
	if flags.Image == "" {
		flags.Image = cfg.Image
	}
	if flags.NoOpenShell || cfg.Runtime == "docker" {
		return &FallbackError{Plan: PlanLauncherFallback(h.CLIArgs, cliFlags, cfg, h.getenv)}
	}

	s := &session{h: h, flags: flags, os: runtime.OpenShell{R: h.Runner}, docker: runtime.Docker{R: h.Runner}}
	s.image = flags.Image
	if s.image == "" {
		s.image = version.DefaultImage()
	}
	s.dashPort = h.getenv("ASSISTANT_DASHBOARD_PORT")
	if s.dashPort == "" && cfg.DashboardPort > 0 {
		s.dashPort = fmt.Sprintf("%d", cfg.DashboardPort)
	}
	if s.dashPort == "" {
		s.dashPort = "9219"
	}

	list := ""
	if _, err := h.Runner.LookPath("openshell"); err == nil {
		list = s.os.SandboxList(ctx)
	}
	kind, err := chooseProfile(flags.Profile, runtime.SandboxNames(list), h.Prompt != nil && h.Prompt.IsTerminal(), h.Prompt, s.info)
	if err != nil {
		return err
	}
	prof, err := selectProfile(kind)
	if err != nil {
		return err
	}
	s.prof = prof
	if kind != "maintainer" && (flags.Slack || flags.NoSlack) {
		return fmt.Errorf("--slack and --no-slack are for the maintainer profile (the digest reviews the PR queue of a repository you maintain)")
	}
	s.sandbox = flags.Name
	if s.sandbox == "" {
		s.sandbox = prof.DefaultName
	}
	if !validSandboxName(s.sandbox) {
		return fmt.Errorf("invalid sandbox name '%s': use at most 19 lowercase letters, digits and dashes", s.sandbox)
	}
	s.banner()

	dir, err := os.MkdirTemp("", "kai-run-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	s.workDir = dir
	if err := s.writeAssets(); err != nil {
		return err
	}

	if err := s.preflight(ctx); err != nil {
		return err
	}
	if err := s.ensureImage(ctx); err != nil {
		return err
	}
	if err := s.github(ctx); err != nil {
		return err
	}
	if err := s.push(ctx); err != nil {
		return err
	}
	if err := s.slack(ctx); err != nil {
		return err
	}
	if err := s.modelProviders(ctx); err != nil {
		return err
	}
	if err := s.sandboxLifecycle(ctx); err != nil {
		return err
	}
	if err := s.afterReady(ctx); err != nil {
		return err
	}
	return s.attach(ctx)
}

// msgError is a launcher message shown to the user as-is (those sentences start with a capital).
type msgError string

func (e msgError) Error() string { return string(e) }

// ErrFallbackToLauncher tells the CLI to run the bash launcher from the image (plain Docker, one release).
var ErrFallbackToLauncher = errors.New("fallback to the image launcher")

// FallbackError carries the launcher argv and environment resolved from flags and config.
type FallbackError struct {
	Plan LauncherPlan
}

func (e *FallbackError) Error() string { return ErrFallbackToLauncher.Error() }
func (e *FallbackError) Unwrap() error { return ErrFallbackToLauncher }

// Fallback reports whether err asks the CLI to run the image launcher instead.
func Fallback(err error) bool { return errors.Is(err, ErrFallbackToLauncher) }

// FallbackPlan returns the resolved launcher invocation when err is a fallback.
func FallbackPlan(err error) (LauncherPlan, bool) {
	var fe *FallbackError
	if errors.As(err, &fe) {
		return fe.Plan, true
	}
	return LauncherPlan{}, false
}

func (s *session) writeAssets() error {
	pol, err := assets.Policy()
	if err != nil {
		return err
	}
	s.policy = filepath.Join(s.workDir, "policy.yaml")
	if err := os.WriteFile(s.policy, pol, 0o644); err != nil {
		return err
	}
	prov := filepath.Join(s.workDir, "providers")
	if err := os.MkdirAll(prov, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"repo-github.yaml", "repo-github-contributor.yaml", "slack.yaml", "anthropic.yaml", "openai.yaml", "nvidia.yaml"} {
		b, err := assets.Provider(name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(prov, name), b, 0o644); err != nil {
			return err
		}
	}
	rs, err := assets.RestoreState()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.workDir, "restore-state.sh"), rs, 0o755)
}

func (s *session) pass(msg string) { fmt.Fprintf(s.h.stdout(), "  ✓ %s\n", msg) }
func (s *session) fail(msg string) { fmt.Fprintf(s.h.stderr(), "  ✗ %s\n", msg) }
func (s *session) info(msg string) { fmt.Fprintf(s.h.stdout(), "  %s\n", msg) }
func (s *session) step(msg string) { fmt.Fprintf(s.h.stdout(), "\n▌ %s\n", msg) }
func (s *session) banner() {
	fmt.Fprintf(s.h.stdout(), "\n  Kyverno assistant · %s · %s\n", s.prof.Kind, s.sandbox)
}
func (s *session) readyRow(label, value string) {
	s.ready = append(s.ready, fmt.Sprintf("%-10s %s", label, value))
}
func (s *session) readyBox() {
	if len(s.ready) == 0 {
		return
	}
	fmt.Fprintf(s.h.stdout(), "  ┌─ Ready ──────────────────────────────────\n")
	for _, r := range s.ready {
		fmt.Fprintf(s.h.stdout(), "  │ %s\n", r)
	}
	fmt.Fprintf(s.h.stdout(), "  └──────────────────────────────────────────\n")
}

func (s *session) listed(ctx context.Context) bool {
	return runtime.SandboxRow(s.os.SandboxList(ctx), s.sandbox) != ""
}

func (s *session) preflight(ctx context.Context) error {
	s.step("1. Docker and OpenShell")
	if s.h.getenv("ASSISTANT_SKIP_PLATFORM_CHECK") == "" {
		switch {
		case s.h.GOOS == "darwin" && s.h.GOARCH == "arm64":
		case s.h.GOOS == "darwin" && s.h.GOARCH == "amd64":
			s.fail("this is an Intel Mac, and OpenShell supports macOS on Apple Silicon only")
			s.info("(set ASSISTANT_SKIP_PLATFORM_CHECK=1 to try anyway)")
			return fmt.Errorf("this is an Intel Mac, and OpenShell supports macOS on Apple Silicon only")
		case s.h.GOOS == "linux" && (s.h.GOARCH == "amd64" || s.h.GOARCH == "arm64"):
			s.info("Linux: checked end to end on an Ubuntu 24.04 x86_64 CI runner, but not on a real Linux laptop, and not on arm64.")
			s.info("The kernel needs Landlock (Linux 5.13 or newer); if the sandbox will not start, that is the first thing to check.")
		default:
			msg := fmt.Sprintf("unsupported platform: %s %s (OpenShell supports Apple Silicon macOS and Linux; on Windows use WSL2)", s.h.GOOS, s.h.GOARCH)
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
	}
	if _, err := s.h.Runner.LookPath("docker"); err != nil || !s.docker.InfoOK(ctx) {
		s.fail("Docker is not installed or not running — start Docker Desktop (4.60 or newer) and re-run")
		return msgError("Docker is not installed or not running — start Docker Desktop (4.60 or newer) and re-run")
	}
	if mm, ok := doctor.DesktopVersion(s.docker.Platform(ctx)); ok {
		if mm[0] < doctor.MinDockerDesktop[0] || (mm[0] == doctor.MinDockerDesktop[0] && mm[1] < doctor.MinDockerDesktop[1]) {
			msg := fmt.Sprintf("Docker Desktop %d.%d is older than 4.60 and has no Landlock — update it and re-run", mm[0], mm[1])
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
	}
	s.pass("docker is running")

	if _, err := s.h.Runner.LookPath("openshell"); err != nil {
		ver := s.h.getenv("OPENSHELL_VERSION")
		if ver == "" {
			ver = openShellVersion
		}
		if !validOpenShellVersion(ver) {
			msg := "invalid OPENSHELL_VERSION '" + ver + "'"
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
		s.info("installing OpenShell " + ver + " (CLI and background gateway)...")
		url := "https://raw.githubusercontent.com/NVIDIA/OpenShell/" + ver + "/install.sh"
		// Version and URL travel as positional parameters, never interpolated into the script.
		if _, err := s.h.combined(ctx, "sh", "-c", `curl -LsSf "$1" | OPENSHELL_VERSION="$2" sh`, "kai-openshell", url, ver); err != nil {
			s.fail("OpenShell install failed")
			return msgError("OpenShell install failed")
		}
	}
	if err := s.fixGateway(ctx); err != nil {
		return err
	}
	if err := s.os.Status(ctx); err != nil {
		s.fail("the OpenShell gateway is not reachable — run: openshell status")
		return fmt.Errorf("the OpenShell gateway is not reachable — run: openshell status")
	}
	s.pass("OpenShell " + s.os.Version(ctx))
	return nil
}

func (s *session) fixGateway(ctx context.Context) error {
	osys := s.docker.OperatingSystem(ctx)
	if !strings.Contains(strings.ToLower(osys), "docker desktop") {
		return nil
	}
	prefix, err := s.h.output(ctx, "brew", "--prefix")
	if err != nil || prefix == "" {
		return nil
	}
	toml := filepath.Join(prefix, "var", "openshell", "gateway.toml")
	body, err := os.ReadFile(toml)
	if err != nil {
		return nil
	}
	if strings.Contains(string(body), "grpc_endpoint") {
		return nil
	}
	if err := os.WriteFile(toml+".bak-kyverno", body, 0o644); err != nil {
		return err
	}
	f, err := os.OpenFile(toml, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.WriteString("\n[openshell.drivers.docker]\ngrpc_endpoint = \"https://host.docker.internal:17670\"\n")
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	if cerr != nil {
		return cerr
	}
	_, _ = s.h.output(ctx, "brew", "services", "restart", "openshell")
	s.h.sleep(5 * time.Second)
	s.pass("gateway pointed at host.docker.internal for Docker Desktop (backup: " + toml + ".bak-kyverno)")
	return nil
}

func (s *session) ensureImage(ctx context.Context) error {
	s.step("2. Image")
	if s.flags.Upgrade || !s.docker.ImagePresent(ctx, s.image) {
		s.info("pulling " + s.image + "...")
		if err := s.docker.Pull(ctx, s.image); err != nil {
			if s.docker.ImagePresent(ctx, s.image) {
				s.info("could not pull it; using the copy already on this machine")
			} else {
				s.fail("could not pull " + s.image + " — use --build, or --image with an image you have")
				return fmt.Errorf("could not pull %s — use --build, or --image with an image you have", s.image)
			}
		}
	}
	info := image.Inspect(ctx, s.h.Runner, s.image)
	if skew := version.Skew(s.h.CLIVersion, info.Version); skew != "" {
		s.info(skew)
	}
	s.pass("image " + s.image)
	return nil
}

func (s *session) github(ctx context.Context) error {
	s.step("3. GitHub token")
	file := filepath.Join(s.workDir, "providers", s.prof.ProviderFile)
	if err := s.os.SyncProfile(ctx, file, s.prof.Provider); err != nil {
		s.fail("could not register the provider profile (container/providers/" + s.prof.ProviderFile + ")")
		return fmt.Errorf("could not register the provider profile (container/providers/%s)", s.prof.ProviderFile)
	}
	if s.flags.Reset {
		if s.listed(ctx) {
			msg := "the sandbox '" + s.sandbox + "' still uses the stored token — remove it first: openshell sandbox delete " + s.sandbox
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
		s.os.ProviderDelete(ctx, s.prof.Provider)
	}
	s.repo = s.h.getenv("ASSISTANT_REPO")
	s.login = s.h.getenv(s.prof.LoginVar)
	if s.os.ProviderExists(ctx, s.prof.Provider) {
		s.pass("GitHub token already stored in OpenShell (use --reset to replace it)")
		return nil
	}
	pat, err := s.acquireGitHubToken(ctx)
	if err != nil {
		return err
	}
	env := withEnv(s.h.environ(), "REPO_GITHUB_TOKEN="+pat)
	out, err := s.os.ProviderCreate(ctx, env, s.prof.Provider, "REPO_GITHUB_TOKEN")
	if err != nil {
		s.fail("could not store the token in OpenShell")
		if out != "" {
			fmt.Fprintln(s.h.stderr(), indentLines(out))
		}
		return fmt.Errorf("could not store the token in OpenShell")
	}
	s.pass("token stored in OpenShell")
	s.maybeSetup(ctx)
	return nil
}

// maybeSetup matches container/assistant: after a first maintainer token, offer
// assistant-init --setup when the session is interactive and gh/python3 are ready.
func (s *session) maybeSetup(ctx context.Context) {
	if s.prof.Hermes != "maintainer" {
		return
	}
	if s.h.Prompt == nil || !s.h.Prompt.IsTerminal() {
		return
	}
	if s.h.getenv("ASSISTANT_SKIP_SETUP") != "" {
		return
	}
	if _, err := s.h.Runner.LookPath("python3"); err != nil {
		return
	}
	if _, err := s.h.output(ctx, "gh", "auth", "status"); err != nil {
		return
	}
	s.step("3a. Is " + s.repo + " set up for the assistant?")
	script := s.h.InitScript
	if script == "" {
		script = s.extractInit(ctx)
	}
	if script == "" {
		s.info("setup did not finish; run 'assistant setup " + s.repo + "' to try again")
		return
	}
	if err := s.h.interactive(ctx, "python3", script, "--setup", s.repo); err != nil {
		s.info("setup did not finish; run 'assistant setup " + s.repo + "' to try again")
	}
}

func (s *session) extractInit(ctx context.Context) string {
	out, err := s.h.combined(ctx, "docker", "run", "--rm", s.image, "cat", "/opt/kyverno/launcher/assistant-init")
	if err != nil || out == "" {
		return ""
	}
	path := filepath.Join(s.workDir, "assistant-init")
	if err := os.WriteFile(path, []byte(out), 0o755); err != nil {
		return ""
	}
	return path
}

func (s *session) acquireGitHubToken(ctx context.Context) (string, error) {
	if s.repo == "" && s.h.Prompt != nil {
		r, _ := s.h.Prompt.ReadLine("  " + s.prof.RepoAsk)
		s.repo = r
	}
	if s.repo == "" {
		s.fail("no repository: type owner/repo, or set ASSISTANT_REPO")
		return "", fmt.Errorf("no repository: type owner/repo, or set ASSISTANT_REPO")
	}
	if !validRepo(s.repo) {
		msg := "'" + s.repo + "' is not an owner/repo name (letters, digits, dots, dashes, underscores)"
		s.fail(msg)
		return "", fmt.Errorf("%s", msg)
	}
	method := "paste"
	if _, err := s.h.Runner.LookPath("gh"); err == nil {
		s.info("How do you want to authorize GitHub?")
		s.info("  1) Sign in with GitHub (gh): a browser sign-in, nothing to create. gh always asks for the 'repo'")
		s.info("     scope, so the token can act on every repository you have access to, private ones included, not")
		s.info("     only " + s.repo + ". It goes to OpenShell, never into the sandbox, and " + s.prof.TokenScope)
		s.info("     gh may offer to set up git credentials on this machine; you can answer No.")
		s.info("  2) Paste a fine-grained token (README step 1): limited to the one repository you scope it to.")
		choice := "1"
		if s.h.Prompt != nil {
			c, _ := s.h.Prompt.ReadLine("  Choose [1]: ")
			if c != "" {
				choice = c
			}
		}
		switch choice {
		case "1":
			method = "gh"
		case "2":
		default:
			s.fail("'" + choice + "' is not 1 or 2")
			return "", fmt.Errorf("'%s' is not 1 or 2", choice)
		}
	} else {
		s.info("The GitHub CLI (gh) is not installed, so there is no browser sign-in (https://cli.github.com).")
	}
	var pat string
	if method == "gh" {
		env := withoutEnv(s.h.environ(), "GH_TOKEN", "GITHUB_TOKEN")
		pat, _ = s.h.outputEnv(ctx, env, "gh", "auth", "token", "--hostname", "github.com")
		if pat == "" {
			s.info("gh is not signed in. Starting its browser sign-in...")
			if _, err := s.h.combinedEnv(ctx, env, "gh", "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web"); err != nil {
				s.fail("the gh sign-in did not finish (re-run, or choose 2 and paste a token)")
				return "", fmt.Errorf("the gh sign-in did not finish (re-run, or choose 2 and paste a token)")
			}
			pat, _ = s.h.outputEnv(ctx, env, "gh", "auth", "token", "--hostname", "github.com")
			if pat == "" {
				s.fail("gh did not give a token after signing in")
				return "", fmt.Errorf("gh did not give a token after signing in")
			}
		} else {
			s.pass("using your existing gh sign-in")
		}
	} else {
		s.info(s.prof.TokenPasteHelp + " It goes to OpenShell, never into the sandbox.")
		if s.h.Prompt != nil {
			pat, _ = s.h.Prompt.ReadSecret("GitHub token")
		}
	}
	if pat == "" {
		s.fail("no token entered (this step needs a terminal to ask for it)")
		return "", fmt.Errorf("no token entered (this step needs a terminal to ask for it)")
	}
	code := s.githubStatus(ctx, pat, "https://api.github.com/repos/"+s.repo)
	switch code {
	case 200:
		s.pass("GitHub accepts the token for " + s.repo)
	case 401:
		s.fail("GitHub rejected the token (401): wrong, expired or revoked")
		return "", msgError("GitHub rejected the token (401): wrong, expired or revoked")
	case 403, 404:
		msg := fmt.Sprintf("the token cannot read %s (%d): scope it to that repo, or get the org to approve it", s.repo, code)
		s.fail(msg)
		return "", fmt.Errorf("%s", msg)
	default:
		s.info(fmt.Sprintf("could not verify the token (HTTP %d) — continuing", code))
	}
	if s.login == "" {
		s.login = s.tokenLogin(ctx, pat)
		if matched, _ := regexp.MatchString(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`, s.login); matched {
			s.pass("signed in to GitHub as " + s.login)
		} else {
			s.login = ""
		}
	}
	return pat, nil
}

// githubUserAgent is the stable User-Agent GitHub requires on API requests.
// Other clients in this repo use the same product name (kyverno-assistant).
const githubUserAgent = "kyverno-assistant"

func setGitHubHeaders(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", githubUserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
}

func (s *session) githubStatus(ctx context.Context, token, url string) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	setGitHubHeaders(req, token)
	resp, err := s.h.http().Do(req)
	if err != nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (s *session) tokenLogin(ctx context.Context, token string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return ""
	}
	setGitHubHeaders(req, token)
	resp, err := s.h.http().Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	var u struct {
		Login string `json:"login"`
	}
	if json.NewDecoder(resp.Body).Decode(&u) != nil {
		return ""
	}
	return u.Login
}

func indentLines(s string) string {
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
