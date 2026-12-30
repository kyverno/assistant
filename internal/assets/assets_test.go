package assets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedFilesMatchContainer(t *testing.T) {
	root := filepath.Join("..", "..", "container")
	pairs := [][2]string{
		{"policy.yaml", "policy.yaml"},
		{"restore-state.sh", "restore-state.sh"},
		{"providers/anthropic.yaml", "providers/anthropic.yaml"},
		{"providers/nvidia.yaml", "providers/nvidia.yaml"},
		{"providers/openai.yaml", "providers/openai.yaml"},
		{"providers/repo-github.yaml", "providers/repo-github.yaml"},
		{"providers/repo-github-contributor.yaml", "providers/repo-github-contributor.yaml"},
		{"providers/slack.yaml", "providers/slack.yaml"},
	}
	for _, p := range pairs {
		want, err := os.ReadFile(filepath.Join(root, p[1]))
		if err != nil {
			t.Fatal(err)
		}
		got, err := FS.ReadFile(p[0])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s drifted from container/%s", p[0], p[1])
		}
	}
}

func TestAccessors(t *testing.T) {
	if b, err := Policy(); err != nil || len(b) == 0 {
		t.Fatalf("policy: %v %d", err, len(b))
	}
	if b, err := RestoreState(); err != nil || len(b) == 0 {
		t.Fatalf("restore: %v %d", err, len(b))
	}
	if b, err := Provider("slack.yaml"); err != nil || len(b) == 0 {
		t.Fatalf("provider: %v %d", err, len(b))
	}
}
