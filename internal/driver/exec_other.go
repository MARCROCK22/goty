//go:build !unix

package driver

import "io"

// execTool runs command and returns its exit code.
func execTool(command []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return execCommand(command, stdin, stdout, stderr)
}
