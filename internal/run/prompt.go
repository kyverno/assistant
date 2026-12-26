package run

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// TTY asks on the process terminal. One bufio.Reader is reused so a piped
// invocation does not lose answers that the first prompt buffered ahead.
type TTY struct {
	in     io.Reader
	errw   io.Writer
	file   *os.File
	reader *bufio.Reader
}

// NewTTY asks on os.Stdin and writes prompts to os.Stderr.
func NewTTY() *TTY {
	return &TTY{in: os.Stdin, errw: os.Stderr, file: os.Stdin}
}

func (t *TTY) ensure() {
	if t.in == nil {
		t.in = os.Stdin
	}
	if t.errw == nil {
		t.errw = os.Stderr
	}
	if t.reader == nil {
		t.reader = bufio.NewReader(t.in)
	}
}

func (t *TTY) IsTerminal() bool {
	if t.file != nil {
		return term.IsTerminal(int(t.file.Fd()))
	}
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func (t *TTY) ReadLine(prompt string) (string, error) {
	t.ensure()
	fmt.Fprintf(t.errw, "%s", prompt)
	s, err := t.reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return strings.TrimSpace(s), err
	}
	return strings.TrimSpace(s), nil
}

func (t *TTY) ReadSecret(prompt string) (string, error) {
	t.ensure()
	return t.readSecret(prompt, t.IsTerminal())
}

// readSecret reads a credential. On a TTY it turns echo off, restores the terminal afterwards,
// and prints a newline. Off a TTY (pipes, tests) it falls back to the shared line reader.
func (t *TTY) readSecret(prompt string, tty bool) (string, error) {
	fmt.Fprintf(t.errw, "  %s: ", prompt)
	if tty && t.file != nil {
		b, err := term.ReadPassword(int(t.file.Fd()))
		fmt.Fprintln(t.errw)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	s, err := t.reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return strings.TrimSpace(s), err
	}
	return strings.TrimSpace(s), nil
}
