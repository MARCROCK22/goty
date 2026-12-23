package driver

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	gobuild "go/build"
	"go/build/constraint"
	"go/token"
	"go/version"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

const (
	exportUsageLine = `usage: goty export [-check] [build flags] [packages or files]
       goty export -o dir [-check] [build flags]
`
	exportUsage = exportUsageLine + `
goty export writes next to each .gty file of the packages, X.gty, its
translation to Go, X.go, for those who do not have goty: the users of a library,
or go itself. It prints the names of the files that it changes. The files for
tests, and those for other platforms, have theirs too.

It only writes the files of the packages without errors, and it never writes over
a .go file that does not come from it. goty does not use those files, so there is
no need to run it before other commands.

With -o, it does not write in the project: it makes in dir a copy of the whole
module that go builds without goty. It has the translations of the .gty files in
their place, and all the other files of the module, but for those whose names
begin with "." and the ones that git ignores, unless a package needs them. In a
workspace, it is a copy of all its modules. The next time, goty export -o changes
what it wrote in dir, and removes what is not necessary anymore. It does not
touch the files that it did not write. If it finds errors in a .gty file, it
writes nothing.

With -check, it writes nothing: it prints what is not up to date, and exits with
1 if there is something. goty vet says it too.

The flags are -C, -overlay and the build flags that tell which files and
packages to use, such as -tags, -mod and -modfile.
`
)

// exportFlags are the flags of goty export.
type exportFlags struct {
	check   bool
	out     string // -o
	chdir   string
	overlay string
	list    []string // those that matter to list and load packages
}

// parseExport reads the command line of goty export, after "export". goflags is
// the GOFLAGS setting.
func parseExport(args, goflags []string) (*exportFlags, []string, error) {
	f := new(exportFlags)
	fs := flag.NewFlagSet("goty export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&f.check, "check", false, "")
	fs.StringVar(&f.out, "o", "", "")
	fs.StringVar(&f.chdir, "C", "", "")
	fs.StringVar(&f.overlay, "overlay", goflagsValue(goflags, "overlay"), "")
	for name := range loadFlags {
		if buildValueFlags[name] {
			fs.String(name, "", "")
		} else {
			fs.Bool(name, false, "")
		}
	}
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	noDir := false
	fs.Visit(func(fl *flag.Flag) {
		if loadFlags[fl.Name] {
			f.list = append(f.list, "-"+fl.Name+"="+fl.Value.String())
		}
		noDir = noDir || fl.Name == "o" && f.out == ""
	})
	if noDir { // such as that of a variable without a value in a script
		return nil, nil, errors.New("-o needs a directory")
	}
	if f.chdir != "" {
		if name, _, _, _ := splitFlag(args[0]); name != "C" {
			return nil, nil, errors.New("-C flag must be first flag on command line")
		}
	}
	if f.out != "" && fs.NArg() > 0 {
		return nil, nil, fmt.Errorf("-o copies the whole module: there can be no packages or files, such as %s", fs.Arg(0))
	}
	return f, fs.Args(), nil
}

// runExport runs goty export with args, the arguments after "export".
func runExport(goBin string, args, goflags, env []string, stdout, stderr io.Writer) int {
	f, names, err := parseExport(args, goflags)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stderr, exportUsage)
		} else {
			fmt.Fprintf(stderr, "%v\n%sRun 'goty help export' for details.\n", err, exportUsageLine)
		}
		return 2
	}
	workDir, err := workingDir(f.chdir)
	if err != nil {
		fmt.Fprintf(stderr, "goty: %v\n", err)
		return 1
	}
	e := &exporter{goBin: goBin, workDir: workDir, flags: f, goflags: goflags, env: env, stderr: stderr}
	if f.out != "" {
		return e.exportTree(stdout)
	}
	files, err := e.export(names)
	if err != nil {
		fmt.Fprintf(stderr, "goty: %v\n", err)
		return 1
	}
	code := 0
	if e.failed {
		code = 1
	}
	for _, x := range files {
		state, err := x.state()
		switch {
		case err != nil:
		case state == "":
			continue
		case f.check:
			fmt.Fprintf(stdout, "%s %s\n", shortPath(workDir, x.path), state)
			code = 1
			continue
		case x.text == nil:
			fmt.Fprintf(stderr, "goty: %s %s; remove it if nothing needs it\n", shortPath(workDir, x.path), state)
			continue
		default:
			if err = os.WriteFile(x.path, x.text, 0o644); err == nil {
				fmt.Fprintln(stdout, shortPath(workDir, x.path))
				continue
			}
		}
		fmt.Fprintf(stderr, "goty: %v\n", err)
		code = 1
	}
	return code
}

// checkExports tells, after go vet, what is not up to date among the exported
// files of the packages of its command, inv, in those that have some. It returns
// the exit code: the one of go vet, code, or 1.
func (ov *overlay) checkExports(goBin, workDir string, inv *invocation, goflags, env []string, stderr io.Writer, code int) int {
	if inv.hasFlag("json") || !slices.ContainsFunc(ov.files, func(f translated) bool { return f.exported }) {
		return code
	}
	e := &exporter{
		goBin: goBin, workDir: workDir, goflags: goflags, env: env, stderr: io.Discard,
		flags: &exportFlags{check: true, overlay: inv.userOverlay, list: inv.loadArgs()},
		only: func(dir string) bool {
			return slices.ContainsFunc(ov.files, func(f translated) bool { return f.exported && filepath.Dir(f.goty) == dir })
		},
	}
	files, err := e.export(inv.packages())
	if err != nil {
		return code // go vet has said it
	}
	for _, x := range files {
		if state, err := x.state(); err == nil && state != "" {
			fmt.Fprintf(stderr, "%s %s: see goty help export\n", shortPath(workDir, x.path), state)
			code = cmp.Or(code, 1)
		}
	}
	return code
}

// An exportedFile is a .go file that goty export writes.
type exportedFile struct {
	path string // absolute
	text []byte // what it must have, or nil if there is nothing that it can come from
}

// state returns what is wrong with the file, or "". It is an error if goty export
// cannot write it because it is not one of its files.
func (x *exportedFile) state() (string, error) {
	text, err := os.ReadFile(x.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if _, err := os.Lstat(x.path); err == nil {
			return "", fmt.Errorf("%s is a link to a file that does not exist", x.path)
		}
		return "is missing", nil
	case err != nil:
		return "", err
	case !transpile.IsExport(x.path, text):
		return "", fmt.Errorf("%s is not a file of goty export", x.path)
	case x.text == nil:
		return "has no " + filepath.Base(transpile.ExportedFrom(x.path, text)) + " anymore", nil
	case bytes.Equal(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")), x.text): // as git can write it on Windows
		return "", nil
	}
	return "is not up to date", nil
}

// An exporter finds what goty export writes.
type exporter struct {
	goBin, workDir string
	flags          *exportFlags
	goflags, env   []string
	stderr         io.Writer
	only           func(dir string) bool // if it is not nil, the directories to look at

	ov      *overlay // the .gty files as they are
	set     *sources
	fset    *token.FileSet
	files   map[string]*translated // by .go name
	targets []string               // the .go names of the files to export
	known   []gobuild.Context      // see platforms
	// optional are the files, by .go name, that have the type of the fields that can be
	// absent.
	optional map[string]bool
	failed   bool // it has printed errors
}

// open reads the .gty files of the main modules and those called fileArgs, and writes the
// overlay with them. The caller must remove it.
func (e *exporter) open(fileArgs []string) error {
	var err error
	if e.set, err = findSources(e.goBin, e.workDir, fileArgs, e.flags.overlay, e.env); err != nil {
		return err
	}
	e.fset = token.NewFileSet()
	e.ov, err = e.set.write(e.workDir, func(f *translated) error {
		source, text := f.source, f.text
		f.parse = sync.OnceValue(func() *transpile.Source { return transpile.Parse(e.fset, source, text) })
		return nil
	})
	if err != nil {
		return err
	}
	e.files = make(map[string]*translated)
	for i := range e.ov.files {
		e.files[goName(e.ov.files[i].goty)] = &e.ov.files[i]
	}
	return nil
}

// export returns the files of the packages, or the .gty files, called names. It
// prints the errors in them and leaves the packages that have some out.
func (e *exporter) export(names []string) ([]*exportedFile, error) {
	onlyFiles := len(names) > 0
	for _, name := range names {
		onlyFiles = onlyFiles && gotyfile.Is(name)
	}
	var fileArgs []string
	if onlyFiles {
		fileArgs = names
	} else if i := slices.IndexFunc(names, isSourceName); i >= 0 {
		return nil, fmt.Errorf("goty export takes packages or .gty files, not both: %s", names[i])
	}

	if err := e.open(fileArgs); err != nil {
		return nil, err
	}
	defer e.ov.remove()

	var stale []*exportedFile
	if onlyFiles {
		for _, name := range names {
			if !filepath.IsAbs(name) {
				name = filepath.Join(e.workDir, name)
			}
			e.targets = append(e.targets, goName(filepath.Clean(name)))
		}
		var err error
		if e.targets, err = e.withOptional(e.targets); err != nil {
			return nil, err
		}
	} else {
		pkgs, failed, err := listPackages(e.goBin, e.workDir, e.ov.path, e.flags.list, names, e.env, e.stderr)
		if err != nil {
			return nil, err
		}
		e.failed = failed
		saidDependency := false
		for _, p := range pkgs {
			switch {
			case e.only != nil && !e.only(p.dir):
			case p.dependency:
				if !saidDependency {
					fmt.Fprintln(e.stderr, "goty: not exporting packages in dependency modules")
					saidDependency = true
				}
			case p.errText != "":
				fmt.Fprintln(e.stderr, p.errText)
				e.failed = true
			default:
				for _, path := range p.files {
					if e.files[path] != nil {
						e.targets = append(e.targets, path)
					} else if text, err := os.ReadFile(path); err == nil && transpile.IsExport(path, text) && !slices.ContainsFunc(gotyfile.Names(path), func(name string) bool { return e.set.user.exists(name, os.Stat) }) {
						stale = append(stale, &exportedFile{path: path})
					}
				}
			}
		}
	}
	slices.Sort(e.targets)
	e.targets = slices.Compact(e.targets)
	texts, err := e.translate(e.targets)
	if err != nil {
		return nil, err
	}
	for path, text := range texts {
		stale = append(stale, &exportedFile{path, text})
	}
	slices.SortFunc(stale, func(a, b *exportedFile) int { return strings.Compare(a.path, b.path) })
	return stale, nil
}

// translate returns the exported translations of the files with the .go names
// paths, but for those of the packages with errors, which it prints.
func (e *exporter) translate(paths []string) (map[string][]byte, error) {
	enums := e.enums()
	results := make([]typed, len(paths))
	needTypes := make([]bool, len(paths))
	errs := make([]error, len(paths))
	parallel(len(paths), func(i int) {
		src := e.files[paths[i]].parse()
		if needTypes[i] = src.Err == nil && enums.usedIn(src.Names()); needTypes[i] {
			return
		}
		results[i], errs[i] = exported(src, nil)
		// With types, the errors say more.
		needTypes[i] = errors.Is(errs[i], transpile.ErrNeedTypes) || src.Err == nil && len(results[i].Errors) > 0
	})
	var typedPaths []string
	for i, path := range paths {
		if needTypes[i] {
			typedPaths = append(typedPaths, path)
		} else if errs[i] != nil {
			return nil, errs[i]
		}
	}
	var withOptional map[string]load.Error
	var err error
	if e.optional, withOptional, err = e.optionalFiles(typedPaths); err != nil {
		return nil, err
	}
	withTypes, err := e.translateWithTypes(typedPaths)
	if err != nil {
		return nil, fmt.Errorf("goty cannot find the types in the packages: %w", err)
	}

	var problems []load.Error
	broken := make(map[string]bool) // directories
	texts := make(map[string][]byte)
	for i, path := range paths {
		r := results[i]
		if needTypes[i] {
			r = withTypes[path]
			if err, ok := withOptional[path]; ok && r.Errors == nil {
				r.Errors = []load.Error{err}
			}
		}
		switch {
		case r.CgoFails:
			r.Errors = []load.Error{{Pos: token.Position{Filename: e.files[path].source}, Msg: "goty cannot find the types in the package, because cgo fails: goty build says why"}}
		case r.Result == nil && r.Errors == nil:
			r.Errors = []load.Error{{Pos: token.Position{Filename: e.files[path].source}, Msg: "goty cannot find the types in the file: no platform that it knows has it"}}
		}
		if r.Errors != nil {
			problems = append(problems, r.Errors...)
			broken[filepath.Dir(path)] = true
			continue
		}
		texts[path] = r.Result.Go
		e.warnValues(path, r.Values)
	}
	if problems != nil {
		e.failed = true
		e.print(problems)
		maps.DeleteFunc(texts, func(path string, _ []byte) bool { return broken[filepath.Dir(path)] })
	}
	return texts, nil
}

// warnValues says which of uses, the values in the translation of the file with the .go
// name path, can be others on some platform that has the file: those that come from files
// that it does not have. goty build knows it, but not a .go file.
func (e *exporter) warnValues(path string, uses []transpile.ValueUse) {
	for _, use := range uses {
		for _, file := range use.Files {
			platforms, err := e.platforms()
			if err != nil {
				return
			}
			other := slices.IndexFunc(platforms, func(ctxt gobuild.Context) bool { return e.matches(ctxt, path) && !e.matches(ctxt, goName(file)) })
			if other < 0 {
				continue
			}
			use.Pos.Filename = shortPath(e.workDir, use.Pos.Filename)
			from := fmt.Sprintf("comes from %s, which is not for %s/%s", filepath.Base(file), platforms[other].GOOS, platforms[other].GOARCH)
			switch use.Kind {
			case transpile.FlagValue:
				fmt.Fprintf(e.stderr, "goty: %v: the value of the flag %s of %s %s: if it is another one there, declare the enum in a file for each platform\n", use.Pos, use.Name, use.Of, from)
			default:
				what := "argument"
				if use.Kind == transpile.FieldValue {
					what = "field"
				}
				fmt.Fprintf(e.stderr, "goty: %v: the default value of %s in %s %s: write the %s if it has another value there\n", use.Pos, use.Name, use.Of, from, what)
			}
			break
		}
	}
}

// matches reports whether the file with the .go name path is for a platform.
func (e *exporter) matches(ctxt gobuild.Context, path string) bool {
	match, err := ctxt.MatchFile(filepath.Dir(path), filepath.Base(path))
	return err != nil || match
}

// print prints the errors, as go does, but all of them.
func (e *exporter) print(list []load.Error) {
	slices.SortStableFunc(list, func(a, b load.Error) int {
		return cmp.Or(strings.Compare(a.Pos.Filename, b.Pos.Filename), cmp.Compare(a.Pos.Line, b.Pos.Line), cmp.Compare(a.Pos.Column, b.Pos.Column))
	})
	seen := make(map[load.Error]bool)
	for _, err := range list {
		if seen[err] {
			continue
		}
		seen[err] = true
		err.Pos.Filename = shortPath(e.workDir, err.Pos.Filename)
		if !strings.ContainsRune(err.Pos.Filename, filepath.Separator) {
			err.Pos.Filename = "." + string(filepath.Separator) + err.Pos.Filename
		}
		fmt.Fprintf(e.stderr, "%v: %s\n", err.Pos, shortenPaths(e.workDir, err.Msg))
	}
}

// enums returns the names of the enums that the files can use.
func (e *exporter) enums() *enumNames {
	list := make([]*transpile.Names, len(e.ov.files))
	parallel(len(list), func(i int) { list[i] = e.ov.files[i].parse().Names() })
	names := make(map[string]*transpile.Names)
	for i, n := range list {
		names[e.ov.files[i].goty] = n
	}
	return e.set.findEnums(e.set.finder(e.goBin, e.workDir, e.flags.list, e.flags.overlay, e.env), names, nil)
}

// exported returns the exported translation of src, or the errors in it.
func exported(src *transpile.Source, t *transpile.Types) (typed, error) {
	var text []byte
	err := src.Err // Export leaves those of a file without goty's syntax to go
	if err == nil {
		text, err = src.Export(t)
	}
	var list scanner.ErrorList
	if errors.As(err, &list) {
		var r typed
		for _, e := range list {
			if src.Err != nil {
				e.Msg = "syntax error: " + e.Msg
			}
			r.Errors = append(r.Errors, load.Error{Pos: e.Pos, Msg: e.Msg})
		}
		return r, nil
	}
	if err != nil {
		return typed{}, err
	}
	return typed{Result: &transpile.Result{Go: text}}, nil
}

// translateWithTypes returns the exported translations of the files with the .go
// names paths, which need the types in their packages. Those of the files that go
// leaves out, for their build constraints, are the types of a platform that has
// them.
func (e *exporter) translateWithTypes(paths []string) (map[string]typed, error) {
	results := make(map[string]typed)
	load := func(b build, paths, named []string) error {
		if len(paths) == 0 {
			return nil
		}
		list, err := e.typer(b, named).translate(paths)
		maps.Copy(results, list)
		return err
	}

	// Outside of modules, the files make up a package, as for go build.
	var inModule, others []string
	for _, path := range paths {
		if root, ok := moduleRoot(filepath.Dir(path)); !ok {
			others = append(others, path)
		} else if !slices.Contains(e.set.modules, root) {
			return nil, fmt.Errorf("%s is in another module; use -C %s", shortPath(e.workDir, e.files[path].goty), shortPath(e.workDir, root))
		} else {
			inModule = append(inModule, path)
		}
	}
	if err := load(build{}, inModule, nil); err != nil {
		return nil, err
	}
	if err := load(build{}, others, e.targets); err != nil {
		return nil, err
	}

	rest := slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return results[path].found() })
	if len(rest) == 0 {
		return results, nil
	}
	platforms, err := e.platforms()
	if err != nil {
		return nil, err
	}
	groups := make(map[string][]string)
	builds := make(map[string]build)
	for _, path := range rest {
		if b, ok := e.buildWith(path, platforms); ok {
			key := fmt.Sprint(b)
			builds[key] = b
			groups[key] = append(groups[key], path)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		b, files := builds[key], groups[key]
		if !slices.Contains(b.tags, "ignore") { // it says that the file is not of the package
			if err := load(b, files, nil); err != nil {
				return nil, err
			}
		}
		for _, path := range files {
			if results[path].found() {
				continue
			}
			if err := load(b, []string{path}, []string{path}); err != nil {
				return nil, err
			}
		}
	}
	return results, nil
}

// found reports whether the file is in some package.
func (r typed) found() bool { return r.Result != nil || r.Errors != nil }

// typer returns what translates files in the build b. If named is not nil, those
// with these .go names make up a package, as if they were on the command line.
func (e *exporter) typer(b build, named []string) *typer {
	inv := &invocation{sub: "export", args: slices.Clone(e.flags.list)}
	if b.tags != nil {
		tags := append(e.tags(), b.tags...)
		inv.args = append(inv.args, "-tags="+strings.Join(tags, ","))
	}
	for _, path := range named {
		inv.gotyFiles = append(inv.gotyFiles, len(inv.args))
		inv.args = append(inv.args, e.files[path].goty)
	}
	env := slices.Clone(e.env)
	if b.goos != "" {
		env = append(env, "GOOS="+b.goos, "GOARCH="+b.goarch)
	}
	if b.cgo != "" {
		env = append(env, "CGO_ENABLED="+b.cgo)
	}
	return &typer{
		goBin: e.goBin, workDir: e.workDir, inv: inv, env: env, set: e.set, stderr: e.stderr,
		overlay: e.ov.path, files: e.files, fset: e.fset, export: true, optional: e.optional,
	}
}

// tags returns the build tags that the user gives to the command.
func (e *exporter) tags() []string {
	tags := goflagsValue(e.flags.list, "tags")
	if tags == "" {
		tags = goflagsValue(e.goflags, "tags")
	}
	return strings.FieldsFunc(tags, func(r rune) bool { return r == ',' || r == ' ' })
}

// A build is a way to build packages that is not the one of the user.
type build struct {
	goos, goarch string   // or "" for those of the user
	cgo          string   // CGO_ENABLED, or "" for the user's
	tags         []string // besides those of the user
}

// platforms returns contexts for the platforms where a file can be: first that of
// the user, and then the others, with the most common ones first.
func (e *exporter) platforms() ([]gobuild.Context, error) {
	if e.known != nil {
		return e.known, nil
	}
	cmd := exec.Command(e.goBin, "env", "GOOS", "GOARCH", "CGO_ENABLED", "GOVERSION")
	cmd.Dir = e.workDir
	cmd.Env = e.env
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	v := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	if len(v) < 4 {
		return nil, fmt.Errorf("unexpected output of go env: %q", out)
	}
	ctxt := gobuild.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.CgoEnabled = v[0], v[1], v[2] == "1"
	ctxt.BuildTags = e.tags()
	ctxt.ToolTags = nil
	ctxt.ReleaseTags = nil
	_, minor, _ := strings.Cut(version.Lang(v[3]), ".")
	for n, _ := strconv.Atoi(minor); n > 0; n-- {
		ctxt.ReleaseTags = append(ctxt.ReleaseTags, "go1."+strconv.Itoa(n))
	}
	ctxt.OpenFile = func(path string) (io.ReadCloser, error) {
		if f := e.files[path]; f != nil {
			return io.NopCloser(bytes.NewReader(f.text)), nil
		}
		return os.Open(path)
	}
	list := []gobuild.Context{ctxt}
	for _, platform := range strings.Fields(knownPlatforms) {
		other := ctxt
		other.GOOS, other.GOARCH, _ = strings.Cut(platform, "/")
		if other.GOOS != ctxt.GOOS || other.GOARCH != ctxt.GOARCH {
			other.CgoEnabled = false // as go does
			list = append(list, other)
		}
	}
	e.known = list
	return list, nil
}

// knownPlatforms are the ones that go tool dist list prints.
const knownPlatforms = `
	linux/amd64 windows/amd64 darwin/arm64 darwin/amd64 linux/arm64 windows/arm64 freebsd/amd64 js/wasm wasip1/wasm android/arm64 ios/arm64
	linux/386 linux/arm linux/loong64 linux/mips linux/mips64 linux/mips64le linux/mipsle linux/ppc64 linux/ppc64le linux/riscv64 linux/s390x
	windows/386 freebsd/386 freebsd/arm freebsd/arm64 netbsd/amd64 netbsd/386 netbsd/arm netbsd/arm64
	openbsd/amd64 openbsd/386 openbsd/arm openbsd/arm64 openbsd/ppc64 openbsd/riscv64 dragonfly/amd64 solaris/amd64 illumos/amd64
	aix/ppc64 plan9/amd64 plan9/386 plan9/arm android/amd64 android/386 android/arm ios/amd64`

// buildWith returns a build that has the file with the .go name path, as close to
// the user's as it can be. platforms are those of the method with that name.
func (e *exporter) buildWith(path string, platforms []gobuild.Context) (build, bool) {
	f := e.files[path]
	usesC := e.usesC(path)
	for _, tags := range subsets(constraintTags(f.text)) {
		for i, ctxt := range platforms {
			ctxt.BuildTags = append(slices.Clone(ctxt.BuildTags), tags...)
			user := ctxt.CgoEnabled
			for _, cgo := range []bool{user, !user} {
				ctxt.CgoEnabled = cgo
				if match, err := ctxt.MatchFile(filepath.Dir(path), filepath.Base(path)); err != nil || !match || usesC && !cgo {
					continue
				}
				b := build{tags: tags}
				if i > 0 {
					b.goos, b.goarch = ctxt.GOOS, ctxt.GOARCH
				}
				if cgo != user {
					b.cgo = "0"
					if cgo {
						b.cgo = "1"
					}
				}
				return b, true
			}
		}
	}
	return build{}, false
}

// constraintTags returns the tags in the build constraints of a file.
func constraintTags(text []byte) []string {
	var tags []string
	for line := range bytes.Lines(text) {
		expr, err := constraint.Parse(strings.TrimSpace(string(line)))
		if err != nil {
			if bytes.HasPrefix(line, []byte("package ")) {
				break
			}
			continue
		}
		expr.Eval(func(tag string) bool {
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
			return false
		})
	}
	return tags
}

// maxSubsets is the number of tags for which subsets returns all of them.
const maxSubsets = 6

// subsets returns the sets with some of the tags, those with fewer ones first. If
// there are many tags, it only returns the ones with all and one.
func subsets(tags []string) [][]string {
	list := [][]string{nil}
	if len(tags) > maxSubsets {
		for _, tag := range tags {
			list = append(list, []string{tag})
		}
		return append(list, tags)
	}
	for _, tag := range tags {
		for _, set := range slices.Clone(list) {
			list = append(list, append(slices.Clone(set), tag))
		}
	}
	slices.SortStableFunc(list, func(a, b []string) int { return len(a) - len(b) })
	return list
}
