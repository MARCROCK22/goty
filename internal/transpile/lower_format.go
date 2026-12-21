package transpile

import (
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Calls that print a string with values, or that make one, with a function of
// package fmt or log: they become calls of the function that takes a format,
// which does the same.
//
//	fmt.Println($"hello {name}")
//
//	fmt.Printf("hello %v\n", name)
//
// A call of errors.New becomes one of fmt.Errorf, which gives the same error.
// There, a value with the format w is an error that the result wraps:
//
//	errors.New($"read {path}: {err:w}")
//
//	fmt.Errorf("read %v: %w", path, err)
//
// The string is the last argument of the call, and the only one that the function
// takes for its text. It is not so in an Editor translation, which keeps the calls
// of the source, nor in the call of a go or defer statement: that one puts the
// values in the string when the statement runs, and prints it later. A reference
// translation only changes the calls of errors.New that wrap errors.

// A formatFunc is a function, or a method of *log.Logger, that becomes another one.
type formatFunc struct {
	name string // the one that takes a format
	line bool   // whether the format ends in a line break
	lead int    // how many arguments come before the string
}

// formatFuncs has the functions by the paths of their packages, and their names.
var formatFuncs = map[string]map[string]formatFunc{
	"fmt": {
		"Print":    {"Printf", false, 0},
		"Println":  {"Printf", true, 0},
		"Sprint":   {"Sprintf", false, 0},
		"Sprintln": {"Sprintf", true, 0},
		"Fprint":   {"Fprintf", false, 1},
		"Fprintln": {"Fprintf", true, 1},
		"Append":   {"Appendf", false, 1},
		"Appendln": {"Appendf", true, 1},
	},
	"errors": {
		"New": {"Errorf", false, 0}, // of package fmt
	},
	"log": { // and the methods of *log.Logger
		"Print":   {"Printf", false, 0},
		"Println": {"Printf", true, 0},
		"Fatal":   {"Fatalf", false, 0},
		"Fatalln": {"Fatalf", true, 0},
		"Panic":   {"Panicf", false, 0},
		"Panicln": {"Panicf", true, 0},
	},
}

// A formatCall is a call that becomes one of a function that takes a format.
type formatCall struct {
	formatFunc
	pkg    *types.Package    // of the function
	method *ast.SelectorExpr // what the call calls, if it is a method
	str    *ast.StringExpr   // the last argument
}

// inspectFormat looks for the call whose last argument is the string at the end of
// stack, which becomes another one.
func (l *lowerer) inspectFormat(stack []ast.Node) {
	if l.mode == Editor {
		return
	}
	s := stack[len(stack)-1].(*ast.StringExpr)
	i := len(stack) - 2
	for i >= 0 && isParen(stack[i]) {
		i--
	}
	if i < 0 {
		return
	}
	call, ok := stack[i].(*ast.CallExpr)
	if !ok || len(call.Args) == 0 || ast.Unparen(call.Args[len(call.Args)-1]) != s || call.Ellipsis.IsValid() {
		return
	}
	if i > 0 {
		switch st := stack[i-1].(type) {
		case *ast.DeferStmt:
			if st.Call == call {
				return
			}
		case *ast.GoStmt:
			if st.Call == call {
				return
			}
		}
	}
	f, ok := l.formatFuncOf(call)
	if !ok || len(call.Args) != f.lead+1 || l.mode == reference && !(f.pkg.Path() == "errors" && wraps(s)) {
		return
	}
	f.str = s
	if l.formats == nil {
		l.formats = make(map[*ast.CallExpr]formatCall)
	}
	l.formats[call] = f
}

func isParen(n ast.Node) bool {
	_, ok := n.(*ast.ParenExpr)
	return ok
}

// wraps reports whether s has a value with the format w.
func wraps(s *ast.StringExpr) bool {
	return slices.ContainsFunc(s.Values, func(v *ast.StringValue) bool { return v.Format == "w" })
}

// formatFuncOf returns what call calls, if it is one of formatFuncs.
func (l *lowerer) formatFuncOf(call *ast.CallExpr) (f formatCall, ok bool) {
	info := l.types.Info
	var name *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		name = fun
	case *ast.SelectorExpr:
		name = fun.Sel
		if info.Selections[fun] != nil {
			f.method = fun
		}
	default:
		return f, false
	}
	fn, _ := info.Uses[name].(*types.Func)
	if fn == nil || fn.Pkg() == nil {
		return f, false
	}
	f.pkg = fn.Pkg()
	if f.formatFunc, ok = formatFuncs[f.pkg.Path()][fn.Name()]; !ok {
		return f, false
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return f, f.method == nil
	}
	// A method of *log.Logger, whose other method has to be the one that the
	// receiver has with that name, and not one of a type around it.
	sel := info.Selections[f.method]
	if f.pkg.Path() != "log" || sel == nil || sel.Kind() != types.MethodVal {
		return f, false
	}
	obj, _, _ := types.LookupFieldOrMethod(sel.Recv(), true, fn.Pkg(), f.name)
	other, _ := obj.(*types.Func)
	if other == nil || other.Pkg() != fn.Pkg() || other.Signature().Recv() == nil || !types.Identical(other.Signature().Recv().Type(), recv.Type()) {
		return f, false
	}
	return f, true
}

// formatCall returns the code for call, which becomes a call of f.name. It writes
// the statements that must run before.
func (l *lowerer) formatCall(call *ast.CallExpr, f formatCall) code {
	s := f.str
	var list []ast.Expr
	if f.method != nil {
		list = append(list, f.method.X)
	}
	list = append(list, call.Args[:f.lead]...)
	for _, v := range s.Values {
		list = append(list, v.X)
	}
	values := l.values(list)

	// The function keeps its place, with the other name: but errors.New, which
	// becomes fmt.Errorf, and one of a dot import whose other name means something
	// else at the call.
	var name *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		name = fun.Sel
	case *ast.Ident:
		if l.lookup(f.name, call.Pos()) == f.pkg.Scope().Lookup(f.name) {
			name = fun
		}
	}
	if f.pkg.Path() == "errors" {
		name = nil
	}
	var c code
	switch {
	case name == nil:
		path := f.pkg.Path()
		if path == "errors" {
			path = "fmt"
		}
		if l.dropped == nil {
			l.dropped = make(map[ast.Expr]bool)
		}
		l.dropped[call.Fun] = true
		c = gen(l.stdPackage(path, call.Pos())+"."+f.name+l.lostComments(call.Pos(), call.Lparen)+"(", l.offset(call.Pos()))
	case f.method != nil:
		c = slices.Concat(l.source(call.Pos(), f.method.X.Pos()), values[0], l.source(f.method.X.End(), name.Pos()),
			gen(f.name, l.offset(name.Pos())), l.source(name.End(), call.Lparen+1))
		values = values[1:]
	default:
		c = slices.Concat(l.source(call.Pos(), name.Pos()), gen(f.name, l.offset(name.Pos())), l.source(name.End(), call.Lparen+1))
	}

	from := call.Lparen + 1
	for i, arg := range call.Args[:f.lead] {
		c = slices.Concat(c, l.source(from, arg.Pos()), values[i])
		from = arg.End()
	}
	values = values[f.lead:]
	arg := call.Args[f.lead]
	c = slices.Concat(c, l.source(from, arg.Pos()))
	if lost := l.lostComments(arg.Pos(), s.Pos()); lost != "" { // in the parentheses around the string
		c = append(c, gen(lost+" ", l.offset(s.Pos()))...)
	}
	c = append(c, l.formatOf(s, f.line)...)
	for i, v := range s.Values {
		c = slices.Concat(c, gen(", ", l.offset(v.Lbrace)), l.source(v.Lbrace+1, v.X.Pos()), values[i])
	}
	if lost := l.lostComments(s.End(), arg.End()); lost != "" {
		c = append(c, gen(lost, l.offset(s.End()))...)
	}
	return append(c, l.source(arg.End(), call.End())...)
}

// formatOf returns the code for the format of s, with a line break at the end if
// line is set.
func (l *lowerer) formatOf(s *ast.StringExpr, line bool) code {
	c := l.stringFormat(s)
	if !line {
		return c
	}
	p := &c[0] // all of it, out of an Editor translation
	if s.IsRaw() {
		text, err := strconv.Unquote(p.text)
		if err != nil {
			panic(err) // the parser would have reported it
		}
		p.text = strconv.Quote(text + "\n")
	} else {
		p.text = p.text[:len(p.text)-1] + `\n"`
	}
	return c
}
