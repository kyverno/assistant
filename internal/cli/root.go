// Package cli is kai's command tree.
package cli

import (
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kyverno/assistant/internal/sys"
)

// LongName is the alias brew installs next to kai.
const LongName = "kyverno-assistant"

// New returns the root command. argv0 is os.Args[0]: invoked as kyverno-assistant, kai names itself that way in help.
func New(argv0 string) *cobra.Command {
	name := "kai"
	if strings.HasPrefix(filepath.Base(argv0), LongName) {
		name = LongName
	}
	r := sys.Exec{}
	root := &cobra.Command{
		Use:   name,
		Short: "Run and manage the Kyverno maintainer and contributor assistants",
		Long: name + " runs the maintainer and contributor assistants in an OpenShell sandbox, and manages them.\n\n" +
			"Run it with no command to start the assistant (the same as `" + name + " run`).",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAssistant(cmd, r, nil)
		},
	}
	root.AddCommand(newRun(r), newInit(r), newSetup(r), newVersion(r), newDoctor(r))
	return root
}
