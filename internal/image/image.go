// Package image reads facts about the sandbox image from the local Docker.
package image

import (
	"context"

	"github.com/kyverno/assistant/internal/sys"
	"github.com/kyverno/assistant/internal/version"
)

// VersionLabel is the label the image build sets from the release tag.
const VersionLabel = "org.opencontainers.image.version"

// Info is what the local Docker knows about an image.
type Info struct {
	Present bool
	ID      string // sha256:...
	Version string // VersionLabel, "" if the image predates the label
}

// Inspect returns Info for ref without pulling it.
func Inspect(ctx context.Context, r sys.Runner, ref string) Info {
	out, err := r.Output(ctx, "docker", "image", "inspect", "--format",
		`{{.Id}} {{index .Config.Labels "`+VersionLabel+`"}}`, ref)
	if err != nil || out == "" {
		return Info{}
	}
	info := Info{Present: true}
	id, ver, _ := cut(out)
	info.ID, info.Version = id, ver
	// Images before v0.3.0 carry the base image's label (the Ubuntu release, such as 26.04), not ours.
	if !version.IsRelease(info.Version) {
		info.Version = ""
	}
	return info
}

func cut(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
