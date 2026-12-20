package lsp

import (
	"bytes"
	"go/token"
	"slices"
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

// missingPatterns returns the code for the patterns of the arms that e needs, in a file
// whose packages have those names.
func missingPatterns(e *ast.MatchExpr, info *transpile.Types, names *packageNames) (list []string) {
	rest := false
	for _, p := range info.Info.Missing[e] {
		if slices.ContainsFunc(p.Enums(), func(enum *types.Enum) bool {
			return !enum.Obj().Exported() && enum.Obj().Pkg() != names.pkg
		}) {
			rest = true // only its package can name it
			continue
		}
		list = append(list, p.Text(names.name))
	}
	if rest {
		list = append(list, "_")
	}
	return list
}

// missingCases returns the edits that add arms to e for the values that have
// none, and to the file the imports for them, or nil if it has them all.
func missingCases(e *ast.MatchExpr, stmt bool, src *transpile.Source, info *transpile.Types) []offsetEdit {
	names := &packageNames{file: src.AST, pkg: info.Pkg}
	missing := missingPatterns(e, info, names)
	if missing == nil || !e.Rbrace.IsValid() {
		return nil
	}
	edits, ok := names.edits(src)
	if !ok {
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

// needsEnum reports whether diag is the error of a variant without its enum.
func needsEnum(diag diagnostic) bool {
	return diag.Code == "InvalidPattern" && strings.Contains(diag.Message, " needs its enum: ")
}

// writeEnums returns the edits that write the enum before each variant of src that is
// alone in a pattern, and the imports for them.
func writeEnums(src *transpile.Source, info *transpile.Types) (edits []offsetEdit) {
	names := &packageNames{file: src.AST, pkg: info.Pkg}
	ast.Inspect(src.AST, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		p := info.Info.Patterns[e]
		if call, ok := e.(*ast.CallExpr); ok {
			e = call.Fun
		}
		id, _ := e.(*ast.Ident)
		if p == nil || p.Variant == nil || id == nil {
			return true
		}
		enum := p.Variant.Enum().Obj()
		if enum.Pkg() != info.Pkg && !enum.Exported() {
			return true
		}
		before := enum.Name() + "."
		if name := names.name(enum.Pkg()); name != "" {
			before = name + "." + before
		}
		at := src.File.Offset(id.Pos())
		edits = append(edits, offsetEdit{at, at, before})
		return true
	})
	imports, ok := names.edits(src)
	if !ok {
		return nil
	}
	return append(imports, edits...)
}
