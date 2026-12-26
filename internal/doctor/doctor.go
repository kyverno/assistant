// Package doctor checks that this machine can run the assistant, and says how to fix what it cannot.
package doctor

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/kyverno/assistant/internal/image"
	"github.com/kyverno/assistant/internal/sys"
	"github.com/kyverno/assistant/internal/version"
)

// Status is the outcome of one check.
type Status int

const (
	OK Status = iota
	Warn
	Fail
	Skip
)

func (s Status) String() string { return [...]string{"ok", "warn", "fail", "skip"}[s] }

// Result is one check's outcome.
type Result struct {
	Name   string `json:"name"`
	Status Status `json:"-"`
	State  string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// Options control Run.
type Options struct {
	GOOS, GOARCH string
	Image        string
	CLIVersion   string
	VerifyImage  bool // run cosign verify (needs the network)
}

// MinDockerDesktop is the first Docker Desktop with Landlock, which the OpenShell sandbox needs.
var MinDockerDesktop = [2]int{4, 60}

const minDockerMemory = 4 << 30

// Run runs every check in order. A check that depends on an earlier one that failed is skipped.
func Run(ctx context.Context, r sys.Runner, o Options) []Result {
	var res []Result
	add := func(name string, s Status, detail, fix string) {
		res = append(res, Result{Name: name, Status: s, State: s.String(), Detail: detail, Fix: fix})
	}

	// Platform.
	switch {
	case o.GOOS == "darwin" && o.GOARCH == "arm64", o.GOOS == "linux" && (o.GOARCH == "amd64" || o.GOARCH == "arm64"):
		add("platform", OK, o.GOOS+"/"+o.GOARCH, "")
	case o.GOOS == "darwin":
		add("platform", Warn, "Intel Mac: OpenShell supports Apple Silicon only", "use `kai run --no-openshell` (plain Docker, less protection)")
	case o.GOOS == "windows":
		add("platform", Warn, "Windows: OpenShell and the launcher need Linux", "run kai from WSL2")
	default:
		add("platform", Warn, "unsupported platform "+o.GOOS+"/"+o.GOARCH+": images are published for linux/amd64 and linux/arm64 only", "")
	}

	// Docker.
	dockerOK := false
	if _, err := r.LookPath("docker"); err != nil {
		add("docker", Fail, "not installed", "install Docker: https://docs.docker.com/get-docker/")
	} else if v, err := r.Output(ctx, "docker", "info", "--format", "{{.ServerVersion}}"); err != nil {
		add("docker", Fail, "not running", "start Docker Desktop (or the Docker daemon) and try again")
	} else {
		dockerOK = true
		add("docker", OK, "engine "+v, "")
	}
	if dockerOK {
		platform, _ := r.Output(ctx, "docker", "version", "--format", "{{.Server.Platform.Name}}")
		if mm, ok := DesktopVersion(platform); ok {
			if mm[0] < MinDockerDesktop[0] || (mm[0] == MinDockerDesktop[0] && mm[1] < MinDockerDesktop[1]) {
				add("docker desktop", Fail, fmt.Sprintf("%d.%d has no Landlock", mm[0], mm[1]),
					fmt.Sprintf("update Docker Desktop to %d.%d or newer", MinDockerDesktop[0], MinDockerDesktop[1]))
			} else {
				add("docker desktop", OK, fmt.Sprintf("%d.%d", mm[0], mm[1]), "")
			}
		}
		if mem, err := r.Output(ctx, "docker", "info", "--format", "{{.MemTotal}}"); err == nil {
			if n, err := strconv.ParseInt(mem, 10, 64); err == nil {
				gib := fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
				if n < minDockerMemory {
					add("docker memory", Warn, gib+": builds and toolchains may run out of memory", "give Docker at least 4 GiB (Docker Desktop: Settings → Resources)")
				} else {
					add("docker memory", OK, gib, "")
				}
			}
		}
	} else {
		add("docker desktop", Skip, "needs docker", "")
	}

	// OpenShell.
	if _, err := r.LookPath("openshell"); err != nil {
		add("openshell", Warn, "not installed", "`kai run` installs it on first use")
		add("openshell gateway", Skip, "needs openshell", "")
	} else {
		v, _ := r.Output(ctx, "openshell", "--version")
		add("openshell", OK, firstLine(v), "")
		if _, err := r.Output(ctx, "openshell", "status"); err != nil {
			add("openshell gateway", Fail, "not reachable", "run `openshell status`; on macOS, `brew services restart openshell`")
		} else {
			add("openshell gateway", OK, "reachable", "")
			if out, err := r.Output(ctx, "openshell", "sandbox", "list"); err == nil {
				add("sandboxes", OK, sandboxes(out), "")
			}
		}
	}

	// Image.
	if dockerOK {
		info := image.Inspect(ctx, r, o.Image)
		switch {
		case !info.Present:
			add("image", Warn, o.Image+" is not pulled yet", "`kai run` pulls it")
		case info.Version == "":
			add("image", OK, o.Image+" (no version label: built before v0.3.0, or locally)", "")
		default:
			if skew := version.Skew(o.CLIVersion, info.Version); skew != "" {
				add("image", Warn, skew, "")
			} else {
				add("image", OK, o.Image+" ("+info.Version+")", "")
			}
		}
		if o.VerifyImage {
			res = append(res, verify(ctx, r, o.Image))
		}
	} else {
		add("image", Skip, "needs docker", "")
	}

	// Host tools for `kai init` and `kai setup`.
	if _, err := r.LookPath("gh"); err != nil {
		add("gh", Warn, "not installed: `kai init` and `kai setup` need it, and the launcher can use its sign-in", "https://cli.github.com")
	} else if _, err := r.Output(ctx, "gh", "auth", "status"); err != nil {
		add("gh", Warn, "not signed in", "run `gh auth login`")
	} else {
		add("gh", OK, "signed in", "")
	}
	if _, err := r.LookPath("python3"); err != nil {
		add("python3", Warn, "not installed: `kai init` and `kai setup` need it until they move into kai", "")
	} else {
		add("python3", OK, "installed", "")
	}
	return res
}

// Identity is the signer of released images: the image workflow in this repository.
const (
	certIdentityRE = `^https://github.com/kyverno/assistant/\.github/workflows/container-image\.yml@`
	certIssuer     = "https://token.actions.githubusercontent.com"
)

func verify(ctx context.Context, r sys.Runner, ref string) Result {
	res := func(s Status, d, f string) Result {
		return Result{Name: "image signature", Status: s, State: s.String(), Detail: d, Fix: f}
	}
	if _, err := r.LookPath("cosign"); err != nil {
		// You asked for verification: not being able to run it is a failure, not a warning.
		return res(Fail, "cosign is not installed, so the signature was not checked", "install cosign: https://docs.sigstore.dev/cosign/system_config/installation/")
	}
	if _, err := r.Output(ctx, "cosign", "verify", ref,
		"--certificate-identity-regexp", certIdentityRE, "--certificate-oidc-issuer", certIssuer); err != nil {
		return res(Fail, "no valid signature from the kyverno/assistant release workflow", "use a released image, for example "+version.ImageRepository+":latest")
	}
	return res(OK, "signed by the kyverno/assistant release workflow", "")
}

var desktopRE = regexp.MustCompile(`Docker Desktop ([0-9]+)\.([0-9]+)`)

// DesktopVersion parses a Docker Desktop version from `docker version --format '{{.Server.Platform.Name}}'`.
func DesktopVersion(platform string) ([2]int, bool) {
	m := desktopRE.FindStringSubmatch(platform)
	if m == nil {
		return [2]int{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	return [2]int{a, b}, true
}

func sandboxes(list string) string {
	var found []string
	for _, line := range strings.Split(list, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "assistant-") {
			continue
		}
		found = append(found, f[0]+" ("+f[len(f)-1]+")")
	}
	if len(found) == 0 {
		return "none yet"
	}
	return strings.Join(found, ", ")
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// Failed reports whether any check failed.
func Failed(res []Result) bool {
	for _, r := range res {
		if r.Status == Fail {
			return true
		}
	}
	return false
}

// Print writes the results for a person to read.
func Print(w io.Writer, res []Result) {
	mark := map[Status]string{OK: "✓", Warn: "!", Fail: "✗", Skip: "-"}
	for _, r := range res {
		fmt.Fprintf(w, "%s %-18s %s\n", mark[r.Status], r.Name, r.Detail)
		if r.Fix != "" && r.Status != OK {
			fmt.Fprintf(w, "  %-18s → %s\n", "", r.Fix)
		}
	}
}
