package run

import (
	"strings"
	"testing"
)

func TestParseFlags(t *testing.T) {
	f, err := Parse([]string{
		"--profile", "contributor", "--image", "assistant:dev", "--name", "box",
		"--provider", "anthropic", "--provider", "openai",
		"--upgrade", "--keep-caches", "--no-attach", "--reset",
		"--push-to-fork", "--slack",
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.Profile != "contributor" || f.Image != "assistant:dev" || f.Name != "box" {
		t.Fatalf("%+v", f)
	}
	if len(f.Providers) != 2 || f.Providers[0] != "anthropic" || !f.Upgrade || !f.KeepCaches || !f.NoAttach || !f.Reset || !f.Push || !f.Slack {
		t.Fatalf("%+v", f)
	}
}

func TestParseNoPushNoSlack(t *testing.T) {
	f, err := Parse([]string{"--no-push", "--no-slack", "--no-openshell"})
	if err != nil || !f.NoPush || !f.NoSlack || !f.NoOpenShell {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestParseUnknown(t *testing.T) {
	_, err := Parse([]string{"--wat"})
	if err == nil || err.Error() != "unknown option: --wat (see --help)" {
		t.Fatalf("got %v", err)
	}
}

func TestParseHelp(t *testing.T) {
	f, err := Parse([]string{"--help"})
	if err != nil || !f.Help {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestValidSandboxName(t *testing.T) {
	if !validSandboxName("assistant-maint") || validSandboxName("Assistant") || validSandboxName("-bad") || validSandboxName("this-name-is-way-too-long") {
		t.Fatal("sandbox name rules")
	}
}

func TestValidRepo(t *testing.T) {
	if !validRepo("kyverno/assistant") || validRepo("nope") || validRepo("a/.") || validRepo("/x") {
		t.Fatal("repo rules")
	}
}

func TestValidOpenShellVersion(t *testing.T) {
	if !validOpenShellVersion("v0.1.3") || !validOpenShellVersion("v0.1.3-rc1") {
		t.Fatal("expected valid tags")
	}
	for _, bad := range []string{"", `v0.1.3"; rm -rf /`, "v0.1.3$(id)", "v0.1.3`id`", "v0.1.3|sh", "v0.1.3;id"} {
		if validOpenShellVersion(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCheckOrg(t *testing.T) {
	if err := checkOrg(Flags{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := checkOrg(Flags{Org: "kyverno"}, nil); err != nil {
		t.Fatal(err)
	}
	err := checkOrg(Flags{Org: "acme"}, nil)
	if err == nil || !strings.Contains(err.Error(), "--org NAME bakes your pack") {
		t.Fatalf("got %v", err)
	}
	if err := checkOrg(Flags{Org: "acme", Build: true}, nil); err != nil {
		t.Fatalf("build may use --org: %v", err)
	}
	err = checkOrg(Flags{Org: "bad name"}, nil)
	if err == nil || !strings.Contains(err.Error(), "not a valid pack name") {
		t.Fatalf("got %v", err)
	}
}

func TestChooseProfile(t *testing.T) {
	info := func(string) {}
	got, err := chooseProfile("", []string{maintainerName}, false, nil, info)
	if err != nil || got != "maintainer" {
		t.Fatalf("%s %v", got, err)
	}
	got, err = chooseProfile("", []string{contributorName}, false, nil, info)
	if err != nil || got != "contributor" {
		t.Fatalf("%s %v", got, err)
	}
	got, err = chooseProfile("", nil, false, nil, info)
	if err != nil || got != "maintainer" {
		t.Fatalf("%s %v", got, err)
	}
	if _, err := chooseProfile("other", nil, false, nil, info); err == nil {
		t.Fatal("expected unknown profile")
	}
}
