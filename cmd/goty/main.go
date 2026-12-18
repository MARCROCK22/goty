// Command goty is a drop-in replacement for the go command that also builds
// .goty files.
//
// Use it exactly like go:
//
//	goty run main.goty
//	goty build ./...
//	goty test ./...
//
// Any Go program works unchanged. `goty fmt` formats the .goty files too (see
// `goty help fmt`). Subcommands that do not load packages, such as `goty env`,
// are passed straight to go.
package main

import (
	"os"

	"goty/internal/driver"
)

func main() {
	os.Exit(driver.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
