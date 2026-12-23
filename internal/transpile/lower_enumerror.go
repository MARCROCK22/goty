package transpile

import (
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Enums of errors. They are as those with data, and the message of each variant is what its
// methods return:
//
//	enum StoreError error {
//		NotFound(kind string, id int) = $"{kind} {id} does not exist"
//		Query(sql string, err error)  = $"{sql:q}: {err:w}"
//	}
//
//	type StoreError interface { isStoreError(); error }
//
//	func (e StoreErrorNotFound) Error() string { return fmt.Sprintf("%v %v does not exist", e.Kind, e.Id) }
//
//	func (e StoreErrorQuery) Error() string { return fmt.Sprintf("%q: %v", e.Sql, e.Err) }
//
//	func (e StoreErrorQuery) Unwrap() error { return e.Err }

// The messages of the enums of errors of a file.
type messages struct {
	recvs   map[*ast.Variant]string  // the receivers of their methods, but for those that need none
	other   string                   // the name of those that cannot be e, or empty
	strings map[*ast.StringExpr]bool // those that are strings with values inside
	data    map[types.Object]bool    // the variables that their data are for the type checker
}

// A dataUse is the name of some data of a variant in its message, where Go has a field of the
// receiver.
type dataUse struct {
	id          *ast.Ident
	recv, field string
}

// inspectMessages looks for the uses of the data of each variant in the messages of d, an enum
// of errors. It is for when all the names of the file are known.
func (l *lowerer) inspectMessages(d *ast.EnumDecl) {
	info := l.types.Info
	enum := l.enumOf(d)
	if enum == nil {
		return
	}
	if l.messages.recvs == nil {
		l.messages.recvs = make(map[*ast.Variant]string)
		l.messages.strings = make(map[*ast.StringExpr]bool)
		l.messages.data = make(map[types.Object]bool)
	}
	for _, v := range d.Variants {
		known := l.variantOf(enum, v)
		if known == nil || v.Value == nil {
			continue
		}
		if s, ok := ast.Unparen(v.Value).(*ast.StringExpr); ok {
			l.messages.strings[s] = true
		}
		fields := make(map[types.Object]string)
		for i, data := range known.Data() {
			fields[data] = known.Fields()[i]
			l.messages.data[data] = true
		}
		var uses []dataUse
		recv := "e"
		taken := d.TypeParams != nil && hasIdent(d.TypeParams, recv) || l.isImport(recv)
		same := true // the code has no other names than those of the message
		ast.Inspect(v.Value, func(n ast.Node) bool {
			switch n := n.(type) {
			case nil, *ast.StringExpr, *ast.BasicLit, *ast.BinaryExpr, *ast.ParenExpr, *ast.SelectorExpr:
			case *ast.Ident:
				if field := fields[info.Uses[n]]; field != "" {
					uses = append(uses, dataUse{id: n, field: field})
				} else {
					taken = taken || n.Name == recv
				}
			default:
				same = false
			}
			return true
		})
		if uses == nil {
			continue
		}
		if taken || !same && l.isGlobal(recv) {
			if l.messages.other == "" {
				l.messages.other = l.unusedName(l.prefix())
			}
			recv = l.messages.other
		}
		l.messages.recvs[v] = recv
		for _, u := range uses {
			u.recv = recv
			l.defaults.edits = append(l.defaults.edits, edit{span: span{u.id.Pos(), u.id.End()}, data: &u})
		}
	}
}

// enumOf returns the enum that d declares, or nil after an error.
func (l *lowerer) enumOf(d *ast.EnumDecl) *types.Enum {
	if obj, _ := l.needTypes().Defs[d.Name].(*types.TypeName); obj != nil {
		return types.EnumOf(obj.Type())
	}
	return nil
}

// variantOf returns the variant of enum that v declares, or nil if there is another one with
// that name.
func (l *lowerer) variantOf(enum *types.Enum, v *ast.Variant) *types.Variant {
	if known := enum.Variant(v.Name.Name); known != nil && known.Decl() == v {
		return known
	}
	return nil
}

// dataCode returns the code for u.
func (l *lowerer) dataCode(u *dataUse) code {
	if l.mode == Build { // nothing can go in the middle of the name
		return l.ref(u.recv+"."+u.field, u.id)
	}
	return append(gen(u.recv+".", l.offset(u.id.Pos())), l.capture(func() { l.fieldName(u.id, u.field) })...)
}

// messageMethods writes the methods that the messages of d give to the variants of enum,
// whose type parameters are tparams.
func (l *lowerer) messageMethods(d *ast.EnumDecl, enum *types.Enum, tparams []string) {
	universeError := types.Universe.Lookup("error").Type()
	var names []ast.Expr // of the type parameters
	if d.TypeParams != nil {
		for _, f := range d.TypeParams.List {
			for _, id := range f.Names {
				names = append(names, id)
			}
		}
	}
	for _, v := range d.Variants {
		known := l.variantOf(enum, v)
		if known == nil {
			continue
		}
		pos, end := v.Name.End(), v.End()
		if v.Value != nil {
			pos, end = v.Value.Pos(), v.Value.End()
		}
		recv := l.messages.recvs[v]
		if recv != "" {
			recv += " "
		}
		// method writes a method that returns a value of type t, with write for its body.
		method := func(signature string, t types.Type, write func(fn *function)) {
			l.temps = 0
			l.nextDecl(pos)
			l.gen("func ("+recv+known.Obj().Name(), pos)
			for i, name := range tparams {
				l.gen(ifElse(i == 0, "[", ", "), pos)
				l.typeParam(names, i, name, pos)
			}
			l.gen(ifElse(tparams != nil, "]", "")+") "+signature+" { ", pos)
			result := types.NewVar(token.NoPos, l.types.Pkg, "", t)
			fn := &function{sig: types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(result), false), results: 1}
			l.inFunction(fn, nil, func() { write(fn) })
			l.gen(" }", end)
		}
		value := func(e ast.Expr) func(fn *function) {
			return func(fn *function) { l.lambdaValue(&ast.LambdaExpr{X: e}, fn) }
		}

		// predeclared is l.predeclared, but the methods have the type parameters of the enum too.
		predeclared := func(name string) string {
			if d.TypeParams != nil {
				for _, f := range d.TypeParams.List {
					for _, id := range f.Names {
						if id.Name == name {
							l.problem(&lowerError{id.Pos(), "the declaration of an enum of errors needs the predeclared " + name + ", so a type parameter cannot have that name"})
						}
					}
				}
			}
			return l.predeclared(name, d.Name)
		}

		signature := "Error() " + predeclared("string")
		if v.Value == nil { // in an Editor translation
			method(signature, types.Typ[types.String], func(*function) { l.gen(`return ""`, pos) })
			continue
		}
		method(signature, types.Typ[types.String], value(v.Value))
		// unwrap is method for code that Error has already, which is where a debugger and the
		// coverage look for it: a counter is only for the function that it is in.
		unwrap := func(signature string, t types.Type, write func(fn *function)) {
			c := l.capture(func() { method(signature, t, write) }).repeat()
			c = slices.DeleteFunc(c, func(p piece) bool { return p.kind == marked })
			for i := range c {
				if c[i].kind == again && l.mode != Editor {
					c[i].kind = elsewhere
				}
			}
			l.add(c)
		}
		switch errs := known.Wraps(); len(errs) {
		case 0:
		case 1:
			unwrap("Unwrap() error", universeError, value(errs[0]))
		default:
			unwrap("Unwrap() []error", types.NewSlice(universeError), func(*function) {
				values := l.values(errs)
				l.gen("return "+l.stdPackage("slices", pos)+".DeleteFunc([]error{", pos)
				for i, c := range values {
					if i > 0 {
						l.gen(", ", errs[i].Pos())
					}
					l.add(c)
				}
				// It has no nil errors, as that of fmt.Errorf: errors.As panics with one.
				l.gen("}, func(err error) "+predeclared("bool")+" { return err == "+predeclared("nil")+" })", end)
			})
		}
	}
}
