package run

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadSecretNonTTY(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "in")
	if err := os.WriteFile(path, []byte("ghp_secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var errw bytes.Buffer
	got, err := readSecret(f, &errw, "GitHub token", false)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ghp_secret" {
		t.Fatalf("got %q", got)
	}
	if errw.String() != "  GitHub token: " {
		t.Fatalf("prompt: %q", errw.String())
	}
}
