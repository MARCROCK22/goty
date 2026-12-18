//go:build unix

package driver

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// execTool runs command in place of this process, which returns only if it
// cannot: go runs goty before every tool of a build, and must not wait for two
// processes each time.
func execTool(command []string, _ io.Reader, _, stderr io.Writer) int {
	path, err := exec.LookPath(command[0])
	if err == nil {
		err = syscall.Exec(path, command, os.Environ())
	}
	fmt.Fprintf(stderr, "goty: %s: %v\n", command[0], err)
	return 1
}
