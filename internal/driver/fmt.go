package driver

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/gofmt"
	"github.com/MARCROCK22/goty/internal/load"
)

const (
	fmtUsageLine = `usage: goty fmt [-n] [-x] [-l] [-w] [-d] [-e] [-s] [-r rule] [packages or files]
`
	fmtUsage = fmtUsageLine + `
goty fmt formats the .go and .gty files of the packages, as go fmt does with
the .go files: it rewrites them and prints the names of the ones it changes. It
also takes files, from any directory, and - for the standard input.

In .gty files, it also writes the types that goty infers and the file can say:
those of the parameters and the results of lambdas, of the variables in patterns
and of those with the value of an if or match expression, the type arguments of
generic enums, and the type of enums without data.

With any of these flags, as gofmt's, it does only what they say:
  -l  print the names of the files whose format would change
  -w  write the result to the files
  -d  print the changes as diffs, and exit with 1 if there are any

They go with any of the above:
  -s  simplify the code
  -r  apply a rewrite rule first, such as 'a[b:len(a)] -> a[b:]'
  -e  report all errors, not just the first 10 on different lines
  -n  print the command that would run, and do not run it
  -x  print the command, and run it

It also takes go fmt's -C, -mod, -modfile, -modcacherw and -overlay.
`
)

// fmtFlags are the flags of goty fmt.
type fmtFlags struct {
	n, x    bool
	chdir   string
	overlay string
	list    []string // the flags that also go to go list
	options gofmt.Options
	// extended is set if there is a flag go fmt does not have.
	extended bool
}

// parseFmt reads the command line of goty fmt, after "fmt". goflags is the
// GOFLAGS setting, which can have some of go fmt's flags.
func parseFmt(args, goflags []string) (*fmtFlags, []string, error) {
	f := new(fmtFlags)
	fs := flag.NewFlagSet("goty fmt", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&f.n, "n", false, "")
	fs.BoolVar(&f.x, "x", false, "")
	fs.StringVar(&f.chdir, "C", "", "")
	fs.StringVar(&f.overlay, "overlay", goflagsValue(goflags, "overlay"), "")
	mod := fs.String("mod", "", "")
	modfile := fs.String("modfile", "", "")
	modcacherw := fs.Bool("modcacherw", false, "")
	fs.BoolVar(&f.options.List, "l", false, "")
	fs.BoolVar(&f.options.Write, "w", false, "")
	fs.BoolVar(&f.options.Diff, "d", false, "")
	fs.BoolVar(&f.options.AllErrors, "e", false, "")
	fs.BoolVar(&f.options.Simplify, "s", false, "")
	fs.StringVar(&f.options.Rewrite, "r", "", "")
	for _, goflag := range goflags {
		if name, _, _, ok := splitFlag(goflag); ok && (name == "n" || name == "x") {
			if err := fs.Parse([]string{goflag}); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	fs.Visit(func(fl *flag.Flag) {
		if slices.Contains([]string{"l", "w", "d", "e", "s", "r"}, fl.Name) {
			f.extended = true
		}
	})
	if f.chdir != "" {
		if name, _, _, _ := splitFlag(args[0]); name != "C" {
			return nil, nil, errors.New("-C flag must be first flag on command line")
		}
	}
	// go list reads GOFLAGS itself.
	if *mod != "" {
		f.list = append(f.list, "-mod="+*mod)
	}
	if *modfile != "" {
		f.list = append(f.list, "-modfile="+*modfile)
	}
	if *modcacherw {
		f.list = append(f.list, "-modcacherw")
	}
	return f, fs.Args(), nil
}

// runFmt runs goty fmt with args, the arguments after "fmt". It reports that
// it did not handle the command if it is one for go fmt: there are no .gty
// files and no flag go fmt does not have.
func runFmt(goBin string, args, goflags, env []string, stdin io.Reader, stdout, stderr io.Writer) (code int, handled bool) {
	f, names, err := parseFmt(args, goflags)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stderr, fmtUsage)
		} else {
			fmt.Fprintf(stderr, "%v\n%sRun 'goty help fmt' for details.\n", err, fmtUsageLine)
		}
		return 2, true
	}
	fail := func(err error) (int, bool) {
		fmt.Fprintf(stderr, "goty: %v\n", err)
		return 1, true
	}

	onlyFiles := len(names) > 0
	onlyGo := onlyFiles
	for _, name := range names {
		isGo := strings.HasSuffix(name, ".go")
		onlyGo = onlyGo && isGo
		onlyFiles = onlyFiles && (isGo || strings.HasSuffix(name, ".gty") || name == gofmt.Stdin)
	}
	if onlyGo && !f.extended {
		return 0, false
	}

	workDir, err := workingDir(f.chdir)
	if err != nil {
		return fail(err)
	}
	files, failed := names, false
	if onlyFiles && !f.extended {
		// go fmt sorts the files, and prints its own names for them.
		files = nil
		for _, name := range names {
			if !filepath.IsAbs(name) {
				name = filepath.Join(workDir, name)
			}
			files = append(files, shortPath(workDir, filepath.Clean(name)))
		}
		slices.Sort(files)
	}
	if !onlyFiles {
		files, failed, handled, err = packageFiles(goBin, workDir, f, names, env, stderr)
		if err != nil {
			return fail(err)
		}
		if !handled {
			return 0, false
		}
	}

	if f.chdir != "" {
		// Files are named relative to the directory.
		if err := os.Chdir(f.chdir); err != nil {
			return fail(err)
		}
	}

	o := &f.options
	if !o.List && !o.Write && !o.Diff && !(len(names) == 1 && names[0] == gofmt.Stdin) {
		o.List, o.Write = true, true // like go fmt
	}
	if len(files) > 0 {
		if f.n || f.x {
			command := append([]string{"goty", "fmt"}, o.Args()...)
			fmt.Fprintln(stdout, strings.Join(append(command, files...), " "))
		}
		if !f.n {
			formatter, err := gofmt.New(*o)
			if err != nil {
				return fail(err)
			}
			formatter.Types = inferredTypes(goBin, workDir, f, files, env)
			st := formatter.Run(files, stdin, stdout, stderr)
			failed = failed || st.Failed || st.Differs
		}
	}
	if failed {
		return 1, true
	}
	return 0, true
}

// fmtListTemplate has go list print what go fmt looks at in each package, one
// fact per line: a letter and a quoted string.
const fmtListTemplate = `{{printf "P%q" .Dir}}
{{with .Module}}{{if not .Main}}{{printf "M%q" .Path}}
{{end}}{{end}}{{with .Error}}{{printf "T%q" (printf "%T" .Err)}}
{{printf "E%q" .Error}}
{{end}}` +
	`{{range .IgnoredGoFiles}}{{printf "F%q\n" .}}{{end}}` +
	`{{range .GoFiles}}{{printf "F%q\n" .}}{{end}}` +
	`{{range .CgoFiles}}{{printf "F%q\n" .}}{{end}}` +
	`{{range .TestGoFiles}}{{printf "F%q\n" .}}{{end}}` +
	`{{range .XTestGoFiles}}{{printf "F%q\n" .}}{{end}}`

// exportListTemplate has go list print besides the other files of each package, and
// again those that are not for the platform.
var exportListTemplate = func() string {
	text := fmtListTemplate + `{{range .IgnoredGoFiles}}{{printf "I%q\n" .}}{{end}}`
	for _, field := range strings.Fields("IgnoredOtherFiles CFiles CXXFiles MFiles HFiles FFiles SFiles SwigFiles SwigCXXFiles SysoFiles EmbedFiles TestEmbedFiles XTestEmbedFiles") {
		text += "{{range ." + field + `}}{{printf "F%q\n" .}}{{end}}`
	}
	return text
}()

// packageFiles returns the files of the packages called names, as go fmt
// finds them, with the .gty files in the place of their virtual .go files.
// Like go fmt, it reports packages with errors and goes on: failed is then
// set. It reports that it did not handle the command if go fmt must: see
// runFmt.
func packageFiles(goBin, workDir string, f *fmtFlags, names, env []string, stderr io.Writer) (files []string, failed, handled bool, err error) {
	var gotyArgs []string
	names = slices.Clone(names)
	for i, name := range names {
		if strings.HasSuffix(name, ".gty") {
			gotyArgs = append(gotyArgs, name)
			names[i] = goName(name)
		}
	}
	set, err := findSources(goBin, workDir, gotyArgs, f.overlay, env)
	if err != nil {
		return nil, false, false, err
	}
	if len(set.paths) == 0 && !f.extended {
		return nil, false, false, nil
	}
	// go only lists the packages, and goty fmt must not depend on the rest of
	// each file being right.
	ov, err := set.write(workDir, func(*translated) error { return nil })
	if err != nil {
		return nil, false, false, err
	}
	defer ov.remove()
	gotyFiles := make(map[string]string, len(set.paths)) // by virtual .go path
	for _, path := range set.paths {
		gotyFiles[goName(path)] = path
	}

	pkgs, failed, err := listPackages(goBin, workDir, ov.path, fmtListTemplate, f.list, names, env, stderr)
	if err != nil {
		return nil, false, false, err
	}
	saidDependency := false
	for _, p := range pkgs {
		if p.dependency {
			if !saidDependency {
				fmt.Fprintln(stderr, "go: not formatting packages in dependency modules")
				saidDependency = true
			}
			continue
		}
		if p.errText != "" {
			fmt.Fprintln(stderr, p.errText)
			failed = true
			continue
		}
		for _, path := range p.files {
			if goty, ok := gotyFiles[path]; ok {
				path = goty
			}
			files = append(files, shortPath(workDir, path))
		}
	}
	return files, failed, true, nil
}

// A goPackage is a package as go fmt looks at it.
type goPackage struct {
	dir        string
	dependency bool     // of a module that is not a main one
	errText    string   // what is wrong with it, if go fmt cares
	files      []string // sorted absolute paths, with the .go name for .gty files
	ignored    []string // those that are not for the platform, with exportListTemplate
}

// listPackages returns the packages that the patterns names say, for a go
// command that runs in workDir with flags. overlay is an overlay JSON file, and
// template is fmtListTemplate or exportListTemplate. failed is set if go list has
// said what is wrong with the patterns.
func listPackages(goBin, workDir, overlay, template string, flags, names, env []string, stderr io.Writer) (pkgs []*goPackage, failed bool, err error) {
	args := append([]string{"list", "-e", "-overlay=" + overlay, "-f", template}, flags...)
	cmd := exec.Command(goBin, append(append(args, "--"), names...)...)
	cmd.Dir = workDir
	cmd.Env = load.EnvIn(env, workDir)
	cmd.Stderr = stderr
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		failed = true
	} else if err != nil {
		return nil, false, err
	}

	errType := ""
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			continue
		}
		value, err := strconv.Unquote(line[1:])
		if err != nil {
			return nil, false, fmt.Errorf("unexpected output of go list: %q", line)
		}
		if line[0] == 'P' {
			pkgs = append(pkgs, &goPackage{dir: value})
			errType = ""
			continue
		}
		p := pkgs[len(pkgs)-1]
		switch line[0] {
		case 'M':
			p.dependency = true
		case 'T':
			errType = value
		case 'E':
			// go fmt formats the files even if go would build none of them.
			if errType != "*load.NoGoError" {
				p.errText = value
			}
		case 'I':
			p.ignored = append(p.ignored, filepath.Join(p.dir, value))
		case 'F':
			p.files = append(p.files, filepath.Join(p.dir, value))
			if errType == "*load.EmbedError" {
				p.errText = ""
			}
		}
	}
	for _, p := range pkgs {
		slices.Sort(p.files)
	}
	return pkgs, failed, nil
}

// shortPath returns path relative to dir if that is shorter, as the go
// command prints paths.
func shortPath(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && len(rel) < len(path) {
		return rel
	}
	return path
}
