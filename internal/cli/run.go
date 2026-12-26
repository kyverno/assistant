package cli

import (
	"errors"
	"os"
	"runtime"
	"slices"

	"github.com/spf13/cobra"

	"github.com/kyverno/assistant/internal/config"
	"github.com/kyverno/assistant/internal/launcher"
	"github.com/kyverno/assistant/internal/run"
	"github.com/kyverno/assistant/internal/sys"
	"github.com/kyverno/assistant/internal/version"
)

func newRun(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:   "run [launcher options]",
		Short: "Start the assistant (pulls the image, sets up the sandbox, and opens the chat)",
		Long: `Start the assistant. kai does the work the bash launcher used to do: Docker and OpenShell checks, provider
profiles, the GitHub token, the sandbox, its network policy, and the chat. Every option matches the launcher;
` + "`kai run --help`" + ` lists them. Common ones:

  --profile maintainer|contributor   which assistant
  --image IMAGE                      the image (default: the one released with kai, or $ASSISTANT_IMAGE)
  --upgrade                          recreate the sandbox from the image and keep your state
  --provider anthropic|openai|nvidia also use this model provider
  --no-openshell                     plain Docker instead of OpenShell (less protection)`,
		Example:            "  kai run --profile maintainer\n  kai run --upgrade",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAssistant(cmd, r, args)
		},
	}
}

func newInit(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:                "init [owner/repo ...]",
		Short:              "Write your organisation pack by answering questions (needs gh and python3)",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLauncher(cmd, r, append([]string{"init"}, args...), nil)
		},
	}
}

func newSetup(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:                "setup owner/repo",
		Short:              "See what a repository lacks (pack, PR automation) and set it up (needs gh and python3)",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLauncher(cmd, r, append([]string{"setup"}, args...), nil)
		},
	}
}

func runAssistant(cmd *cobra.Command, r sys.Runner, args []string) error {
	flags, err := run.Parse(args)
	if err != nil {
		return err
	}
	cfgPath, _ := config.Path()
	h := run.Host{
		Runner: r, Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr(), Prompt: run.TTY{},
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, ConfigPath: cfgPath, CLIVersion: version.Version,
	}
	err = run.Execute(cmd.Context(), h, flags)
	if run.Fallback(err) {
		cfg := config.File{}
		if cfgPath != "" {
			cfg, _ = config.Load(cfgPath)
		}
		plan := run.PlanLauncherFallback(args, flags, cfg, os.Getenv)
		return runLauncher(cmd, r, plan.Args, plan.Env)
	}
	return err
}

// runLauncher copies the launcher out of the image (cached per image) and replaces kai with it.
// `kai init`, `kai setup` and `kai run --no-openshell` still use it for one release.
func runLauncher(cmd *cobra.Command, r sys.Runner, args []string, extraEnv []string) error {
	if slices.Contains(args, "--build") {
		return errors.New("--build needs a clone of kyverno/assistant: run `make run ARGS=...` there instead")
	}
	img := launcher.ImageArg(args)
	if img == "" {
		img = version.DefaultImage()
	}
	path, err := launcher.Prepare(cmd.Context(), r, launcher.Options{Image: img, Stderr: cmd.ErrOrStderr()})
	if err != nil {
		return err
	}
	env := append(os.Environ(), extraEnv...)
	env = append(env, "ASSISTANT_IMAGE="+img)
	return launcher.Exec(path, args, env)
}
