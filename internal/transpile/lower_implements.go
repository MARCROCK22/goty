package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Attributes of types: Go does not have them. The one that there is, implements, is a variable
// without a name for each interface, after the declaration of the type.
//
//	@[implements: io.Reader, fmt.Stringer]
//	type file struct{ ... }
//
//	type file struct{ ... }
//
//	var (
//		_ io.Reader    = (*file)(nil)
//		_ fmt.Stringer = (*file)(nil)
//	)
//
// If the type has type parameters, they are variables of a function that has them too.

// An implementing is a type with the attribute implements.
type implementing struct {
	name    *ast.Ident
	tparams *ast.FieldList // or nil
	pos     token.Pos      // in the scope of the type parameters
	types   []ast.Expr     // the interfaces
	from    token.Pos      // where the comments about them begin, and where they end
	to      token.Pos
	// next is where somebody can write one more: after the comma or the colon at its beginning,
	// and before the bracket at its end. It is for an Editor translation.
	next span
}

// inspectAttributes looks for attributes in n, a declaration or a type in a group, the last of
// stack.
func (l *lowerer) inspectAttributes(stack []ast.Node, n ast.Node) {
	var attrs *ast.Attributes
	var next token.Pos // what comes after them
	impl := implementing{}
	named := func(s *ast.TypeSpec) { impl.name, impl.tparams, impl.pos = s.Name, s.TypeParams, s.Type.Pos() }
	switch n := n.(type) {
	case *ast.GenDecl:
		if n.Attrs == nil {
			return
		}
		attrs, next = n.Attrs, n.TokPos
		named(n.Specs[0].(*ast.TypeSpec))
	case *ast.TypeSpec:
		if n.Attrs == nil {
			return
		}
		attrs, next = n.Attrs, n.Name.Pos()
		named(n)
	case *ast.EnumDecl:
		if n.Attrs == nil {
			return
		}
		attrs, next = n.Attrs, n.Enum
		impl.name, impl.tparams, impl.pos = n.Name, n.TypeParams, n.Lbrace
	}
	l.needTypes()
	impl.from, impl.to = attrs.Pos(), l.attributesEnd(attrs, next)
	if _, isEnum := n.(*ast.EnumDecl); !isEnum { // enumDecl does not write them
		text := l.Src[l.offset(impl.to):l.offset(next)]
		end := next - token.Pos(len(bytes.TrimLeft(text, " \t\r\n")))
		l.defaults.edits = append(l.defaults.edits, edit{span: span{attrs.Pos(), end}})
	}
	a := attrs.Get("implements")
	if a == nil || len(a.Types) == 0 {
		return // there is an error, or it is an enum
	}
	impl.types = a.Types
	if n := len(a.Types); attrs.Rbrack.IsValid() && l.mode == Editor {
		last := a.Types[n-1]
		if _, bad := last.(*ast.BadExpr); bad && last.Pos() == last.End() {
			impl.types = a.Types[:n-1]
			impl.next = span{a.Colon + 1, attrs.Rbrack}
			if n > 1 {
				impl.next.from = l.afterComma(a.Types[n-2].End(), attrs.Rbrack)
			}
		} else if from := l.afterComma(last.End(), attrs.Rbrack); from < attrs.Rbrack {
			impl.next = span{from, attrs.Rbrack}
		}
	}
	if len(attrs.List) > 1 {
		impl.from = a.Pos() // the others are not about them
	}
	if l.implementing == nil {
		l.implementing = make(map[ast.Decl][]implementing)
	}
	d := stack[1].(ast.Decl) // after the file
	l.implementing[d] = append(l.implementing[d], impl)
}

// attributesEnd returns the position after attrs, which are before what is at next, and the
// comments in the rest of their line, which are about them.
func (l *lowerer) attributesEnd(attrs *ast.Attributes, next token.Pos) token.Pos {
	return l.lineEnd(attrs.End(), next)
}

// afterComma returns the position after the first comma from from to to, or to if there is none.
func (l *lowerer) afterComma(from, to token.Pos) token.Pos {
	if i := bytes.IndexByte(l.Src[l.offset(from):l.offset(to)], ','); i >= 0 {
		return from + token.Pos(i+1)
	}
	return to
}

// lineEnd returns the end of the line of from, or to if it is before. A comment is in the line
// where it begins.
func (l *lowerer) lineEnd(from, to token.Pos) token.Pos {
	text := l.Src[l.offset(from):l.offset(to)]
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\n':
			return from + token.Pos(i)
		case bytes.HasPrefix(text[i:], []byte("//")):
			if end := bytes.IndexByte(text[i:], '\n'); end >= 0 {
				return from + token.Pos(i+end)
			}
			return to
		case bytes.HasPrefix(text[i:], []byte("/*")):
			if end := bytes.Index(text[i+2:], []byte("*/")); end >= 0 {
				i += 2 + end + 1
			}
		}
	}
	return to
}

// implementations writes the variables for the types of d that have the attribute implements,
// after it.
func (l *lowerer) implementations(d ast.Decl) {
	at := d.End()
	for _, impl := range l.implementing[d] {
		l.nextDecl(at)
		name := impl.name.Name
		if impl.tparams != nil {
			tparams, targs := l.typeParams(impl.tparams)
			l.gen("func _", at)
			l.add(tparams)
			l.gen("() { ", at)
			if l.mode == Plain {
				l.gen("\n", at)
			}
			name += targs
		}
		group := l.mode == Plain && len(impl.types) > 1
		if group {
			l.gen("var (\n", at)
		}
		for i, e := range impl.types {
			switch {
			case i > 0 && !group:
				l.gen("; ", at)
				fallthrough
			case !group:
				l.gen("var ", at)
			}
			l.gen("_ ", at)
			l.implementation(name, impl.pos, e)
			if l.mode == Plain {
				l.gen(l.commentsAbout(&impl, i)+"\n", at)
			}
		}
		if group {
			l.gen(")", at)
		}
		if impl.next.from.IsValid() {
			if len(impl.types) > 0 {
				l.gen("; ", at)
			}
			// For gopls, a type goes there. Nothing else can have new lines before it.
			l.gen("var _ func(", at)
			l.copy(impl.next.from, impl.next.to)
			l.gen("interface{})", at)
		}
		if impl.tparams != nil {
			if group {
				l.gen("\n", at)
			}
			l.gen(" }", at)
		}
	}
}

// implementation writes the type and the value of a variable for e, an interface that the type
// called name implements.
func (l *lowerer) implementation(name string, pos token.Pos, e ast.Expr) {
	if l.mode == Editor { // the type checker of goty reports the errors
		if _, bad := e.(*ast.BadExpr); bad {
			l.gen("interface{}", e.Pos())
			return
		}
		l.copy(e.Pos(), e.End())
		return
	}
	by := l.types.Info.Implementations[e]
	if by == nil {
		l.fail(e)
	}
	l.copy(e.Pos(), e.End())
	if _, ok := by.(*types.Pointer); ok {
		name = "(*" + name + ")"
	}
	l.gen(" = "+name+"("+l.builtin("nil", pos)+")", e.End())
}

// typeParams returns the code for params, the type parameters of a type, once more, and that of
// an instance of the type with them. All of them have names there.
func (l *lowerer) typeParams(params *ast.FieldList) (list code, args string) {
	var names []string
	pos := params.Opening
	for _, f := range params.List {
		for _, id := range f.Names {
			name := id.Name
			if name == "_" {
				name = l.newName()
				list = append(list, l.source(pos, id.Pos())...)
				list = append(list, gen(name, l.offset(id.Pos()))...)
				pos = id.End()
			}
			names = append(names, name)
		}
	}
	list = append(list, l.source(pos, params.End())...)
	return list.repeat(), "[" + strings.Join(names, ", ") + "]"
}

// commentsAbout returns the comments about the interface i of impl, which an exported
// translation has after its variable: those in the rest of its line, and those that are before
// it after the line of the one before.
func (l *lowerer) commentsAbout(impl *implementing, i int) string {
	from, to := impl.from, impl.to
	e := impl.types[i]
	if i > 0 {
		from = l.lineEnd(impl.types[i-1].End(), e.Pos())
	}
	if i+1 < len(impl.types) {
		to = l.lineEnd(e.End(), impl.types[i+1].Pos())
	}
	text := l.lostComments(from, e.Pos()) + l.lostComments(e.End(), to)
	if strings.Count(text, "/*") != 1 || !bytes.Contains(slices.Concat(l.Src[l.offset(from):l.offset(e.Pos())], l.Src[l.offset(e.End()):l.offset(to)]), []byte("//")) {
		return text
	}
	return " // " + strings.TrimSuffix(strings.TrimPrefix(text, " /* "), " */")
}
