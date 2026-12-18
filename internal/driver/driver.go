// Package driver implements the goty command, a drop-in replacement for the go
// command that also understands .goty files.
//
// goty runs the real go command with the same arguments. For the commands
// that load packages (build, install, list, run, test, vet, get, mod tidy,
// mod vendor, mod why, work sync, work vendor) it first translates every
// .goty file into Go and passes the translations through go's -overlay flag:
// the go command then sees a virtual NAME.go file next to each NAME.goty,
// and nothing is written into the user's project.
package driver

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// Main runs goty with the given arguments (without the program name) and
// returns the process exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	goBin, err := exec.LookPath("go")
	if err != nil {
		fmt.Fprintf(stderr, "goty: cannot find the go command: %v\n", err)
		return 1
	}
	env := os.Environ()

	goArgs := args
	if sub, rest := overlayCommand(args); sub != "" {
		inv := parse(sub, rest)
		if inv.userOverlay == "" {
			inv.userOverlay = goflagsOverlay(os.Getenv("GOFLAGS"))
		}
		workDir, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "goty: %v\n", err)
			return 1
		}
		if inv.chdir != "" {
			if filepath.IsAbs(inv.chdir) {
				workDir = inv.chdir
			} else {
				workDir = filepath.Join(workDir, inv.chdir)
			}
		}
		ov, err := prepareOverlay(goBin, workDir, inv, env)
		if err != nil {
			fmt.Fprintf(stderr, "goty: %v\n", err)
			return 1
		}
		if ov != nil {
			defer ov.remove()
			goArgs = inv.command(ov.path)
			// For run, the program inherits go's stderr: filtering it would
			// put a pipe between the program and the terminal. Every other
			// overlay command writes only toolchain messages to stderr.
			if inv.sub != "run" {
				f := newOverlayFilter(stderr, ov.dir)
				defer f.Flush()
				stderr = f
			}
		}
	}
	return runGo(goBin, goArgs, env, stdin, stdout, stderr)
}

// goflagsOverlay returns the value of an -overlay setting in GOFLAGS, or "".
// goty passes its own -overlay on the command line, which takes precedence
// over GOFLAGS, so a GOFLAGS overlay must be merged into goty's.
func goflagsOverlay(goflags string) string {
	for _, f := range strings.Fields(goflags) {
		if name, val, hasVal, ok := splitFlag(f); ok && name == "overlay" && hasVal {
			return val
		}
	}
	return ""
}

// runGo runs the go command and returns its exit code.
//
// An interrupt from the terminal (Ctrl-C) reaches the whole process group, so
// go and the program it runs receive it directly. goty ignores it, like `go
// run` does, so that it can wait for go to finish, remove its temporary files
// and return go's exit code. Other termination signals are forwarded to go.
func runGo(goBin string, args, env []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(goBin, args...)
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "goty: %v\n", err)
		return 1
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				if s != os.Interrupt {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)

	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		return 1 // go was killed by a signal
	}
	fmt.Fprintf(stderr, "goty: %v\n", err)
	return 1
}
