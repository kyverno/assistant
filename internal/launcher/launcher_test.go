package launcher

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type entry struct {
	name string
	typ  byte
	mode int64
	body string
}

func archive(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Size: int64(len(e.body))}
		if e.typ == tar.TypeSymlink {
			h.Linkname, h.Size = "/etc/passwd", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestExtract(t *testing.T) {
	dir := t.TempDir()
	buf := archive(t,
		entry{name: "launcher/", typ: tar.TypeDir, mode: 0o755},
		entry{name: "launcher/assistant", typ: tar.TypeReg, mode: 0o755, body: "#!/bin/bash\n"},
		entry{name: "launcher/providers/repo-github.yaml", typ: tar.TypeReg, mode: 0o644, body: "x: 1\n"},
	)
	if err := Extract(buf, dir); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, Entry))
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("launcher not executable: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "launcher/providers/repo-github.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejects(t *testing.T) {
	cases := map[string]entry{
		"escape":       {name: "launcher/../../evil", typ: tar.TypeReg, mode: 0o644, body: "x"},
		"absolute":     {name: "/etc/evil", typ: tar.TypeReg, mode: 0o644, body: "x"},
		"outside":      {name: "other/file", typ: tar.TypeReg, mode: 0o644, body: "x"},
		"symlink":      {name: "launcher/link", typ: tar.TypeSymlink, mode: 0o777},
		"prefix-trick": {name: "launcher-evil/file", typ: tar.TypeReg, mode: 0o644, body: "x"},
	}
	for name, e := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Extract(archive(t, e), t.TempDir()); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestImageArg(t *testing.T) {
	if got := ImageArg([]string{"--profile", "maintainer", "--image", "assistant:dev"}); got != "assistant:dev" {
		t.Errorf("got %q", got)
	}
	if got := ImageArg([]string{"--image"}); got != "" {
		t.Errorf("dangling flag: got %q", got)
	}
}
