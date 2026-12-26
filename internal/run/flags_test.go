package run

import "testing"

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
