package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/token"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Files whose translation needs types, and errors in .gty files.
//
// goty translates most files on their own. When it cannot, it type-checks the
// package of the file, which takes another run or two of the go command, so it
// keeps the translation in a cache.
//
// goty never stops because a .gty file has an error: the file may have nothing
// to do with the command. Instead, go gets a stub in its place, and its messages
// tell whether the error matters: see transpile.Source.Stub.

// wantsTypes reports whether go compiles packages for the command, so that it
// needs the complete translation of every file. Other commands look at the
// imports.
func (inv *invocation) wantsTypes() bool {
	switch inv.sub {
	case "build", "install", "run", "test", "vet":
		return true
	case "list":
		return inv.hasFlag("export") || inv.hasFlag("compiled")
	}
	return false
}

// wantsTests reports whether the command works with the test files too.
func (inv *invocation) wantsTests() bool {
	return inv.sub == "test" || inv.sub == "vet" || inv.sub == "list" && inv.hasFlag("test")
}

// hasFlag reports whether the arguments have the flag called name.
func (inv *invocation) hasFlag(name string) bool {
	for _, a := range inv.args {
		if n, _, _, ok := splitFlag(a); ok && n == name {
			return true
		}
	}
	return false
}

// loadFlags are the build flags that tell go which files and packages to use,
// and those for which it compiles the dependencies in another way.
var loadFlags = set("asan", "buildmode", "compiler", "installsuffix", "mod", "modcacherw", "modfile", "msan", "race", "tags", "trimpath")

// loadArgs returns the flags among the arguments that matter to type-check the
// packages.
func (inv *invocation) loadArgs() []string {
	var flags []string
	for i := inv.chdirLen; i < len(inv.args); i++ {
		a := inv.args[i]
		if a == "--" || a == "-args" || a == "--args" {
			break
		}
		name, value, hasValue, ok := splitFlag(a)
		if !ok {
			if inv.sub != "test" && inv.sub != "vet" {
				break // the flags end here
			}
			continue
		}
		if !hasValue && (buildValueFlags[name] || commandValueFlags[inv.sub][strings.TrimPrefix(name, "test.")]) && i+1 < len(inv.args) {
			i++
			value, hasValue = inv.args[i], true
		}
		if !loadFlags[name] {
			continue
		}
		if hasValue {
			flags = append(flags, "-"+name+"="+value)
		} else {
			flags = append(flags, "-"+name)
		}
	}
	return flags
}

// A typed is the translation of a file that needed types. If the file is not
// part of any package, for example because of its build constraints, it is the
// zero value.
type typed struct {
	Result   *transpile.Result
	Errors   []load.Error // if it could not be translated
	CgoFails bool         // the result is a sketch for cgo

	Defaults []transpile.DefaultUse // in an exported translation
}

// typer translates files that need types.
type typer struct {
	goBin, workDir string
	inv            *invocation
	env            []string
	set            *sources
	stderr         io.Writer
	overlay        string                 // an overlay JSON file with the contents of the .gty files as they are
	files          map[string]*translated // by .go name
	fset           *token.FileSet
	export         bool // the translations are those of goty export, with its errors for the files that fail
}

// translate returns the translations of the files with the .go names paths.
func (t *typer) translate(paths []string) (map[string]typed, error) {
	results := make(map[string]typed)
	cache := t.openCache()
	cached := make([]typed, len(paths))
	found := make([]bool, len(paths))
	parallel(len(paths), func(i int) { cached[i], found[i] = cache.get(t.files[paths[i]].unparsed()) })
	var missing []string
	for i, p := range paths {
		if found[i] {
			results[p] = cached[i]
		} else {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return results, nil
	}

	// The packages of the files: those that the files named on the command line
	// make up, or else the ones in their directories.
	named := make(map[string]bool)
	for _, f := range t.inv.fileArgs() {
		if !filepath.IsAbs(f) {
			f = filepath.Join(t.workDir, f)
		}
		named[goName(filepath.Clean(f))] = true
	}
	var dirs, files []string
	tests := false
	for _, p := range missing {
		tests = tests || strings.HasSuffix(p, "_test.go")
		if named[p] {
			files = t.inv.sourceArgs()
			continue
		}
		dir := filepath.Dir(p)
		if rel, err := filepath.Rel(t.workDir, dir); err == nil {
			dir = "." + string(filepath.Separator) + rel
		}
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, patterns := range [][]string{slices.Compact(dirs), files} {
		if len(patterns) == 0 {
			continue
		}
		if err := t.load(patterns, tests, missing, results, cache); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// load type-checks the packages that patterns name, and adds to results the
// translations of those of paths that are in them.
func (t *typer) load(patterns []string, tests bool, paths []string, results map[string]typed, cache *typeCache) error {
	pkgs, err := load.List(load.Config{
		Go:      t.goBin,
		Dir:     t.workDir,
		Env:     t.env,
		Flags:   t.inv.loadArgs(),
		Overlay: t.overlay,
		Stderr:  t.stderr,
		Fset:    t.fset,
		IsGoty:  func(path string) bool { return t.files[path] != nil },
		Source: func(path string) *transpile.Source {
			if f := t.files[path]; f != nil {
				return f.parse()
			}
			return nil
		},
		ReadFile: t.set.read,
	}, patterns, tests)
	if err != nil {
		return err
	}
	var targets []*load.Package
	byPath := make(map[string]*load.Package)
	for _, path := range paths {
		if p := pkgs.Find(path); p != nil {
			byPath[path] = p
			targets = append(targets, p)
		} else if _, ok := results[path]; !ok {
			results[path] = typed{}
			cache.put(t.files[path].unparsed(), typed{}, []string{filepath.Dir(path)})
		}
	}
	if err := pkgs.Load(targets); err != nil {
		return err
	}
	for path, p := range byPath {
		src := t.files[path].parse()
		if pkgs.CgoFails(p) {
			// go will say why, and it will not compile the package.
			results[path] = typed{Result: src.CgoSketch(), CgoFails: true}
			continue
		}
		info := pkgs.Check(p)
		// If there are errors, go would find them too, but it would talk about
		// the variables of the translation.
		r := typed{Errors: info.Errors}
		if len(r.Errors) == 0 {
			r.Result, err = t.translation(src, &info.Types)
			var list scanner.ErrorList
			switch {
			case err == nil:
			case errors.Is(err, transpile.ErrTypes):
				// go does not compile a package if it cannot compile one that it
				// imports, so it only says what is wrong with that one.
				r.Errors = []load.Error{{Pos: t.fset.Position(src.AST.Name.Pos()), Msg: "goty cannot find the type of an expression"}}
				if dep := pkgs.Broken(p); dep != "" {
					r.Errors[0].Msg = "the package uses " + dep + ", which has errors"
				}
			case errors.As(err, &list):
				for _, e := range list {
					r.Errors = append(r.Errors, load.Error{Pos: e.Pos, Msg: e.Msg})
				}
			default:
				return err
			}
		}
		if t.export && r.Result != nil {
			r.Defaults = src.DefaultUses(t.fset, &info.Types)
		}
		results[path] = r
		cache.put(src, r, pkgs.Inputs(p))
	}
	return nil
}

// translation returns the translation of src for the command.
func (t *typer) translation(src *transpile.Source, types *transpile.Types) (*transpile.Result, error) {
	if !t.export {
		return src.Translate(transpile.Build, types)
	}
	text, err := src.Export(types)
	if err != nil {
		return nil, err
	}
	return &transpile.Result{Go: text, Map: new(srcmap.Map)}, nil
}

// sourceArgs returns the source files named on the command line, with the .go
// names of the .gty files.
func (inv *invocation) sourceArgs() []string {
	var files []string
	for i, a := range inv.args {
		switch {
		case slices.Contains(inv.gotyFiles, i):
			files = append(files, goName(a))
		case strings.HasSuffix(a, ".go") && !strings.HasPrefix(a, "-"):
			if inv.sub == "run" && len(files) > 0 && i > 0 && !isSourceName(inv.args[i-1]) {
				return files // arguments of the program
			}
			files = append(files, a)
		case inv.sub == "run" && len(files) > 0:
			return files
		}
	}
	return files
}

func isSourceName(name string) bool {
	return strings.HasSuffix(name, ".go") || gotyfile.Is(name)
}

// A typeCache keeps translations that need types on disk. An entry is valid
// while the files that the types come from are the same.
type typeCache struct {
	dir  string   // "" if there is no cache
	base []byte   // a hash of what all the entries depend on
	dirs sync.Map // of functions that return the hash of a directory
}

// cacheEntry is the content of a file of the cache: a typed, with its Result
// in Go and Map.
type cacheEntry struct {
	Dirs   map[string]string // the hash of each directory with sources of the types
	Go     string
	Map    *srcmap.Map
	Marks  []transpile.Mark
	Errors []load.Error

	Defaults []transpile.DefaultUse
}

// openCache returns the cache for the files of a command. Without a directory
// for it, or with files that are not on disk, it keeps nothing.
func (t *typer) openCache() *typeCache {
	h := t.set.settings(t.goBin, t.workDir, t.inv.loadArgs(), t.env)
	if h == nil {
		return &typeCache{}
	}
	writeParts(h, strconv.FormatBool(t.export))
	writeParts(h, t.inv.sourceArgs()...)
	return &typeCache{dir: cacheDir(), base: h.Sum(nil)}
}

// writeParts writes parts to h so that others do not give the same.
func writeParts(h io.Writer, parts ...string) {
	for _, p := range parts {
		io.WriteString(h, strconv.Itoa(len(p))+":"+p)
	}
}

// settings returns a hash of what says which packages there are for a go command
// that runs in workDir with the build flags flags: the programs, the settings and
// the module files. It returns nil if there is no cache, or if some files are not
// on disk.
func (set *sources) settings(goBin, workDir string, flags, env []string) hash.Hash {
	goty, err := os.Executable()
	if err != nil || cacheDir() == "" || len(set.user) > 0 {
		return nil
	}
	programs := programID(goty, goBin)
	if programs == "" {
		return nil
	}
	h := sha256.New()
	writeParts(h, programs)
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return !strings.HasPrefix(name, "GO") && !strings.HasPrefix(name, "CGO_") && !cgoVars[name]
	})
	slices.Sort(env)
	writeParts(h, env...)
	writeParts(h, "flags")
	writeParts(h, flags...)
	writeParts(h, "files")
	if path := goEnvPath(); path != "" {
		data, _ := os.ReadFile(path)
		writeParts(h, string(data))
	}
	files := []string{os.Getenv("GOWORK"), goflagsValue(flags, "modfile")}
	for dir := workDir; ; dir = filepath.Dir(dir) {
		files = append(files, filepath.Join(dir, "go.work"), filepath.Join(dir, "go.work.sum"))
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, dir := range set.modules {
		files = append(files, filepath.Join(dir, "go.mod"), filepath.Join(dir, "go.sum"), filepath.Join(dir, "vendor", "modules.txt"))
	}
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			writeParts(h, f, string(data))
		}
	}
	return h
}

func (c *typeCache) path(src *transpile.Source) string {
	h := sha256.New()
	h.Write(c.base)
	io.WriteString(h, src.Name+"\x00")
	h.Write(src.Src)
	return filepath.Join(c.dir, hex.EncodeToString(h.Sum(nil)))
}

// get returns the translation of src in the cache, if there is one that is
// still valid.
func (c *typeCache) get(src *transpile.Source) (typed, bool) {
	if c.dir == "" {
		return typed{}, false
	}
	path := c.path(src)
	data, err := os.ReadFile(path)
	if err != nil {
		return typed{}, false
	}
	var e cacheEntry
	if json.Unmarshal(data, &e) != nil {
		return typed{}, false
	}
	for dir, hash := range e.Dirs {
		if c.hashDir(dir) != hash {
			return typed{}, false
		}
	}
	touch(path)
	r := typed{Errors: e.Errors, Defaults: e.Defaults}
	if e.Map != nil {
		r.Result = &transpile.Result{Go: []byte(e.Go), Map: e.Map, Marks: e.Marks}
	}
	return r, true
}

// put adds the translation of src, whose types come from the files in dirs.
// Errors do not matter: the cache only saves time.
func (c *typeCache) put(src *transpile.Source, r typed, dirs []string) {
	if c.dir == "" {
		return
	}
	e := cacheEntry{Dirs: make(map[string]string), Errors: r.Errors, Defaults: r.Defaults}
	if r.Result != nil {
		e.Go, e.Map, e.Marks = string(r.Result.Go), r.Result.Map, r.Result.Marks
	}
	for _, dir := range dirs {
		e.Dirs[dir] = c.hashDir(dir)
	}
	if data, err := json.Marshal(e); err == nil {
		writeCache(c.path(src), data)
	}
}

// cgoVars are the environment variables that say how cgo runs the C compiler,
// besides those that begin with CGO_.
var cgoVars = set("CC", "CXX", "PKG_CONFIG", "PKG_CONFIG_PATH")

// hashDir returns a hash of the Go and goty files in dir, and of those that cgo
// can read: C code and headers.
func (c *typeCache) hashDir(dir string) string {
	hash, _ := c.dirs.LoadOrStore(dir, sync.OnceValue(func() string { return hashDir(dir) }))
	return hash.(func() string)()
}

func hashDir(dir string) string {
	h := sha256.New()
	entries, _ := os.ReadDir(dir)
	names := make(map[string]bool)
	for _, e := range entries {
		names[e.Name()] = true
	}
	for _, e := range entries {
		if name := e.Name(); isSourceName(name) || cExts[filepath.Ext(name)] {
			if strings.HasSuffix(name, ".go") && slices.ContainsFunc(gotyfile.Names(name), func(name string) bool { return names[name] }) {
				text, _ := os.ReadFile(filepath.Join(dir, name))
				if transpile.IsExport(name, text) {
					continue // the types come from the .gty file
				}
			}
			io.WriteString(h, name+"\x00")
			hashFile(h, filepath.Join(dir, name))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// cExts are the extensions of the files of C that go looks at.
var cExts = set(".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".hxx", ".m")

func hashFile(h hash.Hash, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		io.WriteString(h, "missing")
		return
	}
	sum := sha256.Sum256(data)
	h.Write(sum[:])
}

// errorFilter writes the messages of goty's own errors where go reports the
// errors of a stub: see transpile.Source.Stub.
type errorFilter struct {
	messages []string // by number
}

var (
	errorMarker   = regexp.MustCompile(transpile.ErrorMarker + `(\d+)`)
	errorPosition = regexp.MustCompile(`:\d+: `)
)

// replace returns text, whole lines, with the messages. If isJSON is set, the
// text has lines of JSON.
func (f *errorFilter) replace(text []byte, isJSON bool) []byte {
	if !bytes.Contains(text, []byte(transpile.ErrorMarker)) {
		return text
	}
	var out []byte
	for line := range bytes.Lines(text) {
		first := bytes.TrimLeft(line, " \t")[0]
		out = f.replaceLine(out, line, isJSON && (first == '{' || first == '"'))
	}
	return out
}

// replaceLine appends line to out with the messages. quoted says whether they
// are in JSON strings.
func (f *errorFilter) replaceLine(out, line []byte, quoted bool) []byte {
	for {
		loc := errorMarker.FindSubmatchIndex(line)
		if loc == nil {
			return append(out, line...)
		}
		n, err := strconv.Atoi(string(line[loc[2]:loc[3]]))
		if err != nil || n >= len(f.messages) {
			out = append(out, line[:loc[1]]...)
			line = line[loc[1]:]
			continue
		}
		msg := f.messages[n]

		// The error goes from the end of its position to the end of the line.
		start, end := 0, len(bytes.TrimSuffix(line, []byte("\n")))
		if quoted {
			if data, err := json.Marshal(msg); err == nil {
				msg = string(data[1 : len(data)-1])
			}
			for i := 0; i < loc[0]; i++ {
				switch {
				case line[i] == '"':
					start = i + 1
				case line[i] == '\\':
					if i++; line[i] == 'n' || line[i] == 't' {
						start = i + 1
					}
				}
			}
			if i := bytes.IndexAny(line[loc[1]:end], "\"\\"); i >= 0 {
				end = loc[1] + i
			}
		}
		if pos := errorPosition.FindIndex(line[start:loc[0]]); pos != nil {
			start += pos[1]
		} else if i := bytes.Index(line[start:loc[0]], []byte(": ")); i >= 0 {
			start += i + 2
		}
		out = append(append(out, line[:start]...), msg...)
		line = line[end:]
	}
}
