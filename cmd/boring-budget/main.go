package main

import (
	"fmt"
	"os"

	"boring-budget/internal/cli"
	"boring-budget/internal/cli/output"
	"boring-budget/internal/mcp"
)

// version is set by release builds via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	output.ResetProcessExitCode()
	mcp.Version = version

	if err := cli.NewRootCmd().Execute(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		code := output.CurrentProcessExitCode()
		if code > 0 {
			os.Exit(code)
		}
		os.Exit(1)
	}

	code := output.CurrentProcessExitCode()
	if code > 0 {
		os.Exit(code)
	}
}
