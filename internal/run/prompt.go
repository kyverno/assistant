package run

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// TTY asks on the process terminal.
type TTY struct{}

func (TTY) IsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func (TTY) ReadLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s), err
}

func (TTY) ReadSecret(prompt string) (string, error) {
	return TTY{}.ReadLine("  " + prompt + ": ")
}
