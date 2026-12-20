package lsp

import (
	"bytes"
	"go/token"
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

// missingFields returns the edit that adds to lit the required fields that it does not
// have, with their zero values, or nil if there are none.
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
	var fields []string
	for _, f := range missing {
		fields = append(fields, f.Name()+": "+zeroText(f.Type(), src.AST, info.Pkg))
	}

	rest := src.Src[last:end]
	comma := bytes.HasPrefix(bytes.TrimSpace(rest), []byte(","))
	if !bytes.ContainsRune(src.Src[open:end], '\n') { // in a line
		text := strings.Join(fields, ", ")
		at := end - (len(rest) - len(bytes.TrimRight(rest, " \t")))
		switch {
		case comma:
			text = " " + text
		case len(lit.Elts) > 0:
			text = ", " + text
		}
		return []offsetEdit{{at, at, text}}
	}

	// Each one in a line, with the indentation of the first field.
	var edits []offsetEdit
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

// zeroText returns the code for the zero value of t in file, which is in pkg.
func zeroText(t types.Type, file *ast.File, pkg *types.Package) string {
	text := types.TypeString(t, func(p *types.Package) string {
		if p == pkg {
			return ""
		}
		for _, spec := range file.Imports {
			if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == p.Path() && spec.Name != nil {
				return spec.Name.Name
			}
		}
		return p.Name()
	})
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return "*new(" + text + ")"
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
	case *types.Struct, *types.Array:
		return text + "{}"
	}
	return "nil"
}
