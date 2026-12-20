package lsp

import (
	"bytes"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The code action that adds to a composite literal the required fields that it does not
// have. The one of gopls adds them all, also those with default values.

// literalAt returns the innermost composite literal that has the position at, or nil.
func literalAt(file *ast.File, at token.Pos) (lit *ast.CompositeLit) {
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil || n.Pos() > at || n.End() < at {
			return false
		}
		if l, ok := n.(*ast.CompositeLit); ok {
			lit = l
		}
		return true
	})
	return lit
}

// missingFields returns the edits that add to lit the required fields that it does not
// have, with their zero values, and to the file the imports for them. It returns nil if
// there are none, or if the file cannot have the value of one.
func missingFields(lit *ast.CompositeLit, src *transpile.Source, info *transpile.Types) []offsetEdit {
	missing := info.Info.Required[lit]
	if missing == nil || !lit.Rbrace.IsValid() {
		return nil
	}
	open, end := src.File.Offset(lit.Lbrace)+1, src.File.Offset(lit.Rbrace)
	last := open // the end of the last field
	if n := len(lit.Elts); n > 0 {
		last = src.File.Offset(lit.Elts[n-1].End())
	}
	z := &zeroValues{file: src.AST, pkg: info.Pkg}
	var fields []string
	for _, f := range missing {
		fields = append(fields, f.Name()+": "+z.text(f.Type()))
	}
	if z.failed {
		return nil
	}
	var edits []offsetEdit
	if z.imports != nil {
		text, ok := transpile.EditImports(src.Src, nil, z.imports)
		if !ok {
			return nil
		}
		edits = append(edits, diffSpan(src.Src, text))
	}

	rest := src.Src[last:end]
	comma := transpile.HasComma(string(rest))
	if !bytes.ContainsRune(src.Src[open:end], '\n') { // in a line
		text := strings.Join(fields, ", ")
		at := end - (len(rest) - len(bytes.TrimRight(rest, " \t")))
		switch {
		case comma, len(lit.Elts) == 0 && at > open:
			text = " " + text
		case len(lit.Elts) > 0:
			text = ", " + text
		}
		return append(edits, offsetEdit{at, at, text})
	}

	// Each one in a line, with the indentation of the first field.
	if len(lit.Elts) > 0 && !comma {
		edits = append(edits, offsetEdit{last, last, ","})
	}
	lineStart := bytes.LastIndexByte(src.Src[:end], '\n') + 1
	before := src.Src[lineStart:end]
	line := src.Src[bytes.LastIndexByte(src.Src[:open], '\n')+1:]
	indent := string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))]) + "\t"
	if len(bytes.TrimSpace(before)) > 0 { // the brace is after the last field
		return append(edits, offsetEdit{end, end, "\n" + indent + strings.Join(fields, ",\n"+indent) + ",\n" + indent[:len(indent)-1]})
	}
	return append(edits, offsetEdit{lineStart, lineStart, indent + strings.Join(fields, ",\n"+indent) + ",\n"})
}

// zeroValues writes the zero values of types in a file.
type zeroValues struct {
	file    *ast.File
	pkg     *types.Package     // the one of file
	imports []transpile.Import // those that the file does not have, and needs
	failed  bool               // whether the file cannot have one of the values
}

// text returns the code for the zero value of t. That of a struct has its required
// fields.
func (z *zeroValues) text(t types.Type) string {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return "*new(" + z.typeText(t) + ")"
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsString != 0:
			return `""`
		case u.Info()&types.IsBoolean != 0:
			return "false"
		case u.Info()&types.IsNumeric != 0:
			return "0"
		}
	case *types.Array:
		return z.typeText(t) + "{}"
	case *types.Struct:
		return z.typeText(t) + "{" + strings.Join(z.fields(u), ", ") + "}"
	}
	return "nil"
}

// fields returns the fields that a literal of s needs.
func (z *zeroValues) fields(s *types.Struct) (list []string) {
	for f := range s.Fields() {
		embedded, _ := f.Type().Underlying().(*types.Struct)
		if !f.IsRequired() && (!f.Embedded() || embedded == nil || z.fields(embedded) == nil) {
			continue
		}
		z.failed = z.failed || !f.Exported() && f.Pkg() != z.pkg
		list = append(list, f.Name()+": "+z.text(f.Type()))
	}
	return list
}

// typeText returns the code for t.
func (z *zeroValues) typeText(t types.Type) string {
	elem := types.Unalias(t)
	for a, ok := elem.(*types.Array); ok; a, ok = elem.(*types.Array) {
		elem = types.Unalias(a.Elem())
	}
	if named, ok := elem.(*types.Named); ok && !named.Obj().Exported() && named.Obj().Pkg() != z.pkg {
		z.failed = true
	}
	return types.TypeString(t, func(p *types.Package) string {
		if p == z.pkg {
			return ""
		}
		for _, spec := range z.file.Imports {
			if path, err := strconv.Unquote(spec.Path.Value); err != nil || path != p.Path() {
				continue
			}
			switch {
			case spec.Name == nil:
				return p.Name()
			case spec.Name.Name == ".":
				return ""
			case spec.Name.Name != "_":
				return spec.Name.Name
			}
		}
		imp := transpile.Import{Path: p.Path()}
		if packageName(p.Path()) != p.Name() {
			imp.Name = p.Name()
		}
		if !slices.Contains(z.imports, imp) {
			z.imports = append(z.imports, imp)
		}
		return p.Name()
	})
}
