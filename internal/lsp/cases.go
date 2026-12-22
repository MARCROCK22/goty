package lsp

import (
	"bytes"
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The code action that adds to a match expression arms for the values that have
// none.

// matchHeader returns the innermost match expression whose header, up to its
// brace, has the position at, and whether it is a statement. It returns nil if
// there is none.
func matchHeader(file *ast.File, at token.Pos) (e *ast.MatchExpr, stmt bool) {
	stmts := make(map[ast.Expr]bool) // match expressions that are statements
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ExprStmt:
			stmts[n.X] = true
		case *ast.MatchExpr:
			if n.Match <= at && at <= n.Lbrace {
				e, stmt = n, stmts[n]
			}
			for _, a := range n.Arms {
				if stmts[n] && a.X != nil {
					stmts[a.X] = true
				}
			}
		}
		return true
	})
	return e, stmt
}

// missingCases returns the edits that add arms to e for the values that have
// none, and to the file the imports for them, or nil if it has them all.
func missingCases(e *ast.MatchExpr, stmt bool, src *transpile.Source, info *transpile.Types) []offsetEdit {
	if info.Info.Missing[e] == nil || !e.Rbrace.IsValid() {
		return nil
	}
	names := &packageNames{file: src.AST, info: info, at: e.Match}
	var missing []string
	for _, p := range info.Info.Missing[e] {
		missing = append(missing, p.Text(names.typeName))
	}
	edits, ok := names.edits(src)
	if !ok || names.hidden {
		return nil
	}
	body := `panic("unimplemented")`
	if stmt {
		body = "{}"
	}
	open, end := src.File.Offset(e.Lbrace), src.File.Offset(e.Rbrace)
	last := open + 1 // the end of the last arm
	if n := len(e.Arms); n > 0 {
		last = src.File.Offset(e.Arms[n-1].End())
	}

	var text strings.Builder
	if len(e.Arms) > 0 && !bytes.ContainsRune(src.Src[open:end], '\n') { // in a line
		separator := ", "
		if rest := bytes.TrimSpace(src.Src[last:end]); len(rest) > 0 {
			separator = " " // it is there
		}
		for _, p := range missing {
			text.WriteString(separator + p + " => " + body)
			separator = ", "
		}
		at := open + 1 + len(bytes.TrimRight(src.Src[open+1:end], " \t"))
		return append(edits, offsetEdit{at, at, text.String()})
	}

	lineStart := bytes.LastIndexByte(src.Src[:end], '\n') + 1
	before := src.Src[lineStart:end]
	ownLine := len(bytes.TrimLeft(before, " \t")) == 0
	// The indentation of the brace at the end is that of the line with the
	// first one.
	first := src.Src[bytes.LastIndexByte(src.Src[:open], '\n')+1:]
	indent := string(first[:len(first)-len(bytes.TrimLeft(first, " \t"))])
	at, to := lineStart, lineStart
	if ownLine {
		indent = string(before)
	} else {
		at, to = lineStart+len(bytes.TrimRight(before, " \t")), end
		text.WriteString("\n")
	}
	for _, p := range missing {
		text.WriteString(indent + "\t" + p + " => " + body + ",\n")
	}
	if !ownLine {
		text.WriteString(indent)
	}
	return append(edits, offsetEdit{at, to, text.String()})
}

// needsEnum reports whether diag is the error of a variant without its enum, or whose enum
// has no package.
func needsEnum(diag diagnostic) bool {
	return strings.Contains(diag.Message, " needs its enum: ") || strings.Contains(diag.Message, " needs its package: ")
}

// writeEnums returns the edits that write the enum before each variant of src that is
// alone in a pattern, or the package before the enum, and the imports for them.
func writeEnums(src *transpile.Source, info *transpile.Types) (edits []offsetEdit) {
	names := &packageNames{file: src.AST, info: info}
	ast.Inspect(src.AST, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		p := info.Info.Patterns[e]
		if call, ok := e.(*ast.CallExpr); ok {
			e = call.Fun
		}
		if p == nil || p.Variant == nil {
			return true
		}
		enum := p.Variant.Enum().Obj()
		if enum.Pkg() != info.Pkg && !enum.Exported() {
			return true
		}
		before, pos := "", e.Pos()
		names.at, names.hidden = pos, false
		switch e := e.(type) {
		case *ast.Ident: // Circle
			before = names.enum(p.Variant.Enum()) + "."
		case *ast.SelectorExpr:
			id, ok := e.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch obj := info.Info.Uses[id].(type) {
			case nil: // Shape.Circle
				if before = names.name(enum.Pkg()); before != "" {
					before += "."
				}
			case *types.PkgName: // shapes.Circle
				if obj.Imported() != enum.Pkg() {
					return true
				}
				before, pos = enum.Name()+".", e.Sel.Pos()
			}
		}
		if before == "" || names.hidden {
			return true
		}
		at := src.File.Offset(pos)
		edits = append(edits, offsetEdit{at, at, before})
		return true
	})
	imports, ok := names.edits(src)
	if !ok {
		return nil
	}
	return append(imports, edits...)
}
