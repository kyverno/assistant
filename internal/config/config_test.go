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

func TestPathXDG(t *testing.T) {
	got, err := pathFrom(func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return "/xdg"
		}
		return ""
	}, func() (string, error) { return "/home/alice", nil })
	if err != nil || got != "/xdg/kai/config.yaml" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestPathHomeConfig(t *testing.T) {
	got, err := pathFrom(func(string) string { return "" }, func() (string, error) { return "/home/alice", nil })
	if err != nil || got != "/home/alice/.config/kai/config.yaml" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestPathEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/custom/xdg")
	got, err := Path()
	if err != nil || got != "/custom/xdg/kai/config.yaml" {
		t.Fatalf("%q %v", got, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/Users/alice")
	got, err = Path()
	if err != nil || got != "/Users/alice/.config/kai/config.yaml" {
		t.Fatalf("home: %q %v", got, err)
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
