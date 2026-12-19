// goty-lsp is the language server for goty: it serves .go and .gty files
// over standard input and output, wrapping gopls.
//
// Usage:
//
//	goty-lsp [gopls flags]
//
// The flags go to gopls as they are. goty-lsp runs the gopls in $GOTY_GOPLS,
// or the version it is made for, which it installs in goty's cache the first
// time. With GOTY_LSP_TRACE set to a file name, goty-lsp appends every
// message it gets and sends to that file.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/MARCROCK22/goty/internal/lsp"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	gopls, err := lsp.FindGopls(os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "goty-lsp: %v\n", err)
		os.Exit(1)
	}
	opts := lsp.Options{
		Gopls:     gopls,
		GoplsArgs: os.Args[1:],
		Stderr:    os.Stderr,
	}
	if name := os.Getenv("GOTY_LSP_TRACE"); name != "" {
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintf(os.Stderr, "goty-lsp: %v\n", err)
			os.Exit(1)
		}
		defer f.Close()
		opts.Trace = f
	}
	err = lsp.Serve(ctx, os.Stdin, os.Stdout, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "goty-lsp: %v\n", err)
		os.Exit(1)
	}
}
