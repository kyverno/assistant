// Command kai runs and manages the Kyverno maintainer and contributor assistants. Homebrew also installs it as
// kyverno-assistant.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/kyverno/assistant/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := cli.New(os.Args[0]).ExecuteContext(ctx)
	stop()
	if err != nil {
		if msg := err.Error(); msg != "" {
			fmt.Fprintln(os.Stderr, "error:", msg)
		}
		os.Exit(1)
	}
}
