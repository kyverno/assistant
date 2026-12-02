//go:build !unix

package launcher

import (
	"errors"
	"os"
	"os/exec"
)

// Exec runs the launcher (a bash script) with bash, and exits with its status. On Windows, run kai from WSL2.
func Exec(path string, args []string, env []string) error {
	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, env
	err := cmd.Run()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		os.Exit(ee.ExitCode())
	}
	if err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
