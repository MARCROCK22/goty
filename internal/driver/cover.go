package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/cover"
	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Coverage of .gty files.
//
// With -cover, go runs its cover tool on the source files of each package to
// write instrumented copies of them. The tool reads the files from disk and
// knows nothing of -overlay, so it does not find the virtual .go files. goty
// has go run its tools through goty, with the -toolexec flag: goty instruments
// the packages that have .gty files itself (package cover) and runs go's own
// tool for everything else.

// toolexecCommand is the first argument of goty when go runs a tool through
// it. Two more follow: the overlay's directory, and how many of the next
// arguments are the user's own -toolexec command. The rest is the command line
// as go would run it without goty.
const toolexecCommand = "-goty-toolexec"

// coverFile is what the toolexec mode needs to know of a .gty file. It is in
// the overlay's directory, next to the translation, with the name of the
// translation and coverSuffix.
type coverFile struct {
	Goty   string // the path of the .gty file
	Source string // the file with its contents: see userOverlay.source
	Text   []byte // the contents
	Map    *srcmap.Map
	Marks  []transpile.Mark
	Broken bool // the translation is there for its errors

	Added int // see translated.added
}

const coverSuffix = ".cover.json"

// coverWith makes inv, whose flags or GOFLAGS turn coverage on, instrument the
// .gty files of ov. goflags is the GOFLAGS setting.
func (ov *overlay) coverWith(inv *invocation, goflags []string) error {
	for _, f := range ov.files {
		data, err := json.Marshal(coverFile{
			Goty: f.goty, Source: f.source, Text: f.text, Map: f.result.Map, Marks: f.result.Marks, Broken: f.broken, Added: f.added,
		})
		if err != nil {
			return err
		}
		if err := os.WriteFile(f.path+coverSuffix, data, 0o644); err != nil {
			return err
		}
	}

	goty, err := os.Executable()
	if err != nil {
		return err
	}
	userCommand := goflagsValue(goflags, "toolexec")
	if inv.toolexec != nil {
		userCommand = *inv.toolexec
	}
	user, err := splitQuoted(userCommand)
	if err != nil {
		return nil // go reports it
	}
	command, err := joinQuoted(append([]string{goty, toolexecCommand, ov.dir, strconv.Itoa(len(user))}, user...))
	if err != nil {
		return fmt.Errorf("-toolexec: %v", err)
	}
	inv.toolexec = &command
	return nil
}

// runTool runs a tool of go as go asks for with the -toolexec flag coverWith
// sets. args are goty's arguments after toolexecCommand.
func runTool(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "cover: %v\n", err)
		return 1
	}
	if len(args) < 3 {
		return fail(errors.New("goty: missing arguments"))
	}
	dir, command := args[0], args[2:]
	userArgs, err := strconv.Atoi(args[1])
	if err != nil || userArgs < 0 || userArgs >= len(command) {
		return fail(fmt.Errorf("goty: invalid argument %q", args[1]))
	}
	tool, toolArgs := command[userArgs], command[userArgs+1:]
	if strings.TrimSuffix(filepath.Base(tool), ".exe") == "cover" {
		if len(toolArgs) == 1 && toolArgs[0] == "-V=full" {
			return coverVersion(command, stdout, stderr)
		}
		sources, err := readCoverSources(dir, toolArgs)
		if err != nil {
			return fail(err)
		}
		if sources != nil {
			if err := cover.Main(toolArgs, sources.get); err != nil {
				return fail(err)
			}
			return 0
		}
	}
	return execTool(command, stdin, stdout, stderr)
}

// coverVersion answers `cover -V=full`, whose output go uses to know whether
// the instrumented packages in its cache are up to date. It adds to the
// version of go's cover tool a hash of goty's executable.
func coverVersion(command []string, stdout, stderr io.Writer) int {
	var out bytes.Buffer
	if code := execCommand(command, nil, &out, stderr); code != 0 {
		return code
	}
	goty, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "cover: %v\n", err)
		return 1
	}
	f, err := os.Open(goty)
	if err != nil {
		fmt.Fprintf(stderr, "cover: %v\n", err)
		return 1
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		fmt.Fprintf(stderr, "cover: %v\n", err)
		return 1
	}
	// The last field of a development version is a build ID, whose last part
	// go takes; otherwise go takes the whole line.
	fmt.Fprintf(stdout, "%s-goty-%x\n", bytes.TrimSpace(out.Bytes()), h.Sum(nil)[:16])
	return 0
}

// coverSources are the translations among the files of a package.
type coverSources map[string]string // virtual .go path -> translation

// readCoverSources returns the translations in the overlay at dir that args,
// the arguments of the cover tool, name; nil if there are none.
func readCoverSources(dir string, args []string) (coverSources, error) {
	data, err := os.ReadFile(filepath.Join(dir, overlayName))
	if err != nil {
		return nil, err
	}
	var o overlayJSON
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, err
	}
	var sources coverSources
	for _, arg := range args {
		path := o.Replace[arg]
		if path == "" || filepath.Dir(path) != dir {
			continue // not in the overlay, or the user's
		}
		if sources == nil {
			sources = coverSources{}
		}
		sources[arg] = path
	}
	return sources, nil
}

// get returns the source to instrument for the file called name.
func (s coverSources) get(name string) (*cover.Source, error) {
	path, ok := s[name]
	if !ok {
		return cover.ReadSource(name)
	}
	var c coverFile
	data, err := os.ReadFile(path + coverSuffix)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// The instrumented file gets a //line directive of its own.
	header := len(transpile.LineDirective(c.Source))
	result := transpile.Result{Map: c.Map, Marks: c.Marks}
	return &cover.Source{
		Name:     c.Goty,
		LineName: c.Source,
		Content:  c.Text,
		Translation: &cover.Translation{
			Content: content[header:],
			Insertions: func(offset int) []int {
				list := result.Insertions(offset)
				for i := range list {
					list[i] += c.Added - header // nothing goes before the package clause
				}
				return list
			},
			Broken: c.Broken,
		},
	}, nil
}

// toolCoverEnv returns the environment for `go tool cover`, whose arguments
// are args: to print a profile, the tool looks for the directories of the
// packages with go list, which needs the overlay to find packages made only of
// .gty files. It returns a nil overlay if there are no .gty files or args do
// not print a profile.
func toolCoverEnv(goBin string, args, goflags, env []string) ([]string, *overlay, error) {
	prints := false
	for _, a := range args {
		name, _, _, ok := splitFlag(a)
		prints = prints || ok && (name == "html" || name == "func")
	}
	workDir, err := os.Getwd()
	if !prints || err != nil {
		return env, nil, err
	}
	inv := &invocation{userOverlay: goflagsValue(goflags, "overlay")}
	ov, err := prepareOverlay(goBin, workDir, inv, env, io.Discard)
	if ov == nil || err != nil {
		return env, nil, err
	}
	value, err := joinQuoted(append(goflags[:len(goflags):len(goflags)], "-overlay="+ov.path))
	if err != nil {
		ov.remove()
		return env, nil, fmt.Errorf("GOFLAGS: %v", err)
	}
	return append(env, "GOFLAGS="+value), ov, nil
}

// runCoverFunc does what go does for `go tool cover` with args, if they are
// those of -func. go's tool reads the files in the profile, and knows nothing of
// goty's syntax.
func runCoverFunc(goBin string, args, env []string, stdout, stderr io.Writer) (code int, handled bool) {
	flags := flag.NewFlagSet("cover", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("func", "", "")
	output := flags.String("o", "", "")
	if err := flags.Parse(args); err != nil || *profile == "" || flags.NArg() > 0 {
		return 0, false
	}
	list := func(args ...string) *exec.Cmd {
		cmd := exec.Command(goBin, append([]string{"list"}, args...)...)
		cmd.Env = env
		return cmd
	}
	if err := cover.FuncOutput(*profile, *output, list, stdout); err != nil {
		fmt.Fprintf(stderr, "cover: %v\n", err)
		return 2, true
	}
	return 0, true
}

// execCommand runs a command and returns its exit code.
func execCommand(command []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitErr) && exitErr.ExitCode() > 0:
		return exitErr.ExitCode()
	default:
		fmt.Fprintf(stderr, "goty: %v\n", err)
		return 1
	}
}
