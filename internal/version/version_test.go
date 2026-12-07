package version

import (
	"strings"
	"testing"
)

func TestDefaultImage(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })

	t.Setenv("ASSISTANT_IMAGE", "")
	Version = "dev"
	if got := DefaultImage(); got != ImageRepository+":latest" {
		t.Errorf("dev build: got %q", got)
	}
	Version = "v0.3.0"
	if got := DefaultImage(); got != ImageRepository+":v0.3.0" {
		t.Errorf("release build: got %q", got)
	}
	t.Setenv("ASSISTANT_IMAGE", "assistant:dev")
	if got := DefaultImage(); got != "assistant:dev" {
		t.Errorf("override: got %q", got)
	}
}

func TestSkew(t *testing.T) {
	cases := []struct {
		cli, image, want string
	}{
		{"v0.3.0", "v0.3.4", ""},
		{"v0.3.1-rc1", "v0.3.0", ""},
		{"dev", "v0.3.0", ""},
		{"v0.3.0", "dev", ""},
		{"v0.3.0", "v0.4.0", "brew upgrade"},
		{"v1.0.0", "v0.9.9", "kai run --upgrade"},
	}
	for _, c := range cases {
		got := Skew(c.cli, c.image)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("Skew(%q, %q) = %q, want containing %q", c.cli, c.image, got, c.want)
		}
	}
}
