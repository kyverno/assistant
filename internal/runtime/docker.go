package runtime

import (
	"context"

	"github.com/kyverno/assistant/internal/sys"
)

// Docker is the Docker CLI.
type Docker struct {
	R sys.Runner
}

// InfoOK reports whether `docker info` succeeds.
func (d Docker) InfoOK(ctx context.Context) bool {
	_, err := d.R.Output(ctx, "docker", "info")
	return err == nil
}

// Platform is `docker version --format '{{.Server.Platform.Name}}'`.
func (d Docker) Platform(ctx context.Context) string {
	out, _ := d.R.Output(ctx, "docker", "version", "--format", "{{.Server.Platform.Name}}")
	return out
}

// OperatingSystem is `docker info --format '{{.OperatingSystem}}'`.
func (d Docker) OperatingSystem(ctx context.Context) string {
	out, _ := d.R.Output(ctx, "docker", "info", "--format", "{{.OperatingSystem}}")
	return out
}

// ImagePresent reports whether the image is already local.
func (d Docker) ImagePresent(ctx context.Context, image string) bool {
	_, err := d.R.Output(ctx, "docker", "image", "inspect", image)
	return err == nil
}

// Pull pulls image.
func (d Docker) Pull(ctx context.Context, image string) error {
	_, err := d.R.Output(ctx, "docker", "pull", image)
	return err
}
