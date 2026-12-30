package run

import (
	"fmt"
	"slices"

	"github.com/kyverno/assistant/internal/config"
)

// LauncherPlan is the argv and extra environment passed to the image launcher on fallback.
type LauncherPlan struct {
	Args []string
	Env  []string
}

// PlanLauncherFallback forwards config defaults into the bash launcher invocation.
// runtime: docker becomes --no-openshell. Profile, image and dashboard port from the config
// are added when the CLI did not already set them.
func PlanLauncherFallback(cliArgs []string, flags Flags, cfg config.File, getenv func(string) string) LauncherPlan {
	args := append([]string{}, cliArgs...)
	if flags.Profile == "" && cfg.Profile != "" && !slices.Contains(args, "--profile") {
		args = append([]string{"--profile", cfg.Profile}, args...)
	}
	if flags.Image == "" && cfg.Image != "" && launcherImageArg(args) == "" {
		args = append(args, "--image", cfg.Image)
	}
	if (flags.NoOpenShell || cfg.Runtime == "docker") && !slices.Contains(args, "--no-openshell") {
		args = append(args, "--no-openshell")
	}
	var env []string
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if cfg.DashboardPort > 0 && getenv("ASSISTANT_DASHBOARD_PORT") == "" {
		env = append(env, fmt.Sprintf("ASSISTANT_DASHBOARD_PORT=%d", cfg.DashboardPort))
	}
	return LauncherPlan{Args: args, Env: env}
}

func launcherImageArg(args []string) string {
	for i, a := range args {
		if a == "--image" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}
