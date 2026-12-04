package cli

import (
	"errors"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/kyverno/assistant/internal/launcher"
	"github.com/kyverno/assistant/internal/sys"
	"github.com/kyverno/assistant/internal/version"
)

func newRun(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:   "run [launcher options]",
		Short: "Start the assistant (pulls the image, sets up the sandbox, and opens the chat)",
		Long: `Start the assistant. kai runs the launcher that ships in the image, so the launcher and the image always come from the
same release. Every option goes to the launcher; ` + "`kai run --help`" + ` lists them. Common ones:

  --profile maintainer|contributor   which assistant
  --image IMAGE                      the image (default: the one released with kai, or $ASSISTANT_IMAGE)
  --upgrade                          recreate the sandbox from the image and keep your state
  --provider anthropic|openai|nvidia also use this model provider
  --no-openshell                     plain Docker instead of OpenShell (less protection)`,
		Example:            "  kai run --profile maintainer\n  kai run --upgrade",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLauncher(cmd, r, args)
		},
	}
}

func newInit(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:                "init [owner/repo ...]",
		Short:              "Write your organisation pack by answering questions (needs gh and python3)",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLauncher(cmd, r, append([]string{"init"}, args...))
		},
	}
}

func newSetup(r sys.Runner) *cobra.Command {
	return &cobra.Command{
		Use:                "setup owner/repo",
		Short:              "See what a repository lacks (pack, PR automation) and set it up (needs gh and python3)",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLauncher(cmd, r, append([]string{"setup"}, args...))
		},
	}
}

// runLauncher copies the launcher out of the image (cached per image) and replaces kai with it.
func runLauncher(cmd *cobra.Command, r sys.Runner, args []string) error {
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
	env := append(os.Environ(), "ASSISTANT_IMAGE="+img)
	return launcher.Exec(path, args, env)
}
