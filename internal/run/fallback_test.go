package run

import (
	"slices"
	"testing"

	"github.com/kyverno/assistant/internal/config"
)

func TestPlanLauncherFallbackDockerRuntime(t *testing.T) {
	plan := PlanLauncherFallback(
		[]string{"--no-attach"},
		Flags{NoAttach: true},
		config.File{Runtime: "docker", Profile: "contributor", Image: "assistant:dev", DashboardPort: 9220},
		func(string) string { return "" },
	)
	if !slices.Contains(plan.Args, "--no-openshell") {
		t.Fatalf("runtime docker must add --no-openshell: %v", plan.Args)
	}
	if !slices.Contains(plan.Args, "--profile") || !slices.Contains(plan.Args, "contributor") {
		t.Fatalf("profile default missing: %v", plan.Args)
	}
	if launcherImageArg(plan.Args) != "assistant:dev" {
		t.Fatalf("image default missing: %v", plan.Args)
	}
	if len(plan.Env) != 1 || plan.Env[0] != "ASSISTANT_DASHBOARD_PORT=9220" {
		t.Fatalf("dashboard env: %v", plan.Env)
	}
}

func TestPlanLauncherFallbackKeepsCLIOverrides(t *testing.T) {
	plan := PlanLauncherFallback(
		[]string{"--profile", "maintainer", "--image", "cli:img", "--no-openshell"},
		Flags{Profile: "maintainer", Image: "cli:img", NoOpenShell: true},
		config.File{Runtime: "docker", Profile: "contributor", Image: "cfg:img", DashboardPort: 9220},
		func(k string) string {
			if k == "ASSISTANT_DASHBOARD_PORT" {
				return "9300"
			}
			return ""
		},
	)
	if count := countFlag(plan.Args, "--no-openshell"); count != 1 {
		t.Fatalf("no-openshell count %d: %v", count, plan.Args)
	}
	if launcherImageArg(plan.Args) != "cli:img" {
		t.Fatalf("CLI image should win: %v", plan.Args)
	}
	if countFlag(plan.Args, "--profile") != 1 {
		t.Fatalf("CLI profile should win: %v", plan.Args)
	}
	if len(plan.Env) != 0 {
		t.Fatalf("env dashboard already set: %v", plan.Env)
	}
}

func countFlag(args []string, flag string) int {
	n := 0
	for _, a := range args {
		if a == flag {
			n++
		}
	}
	return n
}
