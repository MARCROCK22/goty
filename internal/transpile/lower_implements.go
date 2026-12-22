package transpile

import (
	"bytes"
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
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
	commas  []token.Pos    // after each one, but for the last one if it has none
	from    token.Pos      // where the comments about them begin, and where they end
	to      token.Pos
	// places are where somebody can write one more, for an Editor translation: from the colon or
	// the comma before to the comma or the bracket after. missing tells that the type itself is
	// not there yet.
	places  []span
	missing bool
}

// inspectAttributes looks for attributes in n, a declaration or a type in a group, the last of
// stack.
func (l *lowerer) inspectAttributes(stack []ast.Node, n ast.Node) {
	var attrs *ast.Attributes
	var next token.Pos // what comes after them
	impl := implementing{}
	named := func(s *ast.TypeSpec) {
		impl.name, impl.tparams, impl.pos = s.Name, s.TypeParams, s.Type.Pos()
		impl.missing = s.Name.Pos() == s.Type.Pos()
	}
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
	text := l.Src[l.offset(impl.to):l.offset(next)]
	end := next - token.Pos(len(bytes.TrimLeft(text, " \t\r\n")))
	if _, isEnum := n.(*ast.EnumDecl); !isEnum { // enumDecl does not write them
		l.defaults.edits = append(l.defaults.edits, edit{span: span{attrs.Pos(), end}})
	}
	if l.mode == Plain && l.isAfterComment(attrs.Pos()) {
		l.joinComments(end, next) // they go on with the documentation
	}
	a := attrs.Get("implements")
	if a == nil || len(a.Types) == 0 {
		return // there is an error, or it is an enum
	}
	impl.types, impl.commas = a.Types, a.Commas
	if l.mode == Editor {
		impl.types = nil
		for i := range max(len(a.Types), len(a.Commas)+1) {
			if i < len(a.Types) {
				e := a.Types[i]
				if _, bad := e.(*ast.BadExpr); !bad || e.Pos() < e.End() {
					impl.types = append(impl.types, e)
					continue
				}
			}
			place := span{from: a.Colon + 1}
			if i > 0 {
				place.from = a.Commas[i-1] + 1
			}
			switch {
			case i < len(a.Commas):
				place.to = a.Commas[i]
			case attrs.Rbrack.IsValid():
				place.to = attrs.Rbrack
			default:
				place.to = l.lineEnd(place.from, next)
			}
			impl.places = append(impl.places, place)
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

// isAfterComment reports whether the line before the one of pos ends a comment. The tree does not
// have the comments.
func (l *lowerer) isAfterComment(pos token.Pos) bool {
	before, ok := bytes.CutSuffix(bytes.TrimRight(l.Src[:l.offset(pos)], " \t"), []byte("\n"))
	line := bytes.TrimSpace(before[bytes.LastIndexByte(before, '\n')+1:])
	return ok && (bytes.HasPrefix(line, []byte("//")) || bytes.HasSuffix(line, []byte("*/")))
}

// joinComments removes the empty lines from from to to, where there are only comments.
func (l *lowerer) joinComments(from, to token.Pos) {
	text := l.Src[l.offset(from):l.offset(to)]
	for i := 0; i < len(text); i++ {
		switch {
		case bytes.HasPrefix(text[i:], []byte("//")):
			i += bytes.IndexByte(text[i:], '\n') - 1
		case bytes.HasPrefix(text[i:], []byte("/*")):
			i += 2 + bytes.Index(text[i+2:], []byte("*/")) + 1
		case text[i] == '\n':
			blank := text[i+1:]
			blank = blank[:len(blank)-len(bytes.TrimLeft(blank, " \t\r\n"))]
			if end := bytes.LastIndexByte(blank, '\n') + 1; end > 0 {
				from := from + token.Pos(i+1)
				l.defaults.edits = append(l.defaults.edits, edit{span: span{from, from + token.Pos(end)}})
				i += end
			}
		}
	}
}

// attributesEnd returns the position after attrs, which are before what is at next, and the
// comments in the rest of their line, which are about them.
func (l *lowerer) attributesEnd(attrs *ast.Attributes, next token.Pos) token.Pos {
	return l.lineEnd(attrs.End(), next)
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
		alone := impl.missing && at == impl.pos // it is not in a group, so nothing else is there
		if !alone {
			l.nextDecl(at)
		}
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
		for i, place := range impl.places {
			if i > 0 || len(impl.types) > 0 {
				l.gen("; ", at)
			}
			// For gopls, a type goes there. Nothing else can have new lines before it.
			l.gen("var _ func(", at)
			if place.from == place.to {
				l.markAt(place.from)
			}
			l.copy(place.from, place.to)
			l.gen("interface{})", at)
		}
		if impl.tparams != nil {
			if group {
				l.gen("\n", at)
			}
			l.gen(" }", at)
		}
		switch {
		case l.mode == Plain:
			l.gen("\n", at)
		case alone:
			l.gen("; ", at)
		}
	}
}

// implementation writes the type and the value of a variable for e, an interface that the type
// called name implements.
func (l *lowerer) implementation(name string, pos token.Pos, e ast.Expr) {
	if _, bad := e.(*ast.BadExpr); bad {
		l.gen("interface{}", e.Pos())
		return
	}
	end := e.End()
	if text := l.Src[l.offset(e.Pos()):l.offset(end)]; l.mode == Editor { // a name can be missing at its end
		end -= token.Pos(len(text) - len(bytes.TrimRight(text, " \t\r\n")))
	}
	l.copy(e.Pos(), end)
	by := l.types.Info.Implementations[e]
	if by == nil { // the type checker of goty reports the error, also in an editor
		l.fail(e)
		return
	}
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
// translation has after its variable: those between the commas around it, and those in the rest of
// the line of the one after it, or of the bracket, if no other interface is there.
func (l *lowerer) commentsAbout(impl *implementing, i int) string {
	from, to := impl.from, impl.to
	e := impl.types[i]
	if i > 0 {
		from = l.lineEnd(impl.commas[i-1], e.Pos())
		if from == e.Pos() { // in the same line
			from = impl.commas[i-1]
		}
	}
	if i+1 < len(impl.types) {
		next := impl.types[i+1].Pos()
		if to = l.lineEnd(impl.commas[i], next); to == next {
			to = impl.commas[i]
		}
	}
	text := l.lostComments(from, e.Pos()) + l.lostComments(e.End(), to)
	if strings.Count(text, "/*") == 1 { // it can be as it is
		for _, s := range []span{{from, e.Pos()}, {e.End(), to}} {
			src := l.Src[l.offset(s.from):l.offset(s.to)]
			if i := bytes.IndexByte(src, '/'); i >= 0 && bytes.HasPrefix(src[i:], []byte("//")) {
				line, _, _ := bytes.Cut(src[i:], []byte("\n"))
				return " " + string(bytes.TrimRight(line, " \t\r"))
			}
		}
	}
	return text
}

// skipSemicolon writes the source from from, what comes after a declaration, up to the ';' that
// ends it, if it has one, and returns the position after it.
func (l *lowerer) skipSemicolon(from token.Pos) token.Pos {
	var s scanner.Scanner
	src := l.Src[l.offset(from):]
	s.Init(token.NewFileSet().AddFile("", 1, len(src)), src, nil, 0)
	if pos, tok, lit := s.Scan(); tok == token.SEMICOLON && lit == ";" {
		at := from + pos - 1
		l.copy(from, at)
		l.gen("\n", at)
		return at + 1
	}
	return from
}
