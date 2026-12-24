package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Enums. Without data, an enum becomes an integer type with constants:
//
//	enum Level { Debug, Info }
//
//	type Level int
//
//	const (
//		LevelDebug Level = iota
//		LevelInfo
//	)
//
// With data, an interface that only its variants, which are structs, implement:
//
//	enum Shape { Circle(r float64), Empty }
//
//	type Shape interface{ isShape() }
//
//	type (
//		ShapeCircle struct{ R float64 }
//		ShapeEmpty  struct{}
//	)
//
// The methods of Shape are functions, which the methods of its variants call,
// since in Go an interface cannot have methods with a body.

// Declarations.

// enumDecl writes the code for the declaration of an enum.
func (l *lowerer) enumDecl(d *ast.EnumDecl) {
	enum := l.enumOf(d)
	if enum == nil {
		l.fail(d)
	}
	if d.Attrs != nil { // without them, the comments around are the documentation
		from := l.attributesEnd(d.Attrs, d.Enum)
		between := l.Src[l.offset(from):l.offset(d.Enum)]
		if comments := bytes.TrimSpace(between); len(comments) > 0 {
			l.copy(from+token.Pos(bytes.Index(between, comments)), d.Enum)
		}
	}
	l.gen("type ", d.Enum)
	l.copy(d.Name.Pos(), d.Name.End())
	if d.HasData() {
		l.dataEnum(d, enum)
	} else {
		l.plainEnum(d, enum)
	}
}

// variants writes the variants of an enum, each with write, and what is between
// them.
func (l *lowerer) variants(d *ast.EnumDecl, write func(int, *ast.Variant)) {
	pos := d.Lbrace + 1
	for i, v := range d.Variants {
		l.between(pos, v.Pos())
		write(i, v)
		pos = v.End()
	}
	end := d.Rbrace
	if !end.IsValid() {
		end = pos
	}
	l.between(pos, end)
}

// variantName writes the name in Go of v, a variant of d.
func (l *lowerer) variantName(d *ast.EnumDecl, enum *types.Enum, v *ast.Variant) {
	name := l.nameOf(d, enum, v)
	l.add(l.longer(d.Name.Name, v.Name, name[len(d.Name.Name+v.Name.Name):], v.Name))
	if l.variantNames == nil {
		l.variantNames = make(map[string]string)
	}
	l.variantNames[name] = d.Name.Name + "." + v.Name.Name
}

// nameOf returns the name in Go of v, a variant of d. The checker chooses it: it has something
// after the names of both if the package has something else called so.
func (l *lowerer) nameOf(d *ast.EnumDecl, enum *types.Enum, v *ast.Variant) string {
	if enum != nil {
		if known := enum.Variant(v.Name.Name); known != nil && known.Obj().Name() != "" {
			return known.Obj().Name()
		}
	}
	return d.Name.Name + v.Name.Name
}

// longer returns the code for a name that is longer than id, which is in e, the
// source of it: it has prefix before, and suffix after.
func (l *lowerer) longer(prefix string, id *ast.Ident, suffix string, e ast.Expr) code {
	if l.mode == Build { // nothing can go in the middle of the name
		return l.ref(prefix+id.Name+suffix, e)
	}
	return slices.Concat(gen(prefix, l.offset(id.Pos())), l.source(id.Pos(), id.End()), ending(suffix, l.offset(id.End())))
}

// between writes what is between two items of a list in braces: comments, white
// space and what separates them, which becomes a semicolon.
func (l *lowerer) between(from, to token.Pos) {
	if from >= to {
		return
	}
	text := l.Src[l.offset(from):l.offset(to)]
	for i := 0; i < len(text); {
		end := i + 1
		switch c := text[i]; {
		case isSpace(c):
			for end < len(text) && isSpace(text[end]) {
				end++
			}
		case c == '/' && end < len(text) && text[end] == '/':
			for end < len(text) && text[end] != '\n' {
				end++
			}
		case c == '/' && end < len(text) && text[end] == '*':
			if n := bytes.Index(text[i+2:], []byte("*/")); n >= 0 {
				end = i + 2 + n + 2
			}
		case c == ',' || c == ';':
			l.gen(";", from+token.Pos(i))
			i++
			continue
		default: // it is there because of an error
			i++
			continue
		}
		l.copy(from+token.Pos(i), from+token.Pos(end))
		i = end
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// nextDecl writes what separates two declarations that take the place of one.
func (l *lowerer) nextDecl(pos token.Pos) {
	if l.mode == Plain {
		l.gen("\n\n", pos)
	} else {
		l.gen("; ", pos)
	}
}

// plainEnum writes the code for an enum without data, after its name.
func (l *lowerer) plainEnum(d *ast.EnumDecl, enum *types.Enum) {
	name := d.Name.Name
	l.gen(" ", d.Name.End())
	if d.Type != nil {
		l.copy(d.Type.Pos(), d.Type.End())
	} else {
		l.gen(l.predeclared("int", d.Name), d.Name.End())
	}
	if d.Attrs != nil && l.mode == Plain {
		if a := d.Attrs.Get("implements"); a != nil { // it has the other ones
			if len(d.Attrs.List) > 1 {
				l.gen(l.lostComments(d.Attrs.Pos(), a.Pos()), d.Name.End())
			}
		} else {
			l.gen(l.lostComments(d.Attrs.Pos(), d.Attrs.End())+" ", d.Name.End())
			l.copy(d.Attrs.End(), l.attributesEnd(d.Attrs, d.Enum))
		}
		l.gen("\n", d.Name.End())
	}
	if len(d.Variants) == 0 {
		return
	}
	isFlag := enum != nil && enum.IsFlag()
	counter := ""
	if !isFlag && !slices.ContainsFunc(d.Variants, func(v *ast.Variant) bool { return v.Value != nil }) {
		counter = l.predeclared("iota", d.Name)
	}
	l.nextDecl(d.Lbrace)
	l.gen("const (", d.Lbrace)
	last := ""
	l.variants(d, func(i int, v *ast.Variant) {
		lost := l.lostComments(v.Name.End(), v.End())
		if v.Value != nil {
			lost = l.lostComments(v.Name.End(), v.Value.Pos()) + l.lostComments(v.Value.End(), v.End())
		}
		defer l.gen(lost, v.End())
		l.variantName(d, enum, v)
		if v.Value != nil {
			l.gen(" "+name+" = ", v.Assign)
			l.add(l.expr(v.Value))
			last = ""
			return
		}
		value := counter
		if isFlag {
			value = l.flagValue(d, enum, i, v)
		}
		if value != last { // it is also for the next ones
			l.gen(" "+name+" = "+value, v.Name.End())
			last = value
		}
	})
	l.gen(")", d.End())
	if enum != nil {
		l.givenMethods(d, enum)
	}
}

// predeclared returns name, the name of a predeclared type or constant. If the
// package declares another thing with that name, the translation fails.
func (l *lowerer) predeclared(name string, at ast.Node) string {
	if obj := l.lookup(name, token.NoPos); obj != nil && obj != types.Universe.Lookup(name) {
		l.problem(&lowerError{at.Pos(), "the declaration of an enum needs the predeclared " + name + ", but the package declares another " + name})
	}
	return name
}

func firstLen(name string) int {
	_, n := utf8.DecodeRuneInString(name)
	return n
}

// dataEnum writes the code for an enum with data, after its name.
func (l *lowerer) dataEnum(d *ast.EnumDecl, enum *types.Enum) {
	name := d.Name.Name
	var tparams code // with the constraints, in brackets
	var targs string // the names, in brackets
	var names []string
	if d.TypeParams != nil && enum != nil {
		for t := range enum.Obj().Type().(*types.Named).TypeParams().TypeParams() {
			names = append(names, t.Obj().Name())
		}
		targs = "[" + strings.Join(names, ", ") + "]"
		i := 0
		pos := d.TypeParams.Opening
		for _, f := range d.TypeParams.List {
			for _, id := range f.Names {
				if id.Name == "_" && i < len(names) { // the checker has given it a name
					tparams = append(tparams, l.source(pos, id.Pos())...)
					tparams = append(tparams, gen(names[i], l.offset(id.Pos()))...)
					pos = id.End()
				}
				i++
			}
		}
		tparams = append(tparams, l.source(pos, d.TypeParams.End())...)
	}

	marker := "is" + exported(name)
	if enum != nil {
		marker = enum.Marker()
	}
	l.added = append(l.added, marker)
	l.add(tparams)
	l.gen(" interface { "+marker+"("+strings.Join(names, ", ")+")", d.Name.End())
	if d.IsError() {
		l.gen("; ", d.Type.Pos())
		l.copy(d.Type.Pos(), d.Type.End())
	}
	if enum != nil {
		l.enumMethods(d, enum, names)
	}
	l.gen(" }", d.Lbrace)
	l.nextDecl(d.Lbrace)
	l.gen("type (", d.Lbrace)
	l.variants(d, func(i int, v *ast.Variant) {
		l.variantName(d, enum, v)
		l.add(tparams.repeat())
		l.gen(" struct {", v.Name.End())
		if v.Params != nil {
			l.fields(enum, v)
		}
		l.gen("}", v.End())
		if d.IsError() && v.Value != nil {
			from := v.Name.End()
			if v.Params != nil {
				from = v.Params.End()
			}
			l.gen(l.lostComments(from, v.Value.Pos())+l.lostComments(v.Value.End(), v.End()), v.End())
		}
	})
	l.gen(")", d.End())
	l.nextDecl(d.End())
	for i, v := range d.Variants {
		if i > 0 {
			l.gen("; ", d.End())
		}
		l.gen("func ("+l.nameOf(d, enum, v)+targs+") "+marker+"("+strings.Join(names, ", ")+") {}", d.End())
	}
	if d.IsError() && enum != nil {
		l.messageMethods(d, enum, names)
	}
}

// fields writes the data of v, a variant of enum, as the fields of a struct.
func (l *lowerer) fields(enum *types.Enum, v *ast.Variant) {
	var names []string // in Go
	if enum != nil {
		if known := enum.Variant(v.Name.Name); known != nil && known.Decl() == v {
			names = known.Fields()
		}
	}
	params, i := v.Params, 0
	pos := params.Opening + 1
	for _, f := range params.List {
		l.between(pos, f.Pos())
		pos = f.Pos()
		for _, id := range f.Names {
			l.copy(pos, id.Pos())
			field := exported(id.Name)
			if i < len(names) {
				field = names[i]
			}
			i++
			l.fieldName(id, field)
			pos = id.End()
		}
		l.copy(pos, f.End())
		pos = f.End()
	}
	end := params.Closing
	if !end.IsValid() {
		end = pos
	}
	l.between(pos, end)
}

// fieldName writes field, the name in Go of id, data of a variant: with its first letter in
// upper case, and something after it if the variant has something else called so.
func (l *lowerer) fieldName(id *ast.Ident, field string) {
	if field == id.Name {
		l.add(l.copied(id.Pos(), id.End())) // copy would call this for the data in a message
		return
	}
	if l.mode == Build {
		l.add(l.ref(field, id))
		return
	}
	pos, rest := id.Pos(), field
	if first := exported(id.Name[:firstLen(id.Name)]); first != id.Name[:firstLen(id.Name)] {
		pos += token.Pos(firstLen(id.Name))
		l.add(code{{kind: generated, start: l.offset(id.Pos()), end: l.offset(pos), text: first}})
		rest = field[len(first):]
	}
	l.add(l.copied(pos, id.End()))
	l.add(ending(rest[id.End()-pos:], l.offset(id.End())))
}

// exported returns name with its first letter in upper case.
func exported(name string) string {
	n := firstLen(name)
	return strings.ToUpper(name[:n]) + name[n:]
}

// enumMethods writes the methods of the enum, with the type parameters in
// tparams, in the interface for it.
func (l *lowerer) enumMethods(d *ast.EnumDecl, enum *types.Enum, tparams []string) {
	if l.mode == Editor {
		// Each method is in the file that declares it, so that gopls finds it
		// there: see enumMethod.
		for _, m := range enum.Methods() {
			l.gen("; "+editorMethod(m), d.Name.End())
			if tparams != nil {
				l.gen("["+strings.Join(tparams, ", ")+"]", d.Name.End())
			}
		}
		return
	}
	iface := enum.Obj().Type().Underlying().(*types.Interface)
	for _, m := range enum.Methods() {
		for f := range iface.ExplicitMethods() {
			if f.Name() == m.Func().Name() {
				l.gen("; "+f.Name()+l.methodText(f.Signature(), tparams, d.Name.Pos()), d.Name.End())
			}
		}
	}
}

// editorMethod returns the name of the interface that an Editor translation
// has for m, a method of an enum.
func editorMethod(m *types.EnumMethod) string {
	enum := types.EnumOf(m.Func().Signature().Recv().Type())
	return EditorMethod + enum.Obj().Name() + EditorMethodSep + m.Func().Name()
}

// The name of the interface that an Editor translation has for a method of an
// enum with data is EditorMethod, the name of the enum, EditorMethodSep and the
// name of the method. The separator is a letter for Go.
const (
	EditorMethod    = EditorPrefix + "Method" + EditorMethodSep
	EditorMethodSep = "ꓸ"
)

// signatureText returns the code for the type t in the signature of a function,
// whose type parameters are tparams, at the top level of the file.
func (l *lowerer) signatureText(t types.Type, tparams []string, pos token.Pos) string {
	n := &typeNamer{l: l, pos: token.NoPos, tparams: tparams}
	if tparams == nil {
		n.tparams = []string{}
	}
	n.visit(t)
	if n.hidden && n.problem == "" {
		n.problem = "other declarations hide a name in it"
	}
	if n.problem == "" {
		return n.text(t)
	}
	if n.problem == invalidType {
		l.failed()
		return "any"
	}
	l.problem(&lowerError{pos, "cannot name the type " + types.TypeString(t, types.RelativeTo(l.types.Pkg)) + " of a method of the enum here: " + n.problem})
	return "any"
}

// methodText returns the code for the parameters and the results of a method in
// an interface.
func (l *lowerer) methodText(sig *types.Signature, tparams []string, pos token.Pos) string {
	if s, ok := strings.CutPrefix(l.signatureText(sig, tparams, pos), "func"); ok {
		return s
	}
	// Some type has no code: the others do.
	list := func(tuple *types.Tuple, variadic bool) string {
		var texts []string
		for i := range tuple.Len() {
			if s, ok := tuple.At(i).Type().(*types.Slice); ok && variadic && i == tuple.Len()-1 {
				texts = append(texts, "..."+l.signatureText(s.Elem(), tparams, pos))
			} else {
				texts = append(texts, l.signatureText(tuple.At(i).Type(), tparams, pos))
			}
		}
		return "(" + strings.Join(texts, ", ") + ")"
	}
	return list(sig.Params(), sig.Variadic()) + " " + list(sig.Results(), false)
}

// enumMethod writes the code for d, the method m of an enum with data: a
// function with its body, and the methods of the variants, which call it.
func (l *lowerer) enumMethod(d *ast.FuncDecl, m *types.EnumMethod) {
	sig := m.Func().Type().(*types.Signature)
	var tparams []string
	for t := range sig.RecvTypeParams().TypeParams() {
		tparams = append(tparams, t.Obj().Name())
	}
	enum := types.EnumOf(sig.Recv().Type())

	// func shapeArea(s Shape) float64 { ... }
	l.copy(d.Pos(), d.Pos()+token.Pos(len("func")))
	l.gen(" "+m.Name(), d.Name.Pos())
	l.added = append(l.added, m.Name())
	if tparams != nil {
		l.gen("[", d.Name.Pos())
		names := typeArgsOf(d.Recv.List[0].Type)
		i := 0
		for t := range sig.RecvTypeParams().TypeParams() {
			if i > 0 {
				l.gen(", ", d.Name.Pos())
			}
			l.typeParam(names, i, tparams[i], d.Name.Pos())
			l.gen(" "+l.signatureText(t.Constraint(), tparams, d.Name.Pos()), d.Name.Pos())
			i++
		}
		l.gen("]", d.Name.Pos())
	}
	recv := d.Recv.List[0]
	params := d.Type.Params
	named := len(recv.Names) > 0 || len(params.List) > 0 && len(params.List[0].Names) > 0
	l.gen("(", d.Recv.Pos())
	if len(recv.Names) > 0 {
		l.copy(recv.Pos(), recv.Type.Pos())
	} else if named {
		l.gen("_ ", recv.Pos())
	}
	l.recvType(recv.Type, tparams)
	pos := params.Opening + 1
	for i, f := range params.List {
		if i == 0 {
			l.gen(", ", f.Pos())
		} else {
			l.copy(pos, f.Pos())
		}
		if named && len(f.Names) == 0 {
			l.gen("_ ", f.Pos())
			l.add(l.typeAfterName(f.Type))
		} else {
			l.copy(f.Pos(), f.End())
		}
		pos = f.End()
	}
	fn := l.newFunction(d.Type, d.Body)
	l.add(l.results(fn, pos, d.Type.End()))
	if d.Body != nil {
		l.copy(d.Type.End(), d.Body.Pos())
		l.body(fn, d.Body)
	}

	if l.mode == Editor {
		l.nextDecl(d.End())
		l.gen("type "+editorMethod(m), d.End())
		if iface, ok := enum.Obj().Type().Underlying().(*types.Interface); ok {
			var names []string
			list := ""
			for t := range enum.Obj().Type().(*types.Named).TypeParams().TypeParams() {
				names = append(names, t.Obj().Name())
			}
			for t := range enum.Obj().Type().(*types.Named).TypeParams().TypeParams() {
				if list != "" {
					list += ", "
				}
				list += t.Obj().Name() + " " + l.signatureText(t.Constraint(), names, d.Name.Pos())
			}
			if list != "" {
				l.gen("["+list+"]", d.End())
			}
			l.gen(" interface { ", d.End())
			for f := range iface.ExplicitMethods() {
				if f.Name() == d.Name.Name {
					l.copy(d.Name.Pos(), d.Name.End())
					l.gen(l.methodText(f.Signature(), names, d.Name.Pos()), d.End())
				}
			}
			l.gen(" }", d.End())
		}
	}

	// func (s ShapeCircle) Area() float64 { return shapeArea(s) }
	taken := append([]string{m.Name(), "_", ""}, tparams...)
	newName := func(name string) string {
		for i := 1; slices.Contains(taken, name); i++ {
			name = l.prefix() + strconv.Itoa(i)
		}
		taken = append(taken, name)
		return name
	}
	self := sig.Recv().Name()
	// The others keep their names if they can.
	self = newName(self)
	list, args := "", self
	for i := range sig.Params().Len() {
		v := sig.Params().At(i)
		name := newName(v.Name())
		if i > 0 {
			list += ", "
		}
		args += ", " + name
		if s, ok := v.Type().(*types.Slice); ok && sig.Variadic() && i == sig.Params().Len()-1 {
			list += name + " ..." + l.signatureText(s.Elem(), tparams, d.Name.Pos())
			args += "..."
		} else {
			list += name + " " + l.signatureText(v.Type(), tparams, d.Name.Pos())
		}
	}
	results, back := "", ""
	if n := sig.Results().Len(); n > 0 {
		back = "return "
		for i := range n {
			if i > 0 {
				results += ", "
			}
			results += l.signatureText(sig.Results().At(i).Type(), tparams, d.Name.Pos())
		}
		if n > 1 {
			results = "(" + results + ")"
		}
		results += " "
	}
	targs := ""
	if tparams != nil {
		targs = "[" + strings.Join(tparams, ", ") + "]"
	}
	for _, v := range enum.Variants() {
		l.nextDecl(d.End())
		l.gen("func ("+self+" "+v.Obj().Name()+targs+") "+d.Name.Name+"("+list+") "+results+"{ "+back+m.Name()+targs+"("+args+") }", d.End())
	}
}

// recvType writes the type of the receiver of a method of an enum, whose type
// parameters are tparams.
func (l *lowerer) recvType(t ast.Expr, tparams []string) {
	pos := t.Pos()
	for i, e := range typeArgsOf(t) {
		id, ok := e.(*ast.Ident)
		if ok && id.Name != "_" || i >= len(tparams) {
			continue
		}
		if !ok {
			l.fail(e) // it must be a name, but Go's parser takes others: see typeAfterName
		}
		l.copy(pos, e.Pos())
		l.gen(tparams[i], e.Pos())
		pos = e.End()
	}
	l.copy(pos, t.End())
}

// typeArgsOf returns the type arguments in t, the type of a receiver.
func typeArgsOf(t ast.Expr) []ast.Expr {
	switch x := ast.Unparen(t).(type) {
	case *ast.IndexExpr:
		return []ast.Expr{x.Index}
	case *ast.IndexListExpr:
		return x.Indices
	}
	return nil
}

// typeParam writes name, the one of the type parameter i of a function that the source does
// not have, or of its receiver. names are those in the source, which is where gopls says that a
// type parameter is.
func (l *lowerer) typeParam(names []ast.Expr, i int, name string, pos token.Pos) {
	if i < len(names) && l.mode == Editor {
		if id, ok := names[i].(*ast.Ident); ok && id.Name == name {
			l.add(l.copied(id.Pos(), id.End()).repeat())
			return
		}
	}
	l.gen(name, pos)
}

// Variants in expressions.

// isVariant reports whether e is a variant of an enum.
func (l *lowerer) isVariant(e ast.Expr) bool {
	return l.types != nil && l.types.Info.Variants[e] != nil
}

// variantData returns the data of e, a variant of an enum.
func variantData(e ast.Expr) []ast.Expr {
	if call, ok := e.(*ast.CallExpr); ok {
		return call.Args
	}
	return nil
}

// variant returns the code for e, a variant of an enum, with the code of its
// data.
func (l *lowerer) variant(e ast.Expr, data []code) code {
	use := l.types.Info.Variants[e]
	call, _ := e.(*ast.CallExpr)
	var sel *ast.SelectorExpr
	if call != nil {
		sel = call.Fun.(*ast.SelectorExpr)
	} else {
		sel = e.(*ast.SelectorExpr)
	}

	var c code
	if use.Struct == nil {
		c = l.constant(use.Variant, sel.Sel, sel)
		if l.mode != Editor {
			return c
		}
	} else {
		c = append(l.structName(use.Variant, use.Struct, sel.Sel, sel), gen("{", l.offset(sel.End()))...)
		if call != nil {
			pos := call.Lparen + 1
			for i, arg := range call.Args {
				if name := call.ArgName(i); name != nil {
					c = append(c, l.source(pos, name.Pos())...)
					c = append(c, l.capture(func() { l.fieldName(name.Name, l.fieldOf(use.Variant, name.Name.Name)) })...)
					c = append(c, l.source(name.Name.End(), arg.Pos())...)
				} else {
					c = append(c, l.source(pos, arg.Pos())...)
					c = append(c, gen(use.Variant.Fields()[i]+": ", l.offset(arg.Pos()))...)
				}
				c = append(c, data[i]...)
				pos = arg.End()
			}
			c = append(c, l.source(pos, call.Rparen)...)
		}
		c = append(c, gen("}", l.offset(e.End()))...)
		if l.bare[e] && l.mode != Editor {
			return c
		}
	}

	// Shape(ShapeCircle{R: 2})
	open := gen("(", l.offset(sel.X.End()))
	end := gen(")", l.offset(e.End()))
	if l.mode == Editor && !l.canonical {
		// The name of the enum has its place in the translation.
		t := l.types.Info.TypeOf(sel.X)
		if args, ok := l.enumArgs(sel.X, use.Enum); ok && (args != "" || types.Identical(t, use.Enum)) {
			return slices.Concat(l.source(sel.X.Pos(), sel.X.End()), gen(args, l.offset(sel.X.End())), open, c, end)
		}
	}
	typ := l.typeName(use.Enum, e.Pos(), "cannot name the type of this variant")
	if l.mode == Build {
		c[0].end = c[0].start // the type is what has the position of e
	}
	return slices.Concat(gen(typ, l.offset(e.Pos())), open, c, end)
}

// fieldOf returns the name in Go of the data of v with the given name.
func (l *lowerer) fieldOf(v *types.Variant, name string) string {
	if i := slices.Index(v.Params(), name); i >= 0 {
		return v.Fields()[i]
	}
	return exported(name) // there is an error
}

// constant returns the code for v, a variant of an enum without data, called
// name in e.
func (l *lowerer) constant(v *types.Variant, name *ast.Ident, e ast.Expr) code {
	if c, ok := l.goName(v, name, e, name.Pos()); ok {
		return c
	}
	typ := l.typeName(v.Enum().Obj().Type(), name.Pos(), "cannot name this variant")
	return l.ref(typ+"("+v.Obj().(*types.Const).Val().ExactString()+")", e) // see addPlaces
}

// goName returns the code at pos for the name that v, a variant of an enum called name in
// e, has in Go. ok is false if that name means something else there.
func (l *lowerer) goName(v *types.Variant, name *ast.Ident, e ast.Expr, pos token.Pos) (c code, ok bool) {
	obj := v.Obj()
	n := &typeNamer{l: l, pos: pos}
	if n.object(obj); n.hidden || n.problem != "" {
		return nil, false
	}
	prefix := ""
	if obj.Pkg() != l.types.Pkg {
		if prefix = n.qualifier(obj.Pkg()); prefix != "" {
			prefix += "."
		}
	}
	prefix += v.Enum().Obj().Name()
	return l.longer(prefix, name, strings.TrimPrefix(obj.Name(), v.Enum().Obj().Name()+v.Name()), e), true
}

// structName returns the code for t, the type of v, a variant of an enum with
// data called name in e.
func (l *lowerer) structName(v *types.Variant, t types.Type, name *ast.Ident, e ast.Expr) code {
	text := l.typeName(t, name.Pos(), "cannot name the type of this variant")
	i := strings.Index(text, v.Obj().Name())
	if i < 0 || i > 0 && text[i-1] != '.' { // an alias: see addPlaces
		return l.ref(text, e)
	}
	i += len(v.Enum().Obj().Name())
	return l.longer(text[:i], name, text[i+len(v.Name()):], e)
}

// typeName returns the code for t at pos. what says what is not possible if it
// has no name there.
func (l *lowerer) typeName(t types.Type, pos token.Pos, what string) string {
	text, err := l.typeText(t, pos, what, "declare a type alias for it, or rename what hides it")
	if err != nil {
		l.problem(err)
	} else if text == "" {
		l.failed()
	}
	if text == "" {
		text = "any"
	}
	return text
}

// isBare reports whether the place of the last node of stack, a variant of an
// enum with data, gives it the type of the enum, so that the code does not have
// to:
//
//	return ShapeCircle{R: 2}
//
//	s := Shape(ShapeCircle{R: 2})
func (l *lowerer) isBare(stack []ast.Node) bool {
	i := len(stack) - 2
	child := stack[i+1].(ast.Expr)
	for ; ; i-- {
		if p, ok := stack[i].(*ast.ParenExpr); ok {
			child = p
			continue
		}
		break
	}
	// inBlock reports whether the statement stack[i] is in a block, where a
	// composite literal needs no parentheses.
	inBlock := func() bool {
		switch n := stack[i-1].(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.LabeledStmt:
			return true
		case *ast.CommClause:
			return n.Comm != stack[i]
		}
		return false
	}
	switch n := stack[i].(type) {
	case *ast.Branch, *ast.ReturnStmt:
		return true
	case *ast.Arm:
		return n.X == child
	case *ast.LambdaExpr:
		return true
	case *ast.ValueSpec:
		return n.Type != nil
	case *ast.AssignStmt:
		return n.Tok == token.ASSIGN && len(n.Lhs) == len(n.Rhs) && inBlock()
	case *ast.SendStmt:
		return n.Value == child && inBlock()
	case *ast.CompositeLit:
		return true
	case *ast.KeyValueExpr:
		return true
	case *ast.TryExpr:
		return l.raises(n)
	case *ast.CallExpr:
		return n.Fun != child && l.givesType(n, child)
	}
	return false
}

// givesType reports whether the type of arg, an argument of call, comes from
// what is called, and not the other way around.
func (l *lowerer) givesType(call *ast.CallExpr, arg ast.Expr) bool {
	if l.isVariant(call) {
		return true
	}
	fun := ast.Unparen(call.Fun)
	tv, ok := l.types.Info.Types[fun]
	switch {
	case !ok:
		return false
	case tv.IsType():
		return true
	case tv.IsBuiltin():
		id, ok := fun.(*ast.Ident)
		return ok && id.Name == "append" && arg != call.Args[0]
	}
	// The type of an instance has no type parameters, but that of the function
	// does.
	switch x := fun.(type) {
	case *ast.IndexExpr:
		fun = ast.Unparen(x.X)
	case *ast.IndexListExpr:
		fun = ast.Unparen(x.X)
	}
	var obj types.Object
	switch x := fun.(type) {
	case *ast.Ident:
		obj = l.types.Info.Uses[x]
	case *ast.SelectorExpr:
		obj = l.types.Info.Uses[x.Sel]
	}
	f, ok := obj.(*types.Func)
	return !ok || f.Signature().TypeParams() == nil
}
