package transpile

import (
	"bytes"
	"cmp"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

// Changing the imports of a file, as gopls does it with those of a Go file. What
// comes after them can have any error.

// An Import is an import of a file. Its name is the one that the file gives to
// the package, or empty.
type Import struct{ Name, Path string }

func (i Import) String() string {
	if i.Name == "" {
		return strconv.Quote(i.Path)
	}
	return i.Name + " " + strconv.Quote(i.Path)
}

// An importFile is the beginning of a file, up to the last import declaration.
type importFile struct {
	src  []byte
	ast  *ast.File
	file *token.File
}

func parseImports(src []byte) (*importFile, bool) {
	fset := token.NewFileSet()
	// It can be a file of Go, where goty's keywords are names.
	f, err := parser.ParseFile(fset, "a.go", src, parser.ImportsOnly|parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || f == nil || f.Name == nil {
		return nil, false
	}
	return &importFile{src, f, fset.File(f.Package)}, true
}

// Imports returns the imports of src, a file of goty or of Go. It reports false
// if they have errors.
func Imports(src []byte) ([]Import, bool) {
	f, ok := parseImports(src)
	if !ok {
		return nil, false
	}
	return f.imports()
}

func (f *importFile) imports() (list []Import, ok bool) {
	for _, spec := range f.ast.Imports {
		imp, ok := ImportOf(spec)
		if !ok {
			return nil, false
		}
		list = append(list, imp)
	}
	return list, true
}

// ImportOf returns the import that a spec declares, which is an *[ast.ImportSpec]. It
// reports false if its path is not a string.
func ImportOf(s ast.Spec) (Import, bool) {
	spec := s.(*ast.ImportSpec)
	path, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return Import{}, false
	}
	imp := Import{Path: path}
	if spec.Name != nil {
		imp.Name = spec.Name.Name
	}
	return imp, true
}

// ImportsEnd returns the offset of what comes after the imports of src, or after
// its package clause if it has none.
func ImportsEnd(src []byte) (int, bool) {
	f, ok := parseImports(src)
	if !ok {
		return 0, false
	}
	end := f.ast.Name.End()
	if n := len(f.ast.Decls); n > 0 {
		end = f.ast.Decls[n-1].End()
	}
	rest := bytes.TrimLeft(src[f.file.Offset(end):], " \t\r\n;")
	return len(src) - len(rest), true
}

// EditImports returns src, a file of goty or of Go, without the imports in
// remove and with those in add, which are only added if the file does not have
// them. It reports false if it cannot do it.
func EditImports(src []byte, remove, add []Import) ([]byte, bool) {
	f, ok := parseImports(src)
	if !ok {
		return nil, false
	}
	want, ok := f.imports()
	if !ok {
		return nil, false
	}
	// An import that gets another name stays in its place.
	remove, add = slices.Clone(remove), slices.Clone(add)
	for i := 0; i < len(remove); i++ {
		old := remove[i]
		j := slices.IndexFunc(add, func(imp Import) bool { return imp.Path == old.Path })
		at := slices.Index(want, old)
		if j < 0 || at < 0 || slices.Contains(want, add[j]) {
			continue
		}
		spec := f.ast.Imports[at]
		src = splice(src, f.file.Offset(spec.Pos()), f.file.Offset(spec.Path.End()), add[j].String())
		want[at] = add[j]
		remove, add = slices.Delete(remove, i, i+1), slices.Delete(add, j, j+1)
		i--
		if f, ok = parseImports(src); !ok {
			return nil, false
		}
	}
	// What is there to remove can be the best place for what is there to add.
	for _, imp := range add {
		if slices.Contains(want, imp) {
			continue
		}
		src = f.add(imp)
		want = append(want, imp)
		if f, ok = parseImports(src); !ok {
			return nil, false
		}
	}
	for _, imp := range remove {
		i := slices.Index(want, imp)
		if i < 0 {
			continue
		}
		src = f.remove(imp)
		want = slices.Delete(want, i, i+1)
		if f, ok = parseImports(src); !ok {
			return nil, false
		}
	}

	// The layout can be one that nobody expects, like a comment that goes on in
	// the next line.
	got, ok := f.imports()
	slices.SortFunc(got, compareImports)
	slices.SortFunc(want, compareImports)
	return src, ok && slices.Equal(got, want)
}

func splice(src []byte, start, end int, text string) []byte {
	return slices.Concat(src[:start], []byte(text), src[end:])
}

// newline returns the line ending of the file.
func (f *importFile) newline() string {
	if i := bytes.IndexByte(f.src, '\n'); i > 0 && f.src[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// lineStart returns where the line of off starts, and whether there is only
// white space before off in it.
func (f *importFile) lineStart(off int) (int, bool) {
	start := bytes.LastIndexByte(f.src[:off], '\n') + 1
	return start, len(bytes.TrimSpace(f.src[start:off])) == 0
}

// lineEnd returns where the line of off ends, without the line ending, and
// whether there is nothing but a comment after off in it.
func (f *importFile) lineEnd(off int) (int, bool) {
	line, _, _ := bytes.Cut(f.src[off:], []byte("\n"))
	line = bytes.TrimRight(line, " \t\r")
	rest := bytes.TrimLeft(line, " \t")
	alone := len(rest) == 0 || bytes.HasPrefix(rest, []byte("//")) ||
		bytes.HasPrefix(rest, []byte("/*")) && bytes.Index(rest, []byte("*/")) == len(rest)-2
	return off + len(line), alone
}

// nextLine returns where the line after the one that ends at off starts.
func (f *importFile) nextLine(off int) int {
	if i := bytes.IndexByte(f.src[off:], '\n'); i >= 0 {
		return off + i + 1
	}
	return len(f.src)
}

// isBlank reports whether the line that starts at off is blank.
func (f *importFile) isBlank(off int) bool {
	line, _, _ := bytes.Cut(f.src[off:], []byte("\n"))
	return len(bytes.TrimSpace(line)) == 0
}

// compareImports compares two imports as gofmt sorts them.
func compareImports(a, b Import) int {
	return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Name, b.Name))
}

// A specLines is an import with the lines that it takes, which have nothing
// else but its comments.
type specLines struct {
	Import
	spec       *ast.ImportSpec
	decl       *ast.GenDecl
	start, end int // end does not have the line ending
	alone      bool
}

// lines returns the import declarations that are not of cgo, with their imports.
func (f *importFile) lines() (decls []*ast.GenDecl, specs []specLines) {
	for _, d := range f.ast.Decls {
		d := d.(*ast.GenDecl)
		isC := func(s ast.Spec) bool { imp, _ := ImportOf(s); return imp.Path == "C" }
		if slices.ContainsFunc(d.Specs, isC) {
			continue
		}
		decls = append(decls, d)
		for _, s := range d.Specs {
			l := specLines{spec: s.(*ast.ImportSpec), decl: d}
			l.Import, _ = ImportOf(s)
			pos, end := s.Pos(), l.spec.Path.End()
			if l.spec.Doc != nil {
				pos = l.spec.Doc.Pos()
			}
			if !d.Lparen.IsValid() {
				pos, end = d.Pos(), d.End()
			}
			var first, last bool
			l.start, first = f.lineStart(f.file.Offset(pos))
			l.end, last = f.lineEnd(f.file.Offset(end))
			l.alone = first && last
			specs = append(specs, l)
		}
	}
	return decls, specs
}

// isThirdParty reports whether the first element of an import path is a host, as
// goimports does to group the imports.
func isThirdParty(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return strings.Contains(first, ".")
}

// commonElements returns how many elements two paths have in common at the
// beginning, before their last ones.
func commonElements(a, b string) int {
	n := 0
	for i := 0; i < len(a) && i < len(b) && a[i] == b[i]; i++ {
		if a[i] == '/' {
			n++
		}
	}
	return n
}

// add returns the source with one import more.
func (f *importFile) add(imp Import) []byte {
	nl := f.newline()
	decls, specs := f.lines()
	if len(specs) == 0 {
		if len(decls) > 0 { // import ()
			open, end := f.file.Offset(decls[0].Lparen)+1, f.file.Offset(decls[0].Rparen)
			return splice(f.src, open, end, strings.TrimRight(string(f.src[open:end]), " \t\r\n")+nl+"\t"+imp.String()+nl)
		}
		return f.addDecl("import " + imp.String())
	}

	// Put it next to the one that has more in common with it, if possible among
	// those of its kind.
	best := -1
	score := func(i int) int {
		n := commonElements(specs[i].Path, imp.Path)
		if isThirdParty(specs[i].Path) == isThirdParty(imp.Path) {
			n += 1 << 16
		}
		return n
	}
	for i := range specs {
		if best < 0 || score(i) > score(best) {
			best = i
		}
	}
	at := specs[best]
	sameKind := score(best) >= 1<<16
	group := at.decl.Lparen.IsValid()
	if !at.alone || group && !f.ownLines(at.decl) {
		text := "; import "
		end := at.decl.End()
		if group {
			text, end = "; ", at.spec.Path.End()
		}
		off := f.file.Offset(end)
		return splice(f.src, off, off, text+imp.String())
	}

	if !group && len(decls) == 1 { // it becomes a group
		spec := f.file.Offset(at.spec.Pos())
		old, text := string(f.src[spec:at.end]), imp.String()
		sep := nl + "\t"
		if !sameKind {
			sep = nl + sep
		}
		if isThirdParty(imp.Path) && !sameKind || sameKind && compareImports(imp, at.Import) > 0 {
			text = old + sep + text
		} else {
			text = text + sep + old
		}
		return splice(f.src, spec, at.end, "("+nl+"\t"+text+nl+")")
	}

	indent, keyword := "\t", ""
	if !group {
		indent, keyword = "", "import "
	}
	line := indent + keyword + imp.String()
	// The section has the imports in the lines around it.
	first, last := best, best
	for first > 0 && specs[first-1].alone && f.nextLine(specs[first-1].end) == specs[first].start {
		first--
	}
	for last+1 < len(specs) && specs[last+1].alone && f.nextLine(specs[last].end) == specs[last+1].start {
		last++
	}
	before := func(l specLines, sep string) []byte { return splice(f.src, l.start, l.start, line+nl+sep) }
	after := func(l specLines, sep string) []byte { return splice(f.src, l.end, l.end, nl+sep+line) }
	if !sameKind {
		if isThirdParty(imp.Path) {
			return after(specs[last], nl)
		}
		return before(specs[first], nl)
	}
	for _, l := range specs[first : last+1] {
		if compareImports(l.Import, imp) > 0 {
			return before(l, "")
		}
	}
	return after(specs[last], "")
}

// ownLines reports whether the parentheses of d are not in the lines of its
// imports.
func (f *importFile) ownLines(d *ast.GenDecl) bool {
	first, last := f.file.Offset(d.Specs[0].Pos()), f.file.Offset(d.Specs[len(d.Specs)-1].End())
	return bytes.Contains(f.src[f.file.Offset(d.Lparen):first], []byte("\n")) &&
		bytes.Contains(f.src[last:f.file.Offset(d.Rparen)], []byte("\n"))
}

// addDecl returns the source with the first import declaration, but for that of
// cgo.
func (f *importFile) addDecl(text string) []byte {
	nl := f.newline()
	end := f.ast.Name.End()
	if n := len(f.ast.Decls); n > 0 {
		end = f.ast.Decls[n-1].End()
	}
	off := f.file.Offset(end)
	if i := len(f.src[off:]) - len(bytes.TrimLeft(f.src[off:], " \t")); off+i < len(f.src) && f.src[off+i] == ';' {
		off += i + 1
	}
	end2, alone := f.lineEnd(off)
	if !alone { // there are declarations in the same line
		return splice(f.src, off, off, nl+nl+text+nl+nl)
	}
	text = nl + nl + text
	if next := f.nextLine(end2); next == len(f.src) && end2 == len(f.src) {
		text += nl
	} else if next < len(f.src) && !f.isBlank(next) {
		text += nl
	}
	return splice(f.src, end2, end2, text)
}

// remove returns the source without an import that it has.
func (f *importFile) remove(imp Import) []byte {
	_, specs := f.lines()
	i := slices.IndexFunc(specs, func(l specLines) bool { return l.Import == imp })
	if i < 0 { // "C"
		return f.src
	}
	l := specs[i]
	if len(l.decl.Specs) == 1 { // with its declaration
		d := l.decl
		pos := d.Pos()
		if d.Doc != nil {
			pos = d.Doc.Pos()
		}
		start, first := f.lineStart(f.file.Offset(pos))
		end, last := f.lineEnd(f.file.Offset(d.End()))
		if !first || !last {
			start, end = f.file.Offset(d.Pos()), f.file.Offset(d.End())
			if rest := bytes.TrimLeft(f.src[end:], " \t"); len(rest) > 0 && rest[0] == ';' {
				end = len(f.src) - len(rest) + 1
			}
			return splice(f.src, start, end, "")
		}
		end = f.nextLine(end)
		for end < len(f.src) && f.isBlank(end) && f.blankBefore(start) {
			end = f.nextLine(end)
		}
		if end == len(f.src) { // nor a blank line at the end of the file
			for start > 0 && f.blankBefore(start) {
				start, _ = f.lineStart(start - 1)
			}
		}
		return splice(f.src, start, end, "")
	}
	if !l.alone || !f.ownLines(l.decl) {
		j := slices.Index(l.decl.Specs, ast.Spec(l.spec))
		if j+1 < len(l.decl.Specs) {
			return splice(f.src, f.file.Offset(l.spec.Pos()), f.file.Offset(l.decl.Specs[j+1].Pos()), "")
		}
		return splice(f.src, f.file.Offset(l.decl.Specs[j-1].End()), f.file.Offset(l.spec.Path.End()), "")
	}
	start, end := l.start, f.nextLine(l.end)
	next := bytes.TrimLeft(f.src[end:], " \t")
	switch {
	case f.isBlank(end) && f.blankBefore(start):
		end = f.nextLine(end)
	case len(next) > 0 && next[0] == ')' && f.blankBefore(start) && start > 0:
		start, _ = f.lineStart(start - 1)
	}
	return splice(f.src, start, end, "")
}

// blankBefore reports whether the line before the one that starts at off is
// blank, or opens a group.
func (f *importFile) blankBefore(off int) bool {
	if off == 0 {
		return true
	}
	start, _ := f.lineStart(off - 1)
	line := bytes.TrimSpace(f.src[start:off])
	return len(line) == 0 || line[len(line)-1] == '('
}
