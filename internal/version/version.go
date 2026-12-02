// Package version holds the build information that GoReleaser sets with -ldflags, and the image a build uses by default.
package version

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
)

// Set at build time: -X github.com/kyverno/assistant/internal/version.Version=v0.3.0 (and Commit, Date).
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// ImageRepository is where the release workflow publishes the sandbox image.
const ImageRepository = "ghcr.io/kyverno/assistant"

var releaseRE = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?$`)

// IsRelease reports whether v is a release tag such as v0.3.0 or v0.3.0-rc1.
func IsRelease(v string) bool { return releaseRE.MatchString(v) }

// DefaultImage is the image this build starts: $ASSISTANT_IMAGE if set, else the image released with this build, else
// :latest for a development build. Pinning to the CLI's own version keeps the CLI and the launcher in the image in step.
func DefaultImage() string {
	if img := os.Getenv("ASSISTANT_IMAGE"); img != "" {
		return img
	}
	if IsRelease(Version) {
		return ImageRepository + ":" + Version
	}
	return ImageRepository + ":latest"
}

// Skew compares the CLI version with an image version. It returns "" when they are compatible (same major and minor,
// or either is not a release), and otherwise a sentence that says which one to update.
func Skew(cli, image string) string {
	c, okc := majorMinor(cli)
	i, oki := majorMinor(image)
	if !okc || !oki || c == i {
		return ""
	}
	if less(c, i) {
		return fmt.Sprintf("the image (%s) is newer than kai (%s): run `brew upgrade kai`", image, cli)
	}
	return fmt.Sprintf("the image (%s) is older than kai (%s): run `kai run --upgrade`", image, cli)
}

func majorMinor(v string) ([2]int, bool) {
	m := releaseRE.FindStringSubmatch(v)
	if m == nil {
		return [2]int{}, false
	}
	maj, _ := strconv.Atoi(m[1])
	mnr, _ := strconv.Atoi(m[2])
	return [2]int{maj, mnr}, true
}

func less(a, b [2]int) bool { return a[0] < b[0] || (a[0] == b[0] && a[1] < b[1]) }
