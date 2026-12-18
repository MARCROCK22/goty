package driver

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// An analyzer of go vet, cgocall, parses again the files of the packages that
// use cgo: what go gives it is the output of cgo, so it looks for each file by
// the name that the //line directives give to its package clause. That is the
// .goty file, which may not be Go.

// forVet makes the analyzer find the translations of the files of ov with
// goty's syntax, if the command of inv runs it. goflags is the GOFLAGS
// setting.
//
// Only the keyword "package" changes its place: nothing reports problems there.
func (ov *overlay) forVet(inv *invocation, goflags []string) error {
	switch inv.sub {
	case "vet":
	case "test":
		// By default, it runs only for the packages of the standard library.
		if !inv.hasFlag("vet") && goflagsValue(goflags, "vet") == "" && !slices.ContainsFunc(ov.modules, isStd) {
			return nil
		}
	default:
		return nil
	}
	cgo := make(map[string]bool) // by directory
	for i := range ov.files {
		f := &ov.files[i]
		if f.kind == plainKind || f.broken {
			continue
		}
		dir := filepath.Dir(f.goty)
		uses, ok := cgo[dir]
		if !ok {
			uses = ov.usesCgo(dir)
			cgo[dir] = uses
		}
		if !uses {
			continue
		}
		if err := f.writeForVet(ov.dir); err != nil {
			return err
		}
	}
	return nil
}

// isStd reports whether the module in dir is the standard library, or the
// commands of go.
func isStd(dir string) bool {
	data, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	return bytes.HasPrefix(data, []byte("module std\n")) || bytes.HasPrefix(data, []byte("module cmd\n"))
}

// usesCgo reports whether a file in dir seems to import "C".
func (ov *overlay) usesCgo(dir string) bool {
	importC := []byte(`"C"`)
	for _, f := range ov.files {
		if filepath.Dir(f.goty) == dir && bytes.Contains(f.text, importC) {
			return true
		}
	}
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		if filepath.Ext(e.Name()) != ".go" {
			return false
		}
		text, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		return bytes.Contains(text, importC)
	})
}

// writeForVet writes the translation of f where it stays from one command to
// the next, if it can, and one in its place whose package clause says that it
// is in that file. If the name changed with each command, go would compile the
// package each time. tmp is the directory of the overlay.
func (f *translated) writeForVet(tmp string) error {
	hash := hashContent(f.result.Go)
	name := "vet-" + hex.EncodeToString(hash[:]) + ".go"
	raw := filepath.Join(cacheDir(), name)
	if _, err := os.Stat(raw); err == nil {
		touch(raw)
	} else {
		writeCache(raw, f.result.Go)
		if _, err := os.Stat(raw); err != nil { // there is no cache
			raw = filepath.Join(tmp, name)
			if err := os.WriteFile(raw, f.result.Go, 0o644); err != nil {
				return err
			}
		}
	}
	out, ok := packageIn(f.result.Go, raw)
	if !ok {
		return nil
	}
	f.added = len(out) - len(f.result.Go)
	return os.WriteFile(f.path, out, 0o644)
}

// packageIn returns src, a Go file, with line directives that say that its
// keyword "package" is in the file name, and that what follows is where it was.
// If it cannot have them, ok is false.
func packageIn(src []byte, name string) (out []byte, ok bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.PackageClauseOnly)
	if err != nil {
		return nil, false
	}
	start, end := f.Package, f.Package+token.Pos(len("package"))
	in, after := fset.PositionFor(start, false), fset.Position(end)
	if strings.ContainsAny(name, "\r\n") || strings.Contains(name, "*/") || strings.Contains(after.Filename, "*/") {
		return nil, false
	}
	out = append(out, src[:in.Offset]...)
	out = fmt.Appendf(out, "/*line %s:%d:%d*/package/*line %s:%d:%d*/", name, in.Line, in.Column, after.Filename, after.Line, after.Column)
	return append(out, src[in.Offset+len("package"):]...), true
}
