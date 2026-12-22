package transpile

import (
	"go/ast"
	"go/parser"
	"go/token"
)

// endsBlock reports whether code, the statements of the body of a function in Go, end with a
// terminating statement: go vet would not like another one after it, and without it the
// function needs a return statement.
func endsBlock(code string) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\nfunc _() {\n"+code+"\n}", parser.SkipObjectResolution)
	if err != nil {
		return false // go says what is wrong
	}
	return endsList(file.Decls[0].(*ast.FuncDecl).Body.List)
}

// endsList reports whether list ends with a terminating statement, as the specification of Go
// says.
func endsList(list []ast.Stmt) bool {
	for len(list) > 0 {
		if _, ok := list[len(list)-1].(*ast.EmptyStmt); !ok {
			return ends(list[len(list)-1], "")
		}
		list = list[:len(list)-1]
	}
	return false
}

func ends(s ast.Stmt, label string) bool {
	switch s := s.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return s.Tok == token.GOTO || s.Tok == token.FALLTHROUGH
	case *ast.ExprStmt:
		call, ok := ast.Unparen(s.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "panic"
	case *ast.BlockStmt:
		return endsList(s.List)
	case *ast.IfStmt:
		return s.Else != nil && endsList(s.Body.List) && ends(s.Else, "")
	case *ast.ForStmt:
		return s.Cond == nil && !breaks(s.Body, label, true)
	case *ast.LabeledStmt:
		return ends(s.Stmt, s.Label.Name)
	case *ast.SwitchStmt:
		return endsClauses(s.Body, label)
	case *ast.TypeSwitchStmt:
		return endsClauses(s.Body, label)
	case *ast.SelectStmt:
		for _, c := range s.Body.List {
			if c := c.(*ast.CommClause); !endsList(c.Body) || breaks(&ast.BlockStmt{List: c.Body}, label, true) {
				return false
			}
		}
		return true
	}
	return false
}

func endsClauses(body *ast.BlockStmt, label string) bool {
	hasDefault := false
	for _, c := range body.List {
		c := c.(*ast.CaseClause)
		hasDefault = hasDefault || c.List == nil
		if !endsList(c.Body) || breaks(&ast.BlockStmt{List: c.Body}, label, true) {
			return false
		}
	}
	return hasDefault
}

// breaks reports whether a break statement in s leaves the statement around it, which has the
// given label. inside tells whether one without a label does.
func breaks(s ast.Node, label string, inside bool) bool {
	found := false
	ast.Inspect(s, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BranchStmt:
			if n.Tok == token.BREAK && (n.Label == nil && inside || n.Label != nil && n.Label.Name == label) {
				found = true
			}
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if n != s && inside {
				found = found || breaks(n, label, false)
				return false
			}
		}
		return !found
	})
	return found
}
