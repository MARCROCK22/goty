// Package driver implements the goty command, a drop-in replacement for the go
// command that also understands .gty files.
//
// goty runs the real go command with the same arguments. For the commands
// that load packages (build, install, list, run, test, vet, get, mod tidy,
// mod vendor, mod why, work sync, work vendor) it first translates every
// .gty file into Go and passes the translations through go's -overlay flag:
// the go command then sees a virtual NAME.go file next to each NAME.gty,
// and nothing is written into the user's project. goty also instruments the
// .gty files for -cover, which go does not do with an overlay (see
// coverWith), and formats them in goty fmt (see runFmt). goty export is the
// command that does write the translations (see runExport).
package driver

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
)

// usages has what goty help prints for the commands that are goty's own.
var usages = map[string]string{"fmt": fmtUsage, "export": exportUsage}

// Main runs goty with the given arguments (without the program name) and
// returns the process exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == toolexecCommand {
		return runTool(args[1:], stdin, stdout, stderr)
	}
	if len(args) == 2 && args[0] == "help" && usages[args[1]] != "" {
		fmt.Fprint(stdout, usages[args[1]])
		return 0
	}
	goBin, err := goCommand()
	if err != nil {
		fmt.Fprintf(stderr, "goty: cannot find the go command: %v\n", err)
		return 1
	}
	env := os.Environ()
	goflags := readGOFLAGS()

	if len(args) > 0 && args[0] == "fmt" {
		if code, handled := runFmt(goBin, args[1:], goflags, env, stdin, stdout, stderr); handled {
			return code
		}
		return runGo(goBin, args, env, stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "export" {
		return runExport(goBin, args[1:], goflags, env, stdout, stderr)
	}
	if len(args) > 1 && args[0] == "tool" && args[1] == "cover" {
		toolEnv, ov, err := toolCoverEnv(goBin, args[2:], goflags, env)
		if err != nil {
			fmt.Fprintf(stderr, "goty: %v\n", err)
			return 1
		}
		if ov != nil {
			defer ov.remove()
			if code, handled := runCoverFunc(goBin, args[2:], toolEnv, stdout, stderr); handled {
				return code
			}
		}
		return runGo(goBin, args, toolEnv, stdin, stdout, stderr)
	}

	goArgs := args
	after := func(code int) int { return code }
	if sub, rest := overlayCommand(args); sub != "" {
		inv := parse(sub, rest)
		if inv.userOverlay == "" {
			// goty passes its own -overlay on the command line, which takes
			// precedence over GOFLAGS, so one in GOFLAGS is merged into it.
			inv.userOverlay = goflagsValue(goflags, "overlay")
		}
		workDir, err := workingDir(inv.chdir)
		if err != nil {
			fmt.Fprintf(stderr, "goty: %v\n", err)
			return 1
		}
		ov, err := prepareOverlay(goBin, workDir, inv, env, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "goty: %v\n", err)
			return 1
		}
		if ov != nil {
			defer ov.remove()
			if err := ov.forVet(inv, goflags); err != nil {
				fmt.Fprintf(stderr, "goty: %v\n", err)
				return 1
			}
			if inv.cover || coverCommands[sub] && goflagsCover(goflags) {
				if err := ov.coverWith(inv, goflags); err != nil {
					fmt.Fprintf(stderr, "goty: %v\n", err)
					return 1
				}
			}
			goArgs = inv.command(ov.path)
			if sub == "vet" {
				stderr := stderr
				after = func(code int) int { return ov.checkExports(goBin, workDir, inv, goflags, env, stderr, code) }
			}
			// For run, the program inherits go's stderr: filtering it would
			// put a pipe between the program and the terminal. Every other
			// overlay command writes only toolchain messages to stderr.
			// But if there are errors of goty's that go can report, the
			// program may not even run.
			if inv.sub != "run" || ov.errors != nil {
				f := newOverlayFilter(stderr, ov, false)
				defer f.Flush()
				stderr = f
			}
			if ov.errors != nil && inv.hasFlag("json") {
				f := newOverlayFilter(stdout, ov, true)
				defer f.Flush()
				stdout = f
			}
		}
	}
	return after(runGo(goBin, goArgs, env, stdin, stdout, stderr))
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

// workingDir returns the name that the go command gives to the directory that it
// runs in, with -C chdir if it is not empty. With it, the name has no symbolic links,
// unless it is the one in PWD.
func workingDir(chdir string) (string, error) {
	dir, err := os.Getwd()
	if err != nil || chdir == "" {
		return dir, err
	}
	if !filepath.IsAbs(chdir) {
		chdir = dir + string(filepath.Separator) + chdir // not clean: link/.. is not the same as .
	}
	if runtime.GOOS != "windows" {
		if pwd := os.Getenv("PWD"); filepath.IsAbs(pwd) && sameDir(pwd, chdir) {
			return pwd, nil
		}
		if real, err := filepath.EvalSymlinks(chdir); err == nil {
			return real, nil
		}
	}
	return filepath.Clean(chdir), nil // if it does not exist, go says so
}

func sameDir(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}
