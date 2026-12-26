package run

import (
	"bytes"
	"strings"
	"testing"
)

func TestTTYReadsSequentialLinesAndSecrets(t *testing.T) {
	in := strings.NewReader("kyverno/assistant\nghp_one\nsecond-line\nghp_two\n")
	var errw bytes.Buffer
	tty := &TTY{in: in, errw: &errw}
	line, err := tty.ReadLine("repo: ")
	if err != nil || line != "kyverno/assistant" {
		t.Fatalf("line1: %q %v", line, err)
	}
	secret, err := tty.readSecret("GitHub token", false)
	if err != nil || secret != "ghp_one" {
		t.Fatalf("secret1: %q %v", secret, err)
	}
	line, err = tty.ReadLine("again: ")
	if err != nil || line != "second-line" {
		t.Fatalf("line2: %q %v", line, err)
	}
	secret, err = tty.readSecret("Slack bot token", false)
	if err != nil || secret != "ghp_two" {
		t.Fatalf("secret2: %q %v", secret, err)
	}
}
