// Package assets holds the launcher files kai embeds so `kai run` does not copy them out of the image.
// They must stay identical to container/policy.yaml, container/providers/*.yaml and container/restore-state.sh.
package assets

import "embed"

//go:embed policy.yaml restore-state.sh providers/*.yaml
var FS embed.FS

// Policy is the sandbox network and filesystem policy.
func Policy() ([]byte, error) { return FS.ReadFile("policy.yaml") }

// RestoreState is the script `--upgrade` uploads into the new sandbox.
func RestoreState() ([]byte, error) { return FS.ReadFile("restore-state.sh") }

// Provider returns a provider profile by file name, such as "repo-github.yaml".
func Provider(name string) ([]byte, error) { return FS.ReadFile("providers/" + name) }
