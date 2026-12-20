package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// A typeLoader type-checks the packages of the documents whose translation
// depends on types. If there are none, it does nothing but keep the open .go
// files.
//
// The go command says what is in a package and what it imports, which takes a
// while, so it runs in the background, and only when its answer may be another.
// Type-checking the package after an edit is part of the translation of the
// document: what the editor asks next has to see it.
//
// Who holds proxy.editing uses a typeLoader.
type typeLoader struct {
	p       *proxy
	fset    *token.FileSet
	env     []string // gopls's env setting, as VAR=value
	flags   []string // gopls's buildFlags setting
	modules map[string]*module
	roots   map[string]string  // directory -> that of its module
	files   map[string]*goFile // the .go files that the editor has open
}

// A module is a module, or a directory outside any module, with documents whose
// translation depends on types.
type module struct {
	dir   string
	inMod bool // has a go.mod file
	docs  map[*document]bool
	// asked has the documents whose types something asked for, such as an action.
	// Their translation may not depend on them.
	asked map[*document]bool

	pkgs *load.Packages // nil if they are not loaded
	err  error          // of the last load

	loading chan struct{} // closed at the end of a load; nil if there is none
	reload  bool          // load again
	timer   *time.Timer   // for a load, or another translation of the documents
	// unknown has the imports and the files of documents that were not in the
	// packages. Loading them again will not help.
	unknown map[string]bool
}

const (
	// loadTimeout is how long goty-lsp waits for the types before it opens
	// documents that need them. gopls is loading the same packages then.
	loadTimeout = 10 * time.Second
	// editDelay is how long goty-lsp waits after an edit before it looks at
	// the other documents that it can change.
	editDelay = 100 * time.Millisecond
)

func newTypeLoader(p *proxy) *typeLoader {
	return &typeLoader{
		p:       p,
		fset:    token.NewFileSet(),
		modules: make(map[string]*module),
		roots:   make(map[string]string),
		files:   make(map[string]*goFile),
	}
}

// root returns the directory of the module that has the directory dir, or dir if
// there is none.
func (t *typeLoader) root(dir string) string {
	root, ok := t.roots[dir]
	if !ok {
		root = dir
		for up := dir; ; up = filepath.Dir(up) {
			if _, err := os.Stat(filepath.Join(up, "go.mod")); err == nil {
				root = up
				break
			}
			if up == filepath.Dir(up) {
				break
			}
		}
		t.roots[dir] = root
	}
	return root
}

// module returns the module of d.
func (t *typeLoader) module(d *document) *module {
	root := t.root(filepath.Dir(d.goty))
	m := t.modules[root]
	if m == nil {
		_, err := os.Stat(filepath.Join(root, "go.mod"))
		m = &module{dir: root, inMod: err == nil, docs: make(map[*document]bool), asked: make(map[*document]bool), unknown: make(map[string]bool)}
		t.modules[root] = m
	}
	return m
}

// info returns what is known of the types in the package of d, whose translation
// depends on them, or nil if it is nothing yet, and what is wrong.
func (t *typeLoader) info(d *document) (*load.Info, error) {
	t.module(d).docs[d] = true
	return t.ask(d)
}

// ask is info for a document whose translation may not depend on types.
func (t *typeLoader) ask(d *document) (*load.Info, error) {
	m := t.module(d)
	m.asked[d] = true
	if m.pkgs == nil {
		if m.err == nil {
			t.load(m)
		}
		return nil, m.err
	}
	pkg := m.pkgs.Find(d.goPath)
	missing := []string{d.goPath}
	if pkg != nil {
		missing = m.pkgs.Unknown(pkg)
	}
	for _, path := range missing {
		if !m.unknown[path] {
			m.unknown[path] = true
			t.schedule(m, true)
		}
	}
	if pkg == nil {
		return nil, m.err
	}
	return m.pkgs.Check(pkg), m.err
}

// needs reports whether the last translation of d depended on types.
func (t *typeLoader) needs(d *document) bool {
	for _, m := range t.modules {
		if m.docs[d] {
			return true
		}
	}
	return false
}

// forget tells that the translation of d does not depend on types.
func (t *typeLoader) forget(d *document) {
	for _, m := range t.modules {
		delete(m.docs, d)
	}
}

// closed tells that d is not a file for gopls anymore.
func (t *typeLoader) closed(d *document) {
	t.forget(d)
	for _, m := range t.modules {
		delete(m.asked, d)
		delete(m.unknown, d.goPath)
	}
}

// all returns the documents whose packages are to be loaded.
func (m *module) all() map[*document]bool {
	all := maps.Clone(m.asked)
	maps.Copy(all, m.docs)
	return all
}

// forgetKnown removes from m.unknown what the packages have now, or nobody asks
// for: it can be unknown again later, in other packages.
func (m *module) forgetKnown() {
	unknown := make(map[string]bool)
	for d := range m.all() {
		pkg := m.pkgs.Find(d.goPath)
		if pkg == nil {
			unknown[d.goPath] = true
			continue
		}
		for _, path := range m.pkgs.Unknown(pkg) {
			unknown[path] = true
		}
	}
	maps.DeleteFunc(m.unknown, func(path string, _ bool) bool { return !unknown[path] })
}

// edited tells that the contents of the file with the .go name path were old and
// are text. They are nil if there is no file.
func (t *typeLoader) edited(path string, old, text []byte) {
	if bytes.Equal(old, text) && (old == nil) == (text == nil) {
		return
	}
	// The go command looks at the beginning of a file to tell whether it is in
	// the package. For the imports, see info.
	reload := !bytes.Equal(header(old), header(text))
	for _, m := range t.modules {
		if m.pkgs != nil && m.pkgs.Changed(path) || reload {
			t.schedule(m, reload)
		}
	}
}

// header returns the part of a file up to its package clause, or up to the
// import of "C", which comes after the C code of the file.
func header(text []byte) []byte {
	if i := bytes.Index(text, []byte(`import "C"`)); i >= 0 {
		return text[:i]
	}
	start := 0
	if !bytes.HasPrefix(text, []byte("package ")) {
		if start = bytes.Index(text, []byte("\npackage ")); start < 0 {
			return text
		}
		start++
	}
	if n := bytes.IndexByte(text[start:], '\n'); n >= 0 {
		return text[:start+n+1]
	}
	return text
}

// changedOnDisk tells that a .go file that is not open, or one that says how to
// build the packages, is another one or does not exist anymore.
func (t *typeLoader) changedOnDisk(path string) {
	if filepath.Base(path) == "go.mod" {
		t.roots = make(map[string]string)
	}
	t.p.enums.changedOnDisk(path)
	if len(t.modules) == 0 {
		return
	}
	if filepath.Base(path) == "go.mod" {
		// The documents can be in another module.
		var docs []*document
		for _, m := range t.modules {
			if m.timer != nil {
				m.timer.Stop()
			}
			for d := range m.docs {
				docs = append(docs, d)
			}
			m.docs = nil
		}
		old := t.modules
		t.modules = make(map[string]*module)
		for _, m := range old {
			for d := range m.asked {
				t.module(d).asked[d] = true
			}
		}
		for _, d := range docs {
			m := t.module(d)
			m.docs[d] = true
			if o := old[m.dir]; o != nil {
				m.pkgs = o.pkgs // while there is nothing better
				delete(old, m.dir)
			}
			t.schedule(m, true)
		}
		return
	}
	for _, m := range t.modules {
		if m.pkgs != nil {
			m.pkgs.Changed(path)
		}
		clear(m.unknown)
		m.err = nil
		t.schedule(m, true)
	}
}

// schedule has the documents of m translated again in a moment, and its
// packages loaded again before if reload is set.
func (t *typeLoader) schedule(m *module, reload bool) {
	m.reload = m.reload || reload
	if m.timer != nil {
		m.timer.Reset(editDelay)
		return
	}
	m.timer = time.AfterFunc(editDelay, func() {
		t.p.editing.Lock()
		defer t.p.editing.Unlock()
		if t.modules[m.dir] != m || t.p.exited() {
			return
		}
		if m.reload {
			t.load(m) // translates them at the end
		} else {
			t.p.syncTyped(m)
		}
	})
}

// config returns how to run the go command in dir.
func (t *typeLoader) config(dir string) load.Config {
	return load.Config{Go: "go", Dir: dir, Env: slices.Concat(os.Environ(), t.env), Flags: t.flags, Context: t.p.commands.ctx}
}

// load finds the packages of the documents of m, in the background.
func (t *typeLoader) load(m *module) {
	if m.loading != nil {
		m.reload = true
		return
	}
	m.reload = false
	docs := m.all()
	if len(docs) == 0 {
		return
	}
	done := t.p.commands.start()
	if done == nil {
		return
	}
	m.loading = make(chan struct{})

	var paths, patterns []string
	tests := false
	for d := range docs {
		paths = append(paths, d.goPath)
		tests = tests || gotyfile.IsTest(d.goty)
	}
	slices.Sort(paths)
	if m.inMod {
		for _, path := range paths {
			if rel, err := filepath.Rel(m.dir, filepath.Dir(path)); err == nil {
				patterns = append(patterns, "."+string(filepath.Separator)+rel)
			}
		}
		patterns = slices.Compact(patterns)
	}
	goty := t.p.virtualFiles()
	if !m.inMod {
		// Without a module, the package is the files of the directory.
		entries, _ := os.ReadDir(m.dir)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".go") {
				patterns = append(patterns, filepath.Join(m.dir, e.Name()))
			}
		}
		for path := range goty {
			if filepath.Dir(path) == m.dir {
				patterns = append(patterns, path)
			}
		}
		slices.Sort(patterns)
		patterns = slices.Compact(patterns)
	}
	// The documents can change while it loads.
	names, texts := make(map[string]string), make(map[string][]byte)
	for path, d := range goty {
		names[path], texts[path] = d.goty, d.text
	}
	overlay, remove, err := t.overlay(goty)
	cfg := t.config(m.dir)
	cfg.Overlay = overlay
	cfg.Fset = t.fset
	cfg.IsGoty = func(path string) bool { return goty[path] != nil }
	cfg.Source = t.p.source
	cfg.LoadSource = func(path string) *transpile.Source {
		return transpile.Parse(token.NewFileSet(), names[path], texts[path])
	}
	cfg.ReadFile, cfg.ListFile = t.read, os.ReadFile
	go func() {
		var pkgs *load.Packages
		if err == nil {
			pkgs, err = load.List(cfg, patterns, tests)
		}
		if err == nil {
			var targets []*load.Package
			for _, path := range paths {
				if pkg := pkgs.Find(path); pkg != nil {
					targets = append(targets, pkg)
				}
			}
			err = pkgs.Load(targets)
		}
		remove()
		done()

		t.p.editing.Lock()
		defer t.p.editing.Unlock()
		close(m.loading)
		m.loading = nil
		if t.modules[m.dir] != m || t.p.exited() {
			return
		}
		m.err = err
		if err == nil {
			if m.pkgs != nil {
				pkgs.TakeFiles(m.pkgs)
			}
			m.pkgs = pkgs
			m.forgetKnown()
		} else {
			fmt.Fprintf(t.p.log, "goty-lsp: loading the packages in %s: %v\n", m.dir, err)
		}
		if m.reload {
			t.load(m)
		}
		t.p.syncTyped(m)
	}()
}

// overlay writes an overlay for the go command with the open files and goty,
// the documents by their .go name, as they are: the go command only looks at the
// beginning of the files, which is Go. The function removes it.
func (t *typeLoader) overlay(goty map[string]*document) (path string, remove func(), err error) {
	dir, err := os.MkdirTemp("", "goty-lsp-")
	if err != nil {
		return "", func() {}, err
	}
	remove = func() { os.RemoveAll(dir) }
	replace := make(map[string]string)
	write := func(path string, text []byte) {
		file := filepath.Join(dir, fmt.Sprintf("%d.go", len(replace)))
		err = errors.Join(err, os.WriteFile(file, text, 0o600))
		replace[path] = file
	}
	for path, d := range goty {
		if d.open {
			write(path, d.text)
		} else {
			replace[path] = d.goty
		}
	}
	for path := range t.files {
		if text, readErr := t.read(path); readErr == nil && goty[path] == nil {
			write(path, text)
		}
	}
	data, _ := json.Marshal(map[string]any{"Replace": replace})
	path = filepath.Join(dir, "overlay.json")
	err = errors.Join(err, os.WriteFile(path, data, 0o600))
	return path, remove, err
}

// prepare loads the packages of those of docs whose translation depends on
// types, and waits for it, so that gopls gets their final translation.
func (t *typeLoader) prepare(docs []*document) {
	needs := make([]bool, len(docs))
	var wg sync.WaitGroup
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, d := range docs {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			if src := t.p.gotySource(d); src != nil {
				_, err := src.Translate(transpile.Editor, nil)
				needs[i] = errors.Is(err, transpile.ErrNeedTypes)
			}
		})
	}
	wg.Wait()
	t.p.enums.opened(docs)
	modules := make(map[*module]bool)
	for i, d := range docs {
		if needs[i] || t.p.enums.used(d) {
			m := t.module(d)
			m.docs[d] = true
			modules[m] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	for _, m := range slices.Collect(maps.Keys(modules)) {
		if m.pkgs == nil && m.err == nil {
			t.load(m)
		}
		if loading := m.loading; loading != nil {
			t.p.editing.Unlock()
			select {
			case <-loading:
			case <-ctx.Done():
			}
			t.p.editing.Lock()
		}
	}
}

// read returns the contents of a file, in the editor if it is open there.
func (t *typeLoader) read(path string) ([]byte, error) {
	if gotyfile.Is(path) {
		t.p.mu.Lock()
		d := t.p.docs[path]
		t.p.mu.Unlock()
		if d != nil && (d.open || d.onDisk) {
			return d.text, nil
		}
	}
	if f := t.files[path]; f != nil {
		if text, err := f.contents(t.p.encoding()); err == nil {
			return text, nil
		}
	}
	return os.ReadFile(path)
}

// A goFile is a .go file that the editor has open.
type goFile struct {
	text    []byte
	version int32
	// pending are the parameters of the notifications about the file since
	// text. Most of the time nobody needs the text.
	pending []json.RawMessage
}

// contents returns the text of the file.
func (f *goFile) contents(enc encoding) ([]byte, error) {
	for len(f.pending) > 0 {
		var v struct {
			TextDocument struct {
				Text    *string `json:"text"`
				Version int32   `json:"version"`
			} `json:"textDocument"`
			ContentChanges []contentChange `json:"contentChanges"`
		}
		if err := json.Unmarshal(f.pending[0], &v); err != nil {
			return nil, err
		}
		if v.TextDocument.Text != nil { // didOpen
			f.text = []byte(*v.TextDocument.Text)
		}
		text, err := applyChanges(f.text, v.ContentChanges, enc)
		if err != nil {
			return nil, err
		}
		f.text, f.version = text, v.TextDocument.Version
		f.pending = f.pending[1:]
	}
	return f.text, nil
}

// goNotification handles a notification of the editor about the file that it
// has open at path, if it is a .go file. hidden tells whether there is a virtual
// file in its place: then nothing depends on the file.
func (t *typeLoader) goNotification(method, path string, params json.RawMessage, hidden bool) {
	if !strings.HasSuffix(path, ".go") {
		return
	}
	var old []byte
	if len(t.modules) > 0 && !hidden {
		old, _ = t.read(path)
	}
	f := t.files[path]
	switch method {
	case "textDocument/didOpen":
		f = &goFile{pending: []json.RawMessage{params}}
		t.files[path] = f
	case "textDocument/didChange":
		if f == nil {
			return
		}
		if f.pending = append(f.pending, params); len(f.pending) > 100 {
			f.contents(t.p.encoding())
		}
	case "textDocument/didClose":
		delete(t.files, path)
	}
	if hidden {
		return
	}
	t.p.enums.goChanged(path)
	if len(t.modules) > 0 {
		text, err := t.read(path)
		if err != nil {
			text = nil
		}
		t.edited(path, old, text)
	}
}
