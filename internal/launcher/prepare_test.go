package launcher

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// docker fakes the docker calls Prepare makes. tar is what `docker run ... tar` streams; nil fails the run.
type docker struct {
	pullErr error
	present bool
	tar     []byte
	streams int
}

func (d *docker) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }

func (d *docker) Output(_ context.Context, _ string, args ...string) (string, error) {
	switch args[0] {
	case "info":
		return "28.0.1", nil
	case "pull":
		if d.pullErr == nil {
			d.present = true
		}
		return "", d.pullErr
	case "image":
		if !d.present {
			return "", errors.New("no such image")
		}
		return "sha256:0123456789abcdef0123 v0.3.0", nil
	}
	return "", errors.New("unexpected: " + strings.Join(args, " "))
}

func (d *docker) Stream(_ context.Context, read func(io.Reader) error, _ io.Writer, _ string, _ ...string) error {
	d.streams++
	if d.tar == nil {
		return errors.New("exit status 2")
	}
	return read(bytes.NewReader(d.tar))
}

func launcherTar(t *testing.T) []byte {
	return archive(t,
		entry{name: "launcher/", typ: tar.TypeDir, mode: 0o755},
		entry{name: "launcher/assistant", typ: tar.TypeReg, mode: 0o755, body: "#!/bin/bash\n"},
	).Bytes()
}

func TestPrepareCachesPerImage(t *testing.T) {
	d := &docker{tar: launcherTar(t)}
	o := Options{Image: "img", CacheDir: t.TempDir(), Stderr: io.Discard}
	first, err := Prepare(context.Background(), d, o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first, "0123456789abcdef") || !strings.HasSuffix(first, "assistant") {
		t.Errorf("path: %s", first)
	}
	second, err := Prepare(context.Background(), d, o)
	if err != nil || second != first {
		t.Fatalf("second run: %s %v", second, err)
	}
	if d.streams != 1 {
		t.Errorf("extracted %d times, want once", d.streams)
	}
}

func TestPrepareFallsBackToLocalImage(t *testing.T) {
	d := &docker{pullErr: errors.New("offline"), present: true, tar: launcherTar(t)}
	var stderr bytes.Buffer
	if _, err := Prepare(context.Background(), d, Options{Image: "img", CacheDir: t.TempDir(), Stderr: &stderr}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "using the local copy") {
		t.Errorf("stderr: %q", stderr.String())
	}
}

func TestPrepareErrors(t *testing.T) {
	cases := map[string]*docker{
		"no image":    {pullErr: errors.New("offline")},
		"no launcher": {},
		"not executable": {tar: archive(t,
			entry{name: "launcher/assistant", typ: tar.TypeReg, mode: 0o644, body: "x"}).Bytes()},
	}
	for name, d := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Prepare(context.Background(), d, Options{Image: "img", CacheDir: t.TempDir(), Stderr: io.Discard}); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
