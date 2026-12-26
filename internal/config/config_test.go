package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissing(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil || c != (File{}) {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "# kai\nprofile: contributor\nimage: assistant:dev\ndashboard_port: 9220\nruntime: docker\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Profile != "contributor" || c.Image != "assistant:dev" || c.DashboardPort != 9220 || c.Runtime != "docker" {
		t.Fatalf("%+v", c)
	}
}
