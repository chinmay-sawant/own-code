//go:build !js

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/chinmay-sawant/own-code/internal/mcpserver"
)

// runMCP serves own-code's read-only MCP tools on stdio. Stdout carries the
// protocol, so everything else goes to stderr.
func runMCP(args []string, in io.Reader, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("own-code mcp", flag.ContinueOnError)
	flags.SetOutput(errOut)
	root := flags.String("root", ".", "project folder the tools may read")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(errOut, "own-code mcp: unexpected argument %q\n", flags.Arg(0))
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcpserver.Serve(ctx, *root, in, out); err != nil && !errors.Is(err, context.Canceled) {
		_, _ = fmt.Fprintf(errOut, "own-code mcp: %v\n", err)
		return 1
	}
	return 0
}
