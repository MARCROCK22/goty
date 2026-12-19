// Command goty is a drop-in replacement for the go command that also builds
// .gty files.
//
// Use it exactly like go:
//
//	goty run main.gty
//	goty build ./...
//	goty test ./...
//
// Any Go program works unchanged. `goty fmt` formats the .gty files too (see
// `goty help fmt`). Subcommands that do not load packages, such as `goty env`,
// are passed straight to go.
package main

import (
	"os"

	"github.com/MARCROCK22/goty/internal/driver"
)

func main() {
	os.Exit(driver.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
