// Package launcher runs the launcher that ships inside the sandbox image (/opt/kyverno/launcher), the same way install.sh
// does, so the launcher and the image it starts come from the same release. kai caches each launcher by image ID, so it
// copies it out once per image instead of on every run.
//
// This is the bridge for phase 1: later phases move the launcher's work into kai itself.
package launcher

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kyverno/assistant/internal/image"
	"github.com/kyverno/assistant/internal/sys"
)

// Entry is the launcher's script, relative to the extracted directory.
const Entry = "launcher/assistant"

// Options control Prepare.
type Options struct {
	Image    string
	CacheDir string    // where launchers are kept; defaults to <user cache dir>/kai/launcher
	Stderr   io.Writer // progress messages
}

// Prepare pulls the image (falling back to a local copy when the pull fails), and returns the path of its launcher,
// extracting it first if this image's launcher is not cached yet.
func Prepare(ctx context.Context, r sys.Runner, o Options) (string, error) {
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if _, err := r.LookPath("docker"); err != nil {
		return "", errors.New("docker is not installed: https://docs.docker.com/get-docker/")
	}
	if _, err := r.Output(ctx, "docker", "info", "--format", "{{.ServerVersion}}"); err != nil {
		return "", errors.New("docker is not running: start Docker and try again")
	}
	if _, err := r.Output(ctx, "docker", "pull", "-q", o.Image); err != nil {
		if !image.Inspect(ctx, r, o.Image).Present {
			return "", fmt.Errorf("could not pull %s, and there is no local copy of it", o.Image)
		}
		fmt.Fprintf(o.Stderr, "could not pull %s; using the local copy\n", o.Image)
	}
	info := image.Inspect(ctx, r, o.Image)
	if !info.Present {
		return "", fmt.Errorf("%s is not available locally after the pull", o.Image)
	}
	dir := o.CacheDir
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "kai", "launcher")
	}
	key := strings.TrimPrefix(info.ID, "sha256:")
	if len(key) > 16 {
		key = key[:16]
	}
	final := filepath.Join(dir, key)
	entry := filepath.Join(final, filepath.FromSlash(Entry))
	if st, err := os.Stat(entry); err == nil && st.Mode()&0o111 != 0 {
		return entry, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, "extract-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", o.Image, "tar", "-C", "/opt/kyverno", "-c", "launcher")
	cmd.Stderr = o.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	xerr := Extract(out, tmp)
	_, _ = io.Copy(io.Discard, out)
	if werr := cmd.Wait(); werr != nil || xerr != nil {
		return "", fmt.Errorf("%s has no launcher at /opt/kyverno/launcher (v0.2.1 or later has one): %w", o.Image, errors.Join(werr, xerr))
	}
	if st, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(Entry))); err != nil || st.Mode()&0o111 == 0 {
		return "", fmt.Errorf("the launcher from %s has no executable %s", o.Image, Entry)
	}
	if err := os.Rename(tmp, final); err != nil {
		// Another kai extracted the same image at the same time: use its copy.
		if _, serr := os.Stat(entry); serr != nil {
			return "", err
		}
	}
	return entry, nil
}

// Extract unpacks a tar stream into dir. It accepts only directories and regular files under launcher/, so a tampered
// archive cannot write outside dir or plant a symbolic link.
func Extract(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(filepath.FromSlash(h.Name))
		if !filepath.IsLocal(name) || (name != "launcher" && !strings.HasPrefix(name, "launcher"+string(filepath.Separator))) {
			return fmt.Errorf("unexpected path in launcher archive: %q", h.Name)
		}
		dst := filepath.Join(dir, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.FileInfo().Mode()&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(f, tr)
			if err := errors.Join(cerr, f.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected entry type in launcher archive: %q", h.Name)
		}
	}
}

// ImageArg returns the value of --image in args, or "" when it is not given. Like the launcher, it takes only the
// `--image IMAGE` form.
func ImageArg(args []string) string {
	for i, a := range args {
		if a == "--image" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}
