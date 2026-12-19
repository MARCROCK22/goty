package driver

import (
	"bytes"
	gobuild "go/build"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// This file finds the files that the packages of a copy use. go list does not do: it only
// knows those of a platform, and the ones that ./... has.

// packageFiles returns the source files of the packages in dirs, which are in the main
// modules, and of those that they import from any of the modules, on any platform; and the
// files that they embed. The .gty files have the .go name, unless they are embedded.
func (t *tree) packageFiles(dirs []string) map[string]bool {
	used := make(map[string]bool)
	seen := make(map[string]bool)
	for len(dirs) > 0 {
		dir := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		p := t.readPackage(dir)
		imports, patterns := p.Imports, p.EmbedPatterns
		files := slices.Concat(p.GoFiles, p.CgoFiles, p.InvalidGoFiles, p.IgnoredGoFiles, p.IgnoredOtherFiles,
			p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles)
		if t.moduleOf(dir).main { // nobody tests the others
			imports = slices.Concat(imports, p.TestImports, p.XTestImports)
			patterns = slices.Concat(patterns, p.TestEmbedPatterns, p.XTestEmbedPatterns)
			files = slices.Concat(files, p.TestGoFiles, p.XTestGoFiles)
		}
		for _, name := range files {
			used[filepath.Join(dir, name)] = true
		}
		for _, pattern := range patterns {
			for _, name := range embedded(os.DirFS(dir), pattern) {
				used[filepath.Join(dir, filepath.FromSlash(name))] = true
			}
		}
		for _, imported := range imports {
			dirs = append(dirs, t.packageDirs(imported)...)
		}
	}
	return used
}

// packageDirs returns the directories that can have the package with an import path, among
// those of the modules: there are several if a version of a module is in each.
func (t *tree) packageDirs(importPath string) []string {
	has := func(m *treeModule) bool { return importPath == m.path || strings.HasPrefix(importPath, m.path+"/") }
	longest := 0
	for _, m := range t.modules {
		if has(m) {
			longest = max(longest, len(m.path))
		}
	}
	var dirs []string
	for _, m := range t.modules {
		if !has(m) || len(m.path) < longest {
			continue
		}
		dir := filepath.Join(m.dir, filepath.FromSlash(importPath[len(m.path):]))
		if info, err := os.Stat(dir); err == nil && info.IsDir() && m.holds(t, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// readPackage returns the package in dir, with the files for all platforms. If something
// is wrong with them, go will say it.
func (t *tree) readPackage(dir string) *gobuild.Package {
	ctxt := gobuild.Default
	ctxt.UseAllFiles, ctxt.CgoEnabled = true, true
	ctxt.ReadDir = t.sourcesIn
	ctxt.OpenFile = func(file string) (io.ReadCloser, error) {
		text, err := t.sourceText(file)
		return io.NopCloser(bytes.NewReader(text)), err
	}
	p, _ := ctxt.ImportDir(dir, 0)
	return p
}

// sourceText returns the contents of a file, which is a .gty one if it has its .go name.
func (t *tree) sourceText(file string) ([]byte, error) {
	if f := t.e.files[file]; f != nil {
		return f.text, nil
	}
	return t.e.set.read(file)
}

// sourcesIn returns the files in dir, with the .gty ones by their .go names. It leaves out
// those that git ignores and that say that they are not of the package.
func (t *tree) sourcesIn(dir string) ([]fs.FileInfo, error) {
	var names []string
	for _, name := range t.e.set.filesIn(dir) {
		file := filepath.Join(dir, name)
		if goty := goName(file); isGotyName(name) && t.e.files[goty] != nil {
			name, file = filepath.Base(goty), goty
		}
		_, inCopy := t.files[t.place(file)]
		if f := t.e.files[file]; f != nil {
			_, inCopy = t.files[t.place(f.goty)]
		}
		if !inCopy && isGoName(name) {
			if text, err := t.sourceText(file); err == nil && slices.Contains(constraintTags(text), "ignore") {
				continue
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	var infos []fs.FileInfo
	for _, name := range slices.Compact(names) {
		infos = append(infos, sourceInfo(name))
	}
	return infos, nil
}

// A sourceInfo is a file of which only the name matters.
type sourceInfo string

func (i sourceInfo) Name() string       { return string(i) }
func (i sourceInfo) Size() int64        { return 0 }
func (i sourceInfo) Mode() fs.FileMode  { return 0 }
func (i sourceInfo) ModTime() time.Time { return time.Time{} }
func (i sourceInfo) IsDir() bool        { return false }
func (i sourceInfo) Sys() any           { return nil }

// embedded returns the names of the files in dir, the directory of a package, that
// go:embed takes for a pattern.
func embedded(dir fs.FS, pattern string) []string {
	pattern, all := strings.CutPrefix(pattern, "all:")
	matches, _ := fs.Glob(dir, pattern)
	var files []string
	for _, match := range matches {
		fs.WalkDir(dir, match, func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // go says it
			}
			skip := error(nil)
			if d.IsDir() {
				skip = fs.SkipDir
			}
			switch base := path.Base(name); {
			case slices.Contains([]string{".git", ".hg", ".svn", ".bzr"}, base),
				name != match && !all && strings.ContainsAny(base[:1], "._"):
				return skip
			case d.IsDir():
				if _, err := fs.Stat(dir, path.Join(name, "go.mod")); err == nil {
					return skip // another module
				}
			case d.Type().IsRegular():
				files = append(files, name)
			}
			return nil
		})
	}
	return files
}
