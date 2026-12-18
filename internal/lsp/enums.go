package lsp

import (
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"goty/internal/transpile"
)

// Documents that use the enums of others.
//
// The translation of Level.Warn depends on whether Level is an enum, which is in
// another file. goty-lsp knows what the documents declare and use from their
// names alone (see transpile.Names), so that most edits do not change it, and
// those documents depend on types.
//
// Who holds proxy.editing uses an enumNames.
type enumNames struct {
	p     *proxy
	enums map[string]bool // the names of enums and of their aliases
	// goFiles has the aliases of the .go files of the workspace, by path. It is
	// nil until there is an enum.
	goFiles map[string]*transpile.Names
}

// used reports whether d uses an enum of another file.
func (e *enumNames) used(d *document) bool { return d.names != nil && d.names.Use(e.enums) }

// update finds out which names are enums, and returns the documents that now
// use one, or do not anymore.
func (e *enumNames) update() []*document {
	var docs []*document
	e.p.mu.Lock()
	for _, d := range e.p.docs {
		if d.known != nil {
			docs = append(docs, d)
		}
	}
	e.p.mu.Unlock()

	var names []*transpile.Names
	declared := false
	for _, d := range docs {
		names = append(names, d.known)
		declared = declared || len(d.known.Enums) > 0
	}
	if declared && e.goFiles == nil {
		e.scan()
	}
	old := e.enums
	if e.enums = nil; declared {
		e.enums = transpile.Enums(slices.AppendSeq(names, maps.Values(e.goFiles)))
	}
	if maps.Equal(old, e.enums) {
		return nil
	}
	return slices.DeleteFunc(docs, func(d *document) bool { return d.known.Use(old) == d.known.Use(e.enums) })
}

// updated is update after a change in a document or in a .go file. The documents
// that it affects, other than those in except, get another translation in a
// moment.
func (e *enumNames) updated(except map[*document]bool) {
	for _, d := range e.update() {
		if except[d] {
			continue
		}
		m := e.p.types.module(d)
		m.docs[d] = true
		e.p.types.schedule(m, false)
	}
}

// changed tells that d has other names, or is not a file for gopls anymore.
func (e *enumNames) changed(d *document) {
	old, names := d.known, d.names
	if !e.p.isVirtual(d) {
		names = nil
	}
	if d.known = names; old == names {
		return
	}
	if old == nil {
		old = new(transpile.Names)
	}
	if names == nil {
		names = new(transpile.Names)
	}
	if !slices.Equal(old.Enums, names.Enums) || !slices.Equal(old.Aliases, names.Aliases) {
		e.updated(nil)
	}
}

// opened is changed for several documents, which get their first translation
// after it.
func (e *enumNames) opened(docs []*document) {
	opened := make(map[*document]bool)
	for _, d := range docs {
		opened[d] = true
		if d.known = nil; e.p.isVirtual(d) {
			d.known = d.names
		}
	}
	e.updated(opened)
}

// goChanged tells that the .go file at path is another one, or does not exist
// anymore.
func (e *enumNames) goChanged(path string) {
	if e.goFiles == nil || !strings.HasSuffix(path, ".go") {
		return
	}
	var aliases []transpile.Alias
	if old := e.goFiles[path]; old != nil {
		aliases = old.Aliases
	}
	if e.readGo(path); !slices.Equal(aliases, e.goFiles[path].Aliases) {
		e.updated(nil)
	}
}

func (e *enumNames) readGo(path string) {
	text, _ := e.p.types.read(path)
	e.goFiles[path] = transpile.GoAliases(text)
}

// scan reads the .go files of the workspace.
func (e *enumNames) scan() {
	e.goFiles = make(map[string]*transpile.Names)
	for _, f := range e.p.folders {
		for _, root := range f.roots {
			filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				switch {
				case err != nil:
				case d.IsDir():
					if path != root && skippedDir(d.Name()) {
						return filepath.SkipDir
					}
				case strings.HasSuffix(path, ".go"):
					e.readGo(path)
				}
				return nil
			})
		}
	}
	for path := range e.p.types.files { // open, and maybe outside the workspace
		e.readGo(path)
	}
}
