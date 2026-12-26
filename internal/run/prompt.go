package run

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// TTY asks on the process terminal.
type TTY struct{}

func (TTY) IsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func (TTY) ReadLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s), err
}

func (TTY) ReadSecret(prompt string) (string, error) {
	return readSecret(os.Stdin, os.Stderr, prompt, term.IsTerminal(int(os.Stdin.Fd())))
}

// readSecret reads a credential. On a TTY it turns echo off, restores the terminal afterwards,
// and prints a newline. Off a TTY (pipes, tests) it falls back to a plain line.
func readSecret(in *os.File, errw io.Writer, prompt string, tty bool) (string, error) {
	fmt.Fprintf(errw, "  %s: ", prompt)
	if tty {
		b, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(errw)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	s, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return strings.TrimSpace(s), err
	}
	return strings.TrimSpace(s), nil
}
