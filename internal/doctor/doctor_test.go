package doctor

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// fake answers commands from a table keyed by "name arg1 arg2...". A missing key is a failed command.
type fake struct {
	missing map[string]bool
	out     map[string]string
}

func (f fake) LookPath(name string) (string, error) {
	if f.missing[name] {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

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

const inspect = `docker image inspect --format {{.Id}} {{index .Config.Labels "org.opencontainers.image.version"}} img`

func healthy() fake {
	return fake{out: map[string]string{
		"docker info --format {{.ServerVersion}}":           "28.0.1",
		"docker version --format {{.Server.Platform.Name}}": "Docker Desktop 4.61.0 (200000)",
		"docker info --format {{.MemTotal}}":                "8589934592",
		"openshell --version":                               "openshell 0.1.3",
		"openshell status":                                  "ok",
		"openshell sandbox list":                            "NAME STATUS\nassistant-maint Ready\nother Ready",
		inspect:                                             "sha256:abc v0.3.0",
		"gh auth status":                                    "ok",
	}}
}

func byName(res []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range res {
		m[r.Name] = r
	}
	return m
}

func run(f fake, cli string) map[string]Result {
	return byName(Run(context.Background(), f, Options{GOOS: "darwin", GOARCH: "arm64", Image: "img", CLIVersion: cli}))
}

func TestHealthy(t *testing.T) {
	res := Run(context.Background(), healthy(), Options{GOOS: "darwin", GOARCH: "arm64", Image: "img", CLIVersion: "v0.3.1"})
	if Failed(res) {
		t.Fatalf("unexpected failure: %+v", res)
	}
	for _, r := range res {
		if r.Status != OK {
			t.Errorf("%s: %s %s", r.Name, r.State, r.Detail)
		}
	}
	if got := byName(res)["sandboxes"].Detail; got != "assistant-maint (Ready)" {
		t.Errorf("sandboxes: %q", got)
	}
}

func TestDockerNotRunning(t *testing.T) {
	f := healthy()
	delete(f.out, "docker info --format {{.ServerVersion}}")
	m := run(f, "v0.3.0")
	if m["docker"].Status != Fail || m["docker desktop"].Status != Skip || m["image"].Status != Skip {
		t.Errorf("%+v", m)
	}
}

func TestOldDockerDesktop(t *testing.T) {
	f := healthy()
	f.out["docker version --format {{.Server.Platform.Name}}"] = "Docker Desktop 4.59.2 (1)"
	if m := run(f, "v0.3.0"); m["docker desktop"].Status != Fail {
		t.Errorf("%+v", m["docker desktop"])
	}
}

func TestLowMemory(t *testing.T) {
	f := healthy()
	f.out["docker info --format {{.MemTotal}}"] = "2147483648"
	if m := run(f, "v0.3.0"); m["docker memory"].Status != Warn {
		t.Errorf("%+v", m["docker memory"])
	}
}

func TestNoOpenShell(t *testing.T) {
	f := healthy()
	f.missing = map[string]bool{"openshell": true}
	m := run(f, "v0.3.0")
	if m["openshell"].Status != Warn || m["openshell gateway"].Status != Skip {
		t.Errorf("%+v", m)
	}
}

func TestGatewayDown(t *testing.T) {
	f := healthy()
	delete(f.out, "openshell status")
	if m := run(f, "v0.3.0"); m["openshell gateway"].Status != Fail {
		t.Errorf("%+v", m["openshell gateway"])
	}
}

func TestImageSkewAndMissing(t *testing.T) {
	f := healthy()
	if m := run(f, "v0.4.0"); m["image"].Status != Warn {
		t.Errorf("skew: %+v", m["image"])
	}
	delete(f.out, inspect)
	if m := run(f, "v0.3.0"); m["image"].Status != Warn || !strings.Contains(m["image"].Detail, "not pulled") {
		t.Errorf("missing: %+v", m["image"])
	}
}

func TestPlatforms(t *testing.T) {
	for _, p := range [][2]string{{"darwin", "amd64"}, {"windows", "amd64"}, {"linux", "386"}, {"linux", "riscv64"}} {
		res := byName(Run(context.Background(), healthy(), Options{GOOS: p[0], GOARCH: p[1], Image: "img"}))
		if res["platform"].Status != Warn {
			t.Errorf("%v: %+v", p, res["platform"])
		}
	}
}

func TestVerify(t *testing.T) {
	f := healthy()
	o := Options{GOOS: "linux", GOARCH: "amd64", Image: "img", VerifyImage: true}
	if m := byName(Run(context.Background(), f, o)); m["image signature"].Status != Fail {
		t.Errorf("unsigned: %+v", m["image signature"])
	}
	f.out["cosign verify img --certificate-identity-regexp "+certIdentityRE+" --certificate-oidc-issuer "+certIssuer] = "ok"
	if m := byName(Run(context.Background(), f, o)); m["image signature"].Status != OK {
		t.Errorf("signed: %+v", m["image signature"])
	}
	f.missing = map[string]bool{"cosign": true}
	res := Run(context.Background(), f, o)
	if m := byName(res); m["image signature"].Status != Fail || !Failed(res) {
		t.Errorf("no cosign must fail an explicit --verify-image: %+v", m["image signature"])
	}
}
