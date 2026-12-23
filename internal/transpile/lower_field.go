package transpile

import (
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Required fields and default values of fields: Go has neither, so the composite
// literals without some fields get them, and the type checker looks for the required
// ones.
//
//	type Server struct { Host string @[required]; Port int = 80 }; Server{Host: "a"}
//
//	type Server struct { Host string; Port int }; Server{Host: "a", Port: 80}

// inspectField looks for what Go does not have in f, a field of the struct type before
// it in stack, whose last node is f.
func (l *lowerer) inspectField(stack []ast.Node, f *ast.Field) {
	if f.Optional.IsValid() {
		l.needTypes()
		l.defaults.edits = append(l.defaults.edits, l.optionalEdit(f))
		end := f.Type.End()
		closing := func() code { return l.optionalEnd(f) }
		var lost string
		if f.Default != nil { // an error
			end = f.Default.Value.End()
		}
		if f.Tag != nil {
			end = f.Tag.End()
		}
		if f.Attrs != nil {
			end = f.Attrs.End()
			lost = l.lostComments(f.Attrs.Pos(), end)
		}
		if end == f.Type.End() {
			l.defaults.ends = append(l.defaults.ends, listEnd{end, closing})
			return
		}
		l.defaults.edits = append(l.defaults.edits, edit{span: span{f.Type.End(), end}, code: func() code {
			return append(closing(), gen(lost, l.offset(end))...)
		}})
		return
	}
	if f.Default == nil && f.Attrs == nil {
		return
	}
	l.needTypes()
	end := f.Type.End()
	if f.Default != nil {
		l.defaults.edits = append(l.defaults.edits, l.removed(end, f.Default.Value.End()))
		end = f.Default.Value.End()
	}
	if f.Tag != nil {
		end = f.Tag.End()
	}
	if f.Attrs != nil {
		l.defaults.edits = append(l.defaults.edits, l.removed(end, f.Attrs.End()))
	}
	if f.Default == nil || !l.canHaveNames(f.Default.Value) {
		return
	}
	if s := stack[len(stack)-3]; l.lacks(s.End()-1, '}') { // in an Editor translation, the struct goes on
		return
	}

	// In a function, the names can be of the block around.
	for i := len(stack) - 1; i > 0; i-- {
		if s, ok := stack[i].(ast.Stmt); ok && inList(stack[i-1], s) {
			if l.defaults.local == nil {
				l.defaults.local = make(map[ast.Stmt][]*ast.Field)
			}
			for {
				labeled, ok := s.(*ast.LabeledStmt)
				if !ok || isLoop(labeled.Stmt) {
					break
				}
				// What is before the label may be unreachable.
				l.changes[labeled] = true
				s = labeled.Stmt
			}
			l.defaults.local[s] = append(l.defaults.local[s], f)
			for _, n := range stack[:i] {
				l.changes[n] = true // so that the code for s is the one of stmts
			}
			return
		}
	}
	l.useDefault(stack[1].(ast.Decl), f)
}

// inList reports whether s is one of the statements that around has in a list.
func inList(around ast.Node, s ast.Stmt) bool {
	switch around := around.(type) {
	case *ast.BlockStmt:
		switch s.(type) {
		case *ast.CaseClause, *ast.CommClause:
			return false
		}
		return true
	case *ast.CaseClause:
		return slices.Contains(around.Body, s)
	case *ast.CommClause:
		return slices.Contains(around.Body, s)
	}
	return false
}

// keepLocals writes, before the statement s, a use of the default values of the fields
// in it: see keepDefaults.
func (l *lowerer) keepLocals(s ast.Stmt) {
	for _, f := range l.defaults.local[s] {
		if l.keeps(f.Default.Value) {
			l.keepDefault(f, s.Pos(), false)
			l.gen("; ", s.Pos())
		}
	}
}

// inspectLiteral looks for fields that lit does not have. In an Editor translation
// they are still missing, so that gopls offers them.
func (l *lowerer) inspectLiteral(lit *ast.CompositeLit) {
	if l.types == nil || l.mode == Editor {
		return
	}
	if values := l.types.Info.Fields[lit]; values != nil {
		l.nameDefaults(values)
		l.defaults.ends = append(l.defaults.ends, listEnd{lit.Rbrace, func() code { return l.defaultFields(lit, values) }})
	}
}

// defaultFields returns the code for values, the fields that lit does not have, which
// goes before its closing brace.
func (l *lowerer) defaultFields(lit *ast.CompositeLit, values []*types.DefaultValue) code {
	var fields strings.Builder
	sep, end := ", ", ""
	if l.mode == Build {
		end = "," // as in defaultArgs
	}
	last := lit.Lbrace + 1
	if n := len(lit.Elts); n > 0 {
		last = lit.Elts[n-1].End()
		if !l.hasComma(last, lit.Rbrace) {
			fields.WriteString(", ")
		}
	}
	if l.mode == Plain && strings.Contains(string(l.Src[l.offset(last):l.offset(lit.Rbrace)]), "\n") {
		sep, end = ",\n", ",\n" // the fields have their own lines
	}
	for i, d := range values {
		if i > 0 {
			fields.WriteString(sep)
		}
		fields.WriteString(d.Param.Name() + ": " + l.defaultValue(d, lit.Rbrace))
	}
	return gen(fields.String()+end, l.offset(lit.Rbrace))
}

// isField reports whether the last node of stack is a field of a struct type.
func isField(stack []ast.Node) bool {
	if len(stack) < 3 {
		return false
	}
	_, ok := stack[len(stack)-3].(*ast.StructType)
	return ok
}
