package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// overlay is a translated set of .gty files ready to hand to the go command.
type overlay struct {
	path    string   // the overlay JSON file, for -overlay
	dir     string   // temporary directory holding path and the translated files
	modules []string // the directories of the main modules
	files   []translated

	// errors holds the messages of the errors in stubs, by their number: see
	// transpile.Source.Stub.
	errors []string
}

// translated is a .gty file of an overlay.
type translated struct {
	goty   string // its path
	source string // the file with its contents: see userOverlay.source
	text   []byte // its contents
	kind   fileKind
	names  *transpile.Names
	parse  func() *transpile.Source // parses it the first time
	result *transpile.Result        // nil if the file does not have its translation yet
	broken bool                     // result is not the translation, but something for go to find the errors, or that it will not compile
	path   string                   // the file with the translation

	// exported tells whether there is a file of goty export next to it.
	exported bool

	// added is how many bytes the one in path has that result does not, all in
	// the package clause: see writeForVet.
	added int
}

// unparsed returns the source without its tree, for what only needs the text.
func (f *translated) unparsed() *transpile.Source {
	return &transpile.Source{Name: f.source, Src: f.text}
}

// overlayName is the name of the overlay JSON file in its directory.
const overlayName = "overlay.json"

// remove deletes the temporary files of the overlay.
func (o *overlay) remove() { os.RemoveAll(o.dir) }

// overlayJSON is the format the go command reads with -overlay
// (see `go help build`).
type overlayJSON struct {
	Replace map[string]string
}

// prepareOverlay finds the .gty files the go command may need, translates
// them into a temporary directory and writes the overlay JSON that maps each
// virtual .go path to its translation. It returns nil when there is nothing to
// translate, in which case the go command must run unchanged.
//
// workDir is the directory the go command runs in (after -C). The files come
// from two places: the .gty files named on the command line, and every .gty
// file in the main module or workspace modules, so that imported packages
// written in goty build too. Files are looked up as the go command would with
// the user's -overlay, if any: see userOverlay.
//
// stderr gets what go says that it downloads.
func prepareOverlay(goBin, workDir string, inv *invocation, env []string, stderr io.Writer) (*overlay, error) {
	set, err := findSources(goBin, workDir, inv.fileArgs(), inv.userOverlay, env)
	if err != nil || len(set.paths) == 0 {
		return nil, err
	}
	fset := token.NewFileSet()
	kinds := openKinds(set.modules)
	ov, err := set.write(workDir, func(f *translated) (err error) {
		source, text := f.source, f.text
		f.parse = sync.OnceValue(func() *transpile.Source { return transpile.Parse(fset, source, text) })
		hash := hashContent(f.text)
		src := f.unparsed()
		known := kinds.get(hash)
		if f.kind = known.kind; f.kind == unknownKind {
			if src = f.parse(); !src.HasGoty() {
				f.kind = plainKind
			}
			f.names = src.Names()
			known.names = f.names.String()
		} else {
			f.names = transpile.ParseNames(known.names)
		}
		if f.kind != typedKind {
			var syntax scanner.ErrorList
			f.result, err = src.Translate(transpile.Build, nil)
			switch isList := errors.As(err, &syntax); {
			case errors.Is(err, transpile.ErrNeedTypes), isList && src.Err == nil:
				f.kind, err = typedKind, nil
			case isList:
				err = nil
			}
		}
		if f.kind != unknownKind {
			kinds.put(hash, remembered{f.kind, known.names})
		}
		return err // for a file without a result, see finish
	})
	if err != nil {
		return nil, err
	}
	kinds.save()
	if inv.wantsTypes() {
		ov.findEnums(set, set.finder(goBin, workDir, inv.loadArgs(), inv.userOverlay, env), inv, workDir)
	}
	if err := ov.finish(&typer{goBin: goBin, workDir: workDir, inv: inv, env: env, set: set, stderr: stderr, fset: fset}); err != nil {
		ov.remove()
		return nil, err
	}
	return ov, nil
}

// findEnums marks the files that may use enums of others as files whose
// translation needs types.
func (ov *overlay) findEnums(set *sources, finder *load.EnumFinder, inv *invocation, workDir string) {
	names := make(map[string]*transpile.Names)
	for _, f := range ov.files {
		if inv.wantsTests() || !gotyfile.IsTest(f.goty) {
			names[f.goty] = f.names
		}
	}
	var args []string
	for _, path := range inv.sourceArgs() {
		if !filepath.IsAbs(path) {
			path = filepath.Join(workDir, path)
		}
		args = append(args, filepath.Clean(path))
	}
	enums := set.findEnums(finder, names, args)
	for i := range ov.files {
		if f := &ov.files[i]; f.result != nil && enums.usedIn(f.names) {
			f.kind, f.result = typedKind, nil
		}
	}
}

// goAliases returns the other names that the .go files of the modules, and those
// in more, give to types: they can be of enums.
func (set *sources) goAliases(more []string) []*transpile.Names {
	files := make(map[string]bool)
	for _, root := range set.modules {
		findFiles(root, set.user, isGoName, files) // there has been no error
	}
	for _, path := range more {
		files[path] = true
	}
	paths := slices.Collect(maps.Keys(files))
	aliases := make([]*transpile.Names, len(paths))
	parallel(len(paths), func(i int) {
		src, _ := set.read(paths[i])
		aliases[i] = transpile.GoAliases(src)
	})
	return aliases
}

// finish writes the translations of the files that write could not translate
// on their own: the ones that need types, and stubs for those with errors.
func (ov *overlay) finish(t *typer) error {
	var pending []*translated
	var needTypes []string
	for i := range ov.files {
		f := &ov.files[i]
		if f.result != nil {
			continue
		}
		pending = append(pending, f)
		if f.kind == typedKind && t.inv.wantsTypes() && (t.inv.wantsTests() || !gotyfile.IsTest(f.goty)) {
			needTypes = append(needTypes, goName(f.goty))
		}
	}
	if pending == nil {
		return nil
	}

	var results map[string]typed
	var loadErr error
	if needTypes != nil {
		t.overlay = ov.path
		t.files = make(map[string]*translated, len(ov.files))
		for i := range ov.files {
			t.files[goName(ov.files[i].goty)] = &ov.files[i]
		}
		results, loadErr = t.translate(needTypes)
	}
	// All the files of a package have its errors. go reports each one once if it
	// is in one stub, but it stops at the first error of the first test file with
	// some, before it compiles the package: that one has them all.
	reported := make(map[load.Error]bool)
	for _, f := range pending {
		r := results[goName(f.goty)]
		if gotyfile.IsTest(f.goty) {
			r.Errors = joinErrors(t.workDir, r.Errors)
		}
		var syntax scanner.ErrorList
		switch {
		case f.kind != typedKind && errors.As(f.parse().Err, &syntax):
			for _, e := range syntax {
				r.Errors = append(r.Errors, load.Error{Pos: e.Pos, Msg: "syntax error: " + e.Msg})
			}
		case loadErr != nil && slices.Contains(needTypes, goName(f.goty)):
			r.Errors = []load.Error{{
				Pos: token.Position{Filename: f.source, Line: 1, Column: 1},
				Msg: "goty cannot find the types in the package: " + loadErr.Error(),
			}}
		}
		f.result = r.Result
		f.broken = r.Result == nil || r.CgoFails
		if r.Errors != nil {
			var stubErrors []transpile.StubError
			for _, e := range r.Errors {
				if !gotyfile.IsTest(f.goty) {
					if reported[e] {
						continue
					}
					reported[e] = true
				}
				stubErrors = append(stubErrors, transpile.StubError{Pos: e.Pos, Number: len(ov.errors)})
				ov.errors = append(ov.errors, shortenPaths(t.workDir, e.Msg))
			}
			f.result = f.parse().Stub(stubErrors)
		}
		if f.result == nil {
			// go will not compile the file. It stays as it is.
			f.result = untranslated(f.source, f.text)
			continue
		}
		if err := os.WriteFile(f.path, f.result.Go, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// maxErrors is how many errors of a package the compiler of go says.
const maxErrors = 10

// joinErrors returns the first of the errors in the order of the source, with the
// others in the lines after its message, as go writes those that it finds in a
// package when it runs in dir.
func joinErrors(dir string, list []load.Error) []load.Error {
	if len(list) < 2 {
		return list
	}
	list = slices.Clone(list)
	sortErrors(list)
	list = slices.Compact(list)
	msg := list[0].Msg
	for i, e := range list[1:] {
		if i == maxErrors-1 {
			msg += "\ntoo many errors"
			break
		}
		e.Pos.Filename = shortPath(dir, e.Pos.Filename)
		msg += fmt.Sprintf("\n%v: %s", e.Pos, e.Msg)
	}
	return []load.Error{{Pos: list[0].Pos, Msg: msg}}
}

// sortErrors puts the errors in the order of the source.
func sortErrors(list []load.Error) {
	slices.SortStableFunc(list, func(a, b load.Error) int {
		return cmp.Or(strings.Compare(a.Pos.Filename, b.Pos.Filename), cmp.Compare(a.Pos.Line, b.Pos.Line), cmp.Compare(a.Pos.Column, b.Pos.Column))
	})
}

// shortenPaths writes the positions in the lines of msg after the first as go
// does with those of the compiler: relative to dir, the one go runs in.
func shortenPaths(dir, msg string) string {
	lines := strings.Split(msg, "\n")
	for i, line := range lines[1:] {
		path, ok := strings.CutPrefix(line, "\t"+dir+string(filepath.Separator))
		if !ok {
			continue
		}
		if name, _, _ := strings.Cut(path, ":"); !strings.ContainsRune(name, filepath.Separator) {
			path = "." + string(filepath.Separator) + path
		}
		lines[i+1] = "\t" + path
	}
	return strings.Join(lines, "\n")
}

// sources are the .gty files a command may need.
type sources struct {
	user    userOverlay
	paths   []string // sorted
	modules []string // directories of the main modules
}

// findSources finds the .gty files for a go command that runs in workDir:
// see prepareOverlay. fileArgs are the ones named on the command line, and
// overlayFile is the user's -overlay file, or "".
func findSources(goBin, workDir string, fileArgs []string, overlayFile string, env []string) (*sources, error) {
	user, userErr := readUserOverlay(workDir, overlayFile)
	// With an unusable -overlay file, look for .gty files on disk only. If
	// there are none, go runs unchanged and reports the problem itself.

	files := make(map[string]bool) // absolute paths of .gty files
	for _, arg := range fileArgs {
		path := arg
		if !filepath.IsAbs(path) {
			path = filepath.Join(workDir, path)
		}
		path = filepath.Clean(path)
		if backing, ok := user[path]; ok {
			if backing == "" {
				// What go says of a file argument its overlay deletes.
				return nil, &fs.PathError{Op: "stat", Path: arg, Err: fs.ErrNotExist}
			}
			files[path] = true
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				return nil, &fs.PathError{Op: pe.Op, Path: arg, Err: pe.Err}
			}
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", arg)
		}
		files[path] = true
	}

	modules := moduleDirs(goBin, workDir, env)
	for _, root := range modules {
		if err := findFiles(root, user, isGotyName, files); err != nil {
			return nil, err
		}
	}
	if len(files) > 0 && userErr != nil {
		return nil, userErr
	}
	return &sources{user: user, paths: slices.Sorted(maps.Keys(files)), modules: modules}, nil
}

// write translates the files and writes the translations and the overlay JSON
// into a temporary directory. translate sets the result of a file; if it leaves
// it nil, the contents of the file take the place of the translation.
func (set *sources) write(workDir string, translate func(*translated) error) (*overlay, error) {
	replace := make(map[string]string, len(set.user)+len(set.paths))
	for from, to := range set.user {
		replace[from] = to
	}

	byName := make(map[string]string, len(set.paths)) // by the .go name
	for _, path := range set.paths {
		if other := byName[goName(path)]; other != "" {
			return nil, fmt.Errorf("both %s and %s exist; remove one of them", displayPath(workDir, other), displayPath(workDir, path))
		}
		byName[goName(path)] = path
	}

	tmp, err := os.MkdirTemp("", "goty-overlay-")
	if err != nil {
		return nil, err
	}
	ov := &overlay{dir: tmp, path: filepath.Join(tmp, overlayName), modules: set.modules}
	fail := func(err error) (*overlay, error) {
		ov.remove()
		return nil, err
	}

	ov.files = make([]translated, len(set.paths))
	errs := make([]error, len(set.paths))
	parallel(len(set.paths), func(i int) {
		path := filepath.Join(tmp, fmt.Sprintf("%04d_%s", i, filepath.Base(goName(set.paths[i]))))
		ov.files[i], errs[i] = set.translateFile(workDir, set.paths[i], path, translate)
	})
	for i, f := range ov.files {
		if errs[i] != nil {
			return fail(errs[i])
		}
		replace[goName(f.goty)] = f.path
	}

	data, err := json.MarshalIndent(overlayJSON{Replace: replace}, "", "\t")
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(ov.path, data, 0o644); err != nil {
		return fail(err)
	}
	return ov, nil
}

// parallel calls f with the numbers below n, several at once.
func parallel(n int, f func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), n) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				f(i)
			}
		})
	}
	wg.Wait()
}

// translateFile translates the .gty file gotyPath and writes the translation
// to path: see write.
func (set *sources) translateFile(workDir, gotyPath, path string, translate func(*translated) error) (translated, error) {
	goPath := goName(gotyPath)
	exported := set.exported(goPath)
	if backing, ok := set.user[goPath]; ok {
		if backing != "" && !exported {
			return translated{}, fmt.Errorf("-overlay file also replaces %s, the translation of %s",
				displayPath(workDir, goPath), displayPath(workDir, gotyPath))
		}
		// The overlay deletes goPath; the translation takes its place.
	} else if _, err := os.Lstat(goPath); err == nil && !exported {
		return translated{}, fmt.Errorf("both %s and %s exist; remove one of them",
			displayPath(workDir, gotyPath), displayPath(workDir, goPath))
	}
	// A .gty file from the overlay is translated under the name of its
	// backing file, as go compiles a .go file from an overlay: compiler errors
	// and relative //line directives then refer to the backing file, and go
	// vet, which reads the sources of cgo packages again from disk by those
	// names, finds it.
	source := set.user.source(gotyPath)
	src, err := os.ReadFile(source)
	if err != nil {
		return translated{}, err
	}
	f := translated{goty: gotyPath, source: source, text: src, path: path, exported: exported}
	if err := translate(&f); err != nil {
		return translated{}, err
	}
	result := f.result
	if result == nil {
		result = untranslated(source, src)
	}
	if err := os.WriteFile(path, result.Go, 0o644); err != nil {
		return translated{}, err
	}
	return f, nil
}

// exported reports whether the .go file goPath is there and goty export has
// written it: goty then uses the .gty file.
func (set *sources) exported(goPath string) bool {
	if set.user[goPath] == "" {
		if _, deleted := set.user[goPath]; deleted {
			return false
		}
	}
	text, err := set.read(goPath)
	return err == nil && transpile.IsExport(goPath, text)
}

// untranslated returns what stands for the translation of a .gty file where go
// only looks at the package clause and the imports, which are Go.
func untranslated(name string, src []byte) *transpile.Result {
	header := transpile.LineDirective(name)
	b := srcmap.NewBuilder(src)
	skip := len(src) - len(bytes.TrimPrefix(src, []byte("\uFEFF"))) // go accepts it only at the start
	b.Generate(header, 0, skip)
	b.Copy(skip, len(src))
	out, m := b.Result()
	return &transpile.Result{Go: out, Map: m}
}

// userOverlay is the -overlay file given by the user: its Replace map, with
// every path made absolute and clean. The go command builds as if each path it
// replaces exists with the contents of its backing file, or does not exist if
// the backing path is empty; goty looks for .gty files the same way, so that
// a .gty file can come from an overlay, as editors send unsaved files. Such a
// file is translated under its backing file's name (see prepareOverlay).
type userOverlay map[string]string

// readUserOverlay reads the -overlay file name, relative to workDir. It
// returns an empty overlay when name is "".
func readUserOverlay(workDir, name string) (userOverlay, error) {
	if name == "" {
		return nil, nil
	}
	path := name
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading -overlay file: %w", err)
	}
	var o overlayJSON
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("parsing -overlay file %s: %w", name, err)
	}
	user := make(userOverlay, len(o.Replace))
	for from, to := range o.Replace {
		// The go command resolves relative paths in the overlay against its
		// working directory; make both absolute so the merged file can live
		// anywhere.
		if !filepath.IsAbs(from) {
			from = filepath.Join(workDir, from)
		}
		if to != "" && !filepath.IsAbs(to) {
			to = filepath.Join(workDir, to)
		}
		user[filepath.Clean(from)] = to
	}
	return user, nil
}

// exists reports whether path exists for the go command: as the overlay says
// if it replaces path, otherwise on disk, checked with stat (os.Stat or
// os.Lstat).
func (u userOverlay) exists(path string, stat func(string) (fs.FileInfo, error)) bool {
	if backing, ok := u[path]; ok {
		return backing != ""
	}
	_, err := stat(path)
	return err == nil
}

// source returns the file that holds the contents of path: its backing file
// if the overlay replaces it, otherwise path itself.
func (u userOverlay) source(path string) string {
	if backing, ok := u[path]; ok && backing != "" {
		return backing
	}
	return path
}

// moduleDirs returns the root directories of the main modules: the current
// module, or every module of the go.work workspace. It returns nil outside a
// module, or if the go command cannot load the module; the real go command
// then reports the problem itself.
func moduleDirs(goBin, workDir string, env []string) []string {
	list := func(flags ...string) ([]byte, error) {
		cmd := exec.Command(goBin, append([]string{"list", "-m", "-f", "{{.Dir}}"}, flags...)...)
		cmd.Dir = workDir
		cmd.Env = load.EnvIn(env, workDir)
		return cmd.Output()
	}
	out, err := list()
	var exit *exec.ExitError
	if errors.As(err, &exit) && bytes.Contains(exit.Stderr, []byte("vendor")) {
		// The vendor directory is old. It does not matter for this, and the command can
		// have a flag not to use it.
		out, err = list("-mod=readonly")
	}
	if err != nil {
		return nil
	}
	var dirs []string
	for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs
}

// findFiles adds to files those under root with the names that match reports,
// if they belong to the module rooted there, on disk or in the user overlay. It
// skips what the go command skips when it expands ./... : directories whose
// names begin with "." or "_", testdata, vendor and nested modules.
func findFiles(root string, user userOverlay, match func(name string) bool, files map[string]bool) error {
	err := load.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil // unreadable subdirectory: the go command reports it if it matters
		}
		name := d.Name()
		if d.IsDir() {
			if path == root {
				return nil
			}
			if skippedDir(name) {
				return filepath.SkipDir
			}
			if user.exists(filepath.Join(path, "go.mod"), os.Stat) {
				return filepath.SkipDir
			}
			return nil
		}
		if !match(name) {
			return nil
		}
		if _, ok := user[path]; ok {
			return nil // the overlay decides; see below
		}
		info, err := os.Stat(path) // follows symlinks, like the go command
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		files[filepath.Clean(path)] = true
		return nil
	})
	if err != nil {
		return err
	}
	for path, backing := range user {
		if backing != "" && match(filepath.Base(path)) && inModuleTree(root, path, user) {
			files[path] = true
		}
	}
	return nil
}

// inModuleTree reports whether the go command would see path, a file, when
// it expands root/... : path lies under root, outside the directories
// findFiles skips.
func inModuleTree(root, path string, user userOverlay) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	dir := root
	parts := strings.Split(rel, string(filepath.Separator))
	for _, name := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, name)
		if skippedDir(name) || user.exists(filepath.Join(dir, "go.mod"), os.Stat) {
			return false
		}
	}
	return true
}

// skippedDir reports whether the go command skips a directory with this name
// when it expands a ./... pattern.
func skippedDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor"
}

// isGotyName reports whether a file with this name is a .gty file the go
// command would consider: not one whose name begins with "." or "_".
func isGotyName(name string) bool { return gotyfile.Is(name) && !isIgnored(name) }

func isGoName(name string) bool { return strings.HasSuffix(name, ".go") && !isIgnored(name) }

func isIgnored(name string) bool { return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") }

// displayPath shortens path to be relative to dir when it lies inside dir.
func displayPath(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}
