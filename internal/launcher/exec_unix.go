//go:build unix

package launcher

import "syscall"

// Exec replaces kai with the launcher, so the launcher owns the terminal and its signals, as when install.sh runs it.
func Exec(path string, args []string, env []string) error {
	return syscall.Exec(path, append([]string{path}, args...), env)
}
