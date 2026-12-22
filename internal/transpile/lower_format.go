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
// A function that takes a format, of fmt, log or testing, gets the string as its
// text. The format is that of the string, which can wrap errors in fmt.Errorf:
//
//	t.Errorf($"got {x}")
//
//	t.Errorf("got %v", x)
//
// The string is the last argument of the call, and the only one that the function
// takes for its text. Those calls are not so in an Editor translation, which keeps
// the calls of the source, nor in the call of a go or defer statement: that one puts
// the values in the string when the statement runs, and prints it later. Nor are those
// with named arguments in another order, which run in that order. There, the format of
// a function that takes one is "%s", and the string comes after it:
//
//	defer t.Logf("%s", fmt.Sprintf("got %v", x))
//
// A reference translation does that too, and only changes the calls of errors.New
// and fmt.Errorf that wrap errors.

// A formatFunc is a function, or a method of *log.Logger or of package testing,
// that becomes another one, or the one that takes a format, which stays.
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

		"Printf":  {"Printf", false, 0},
		"Sprintf": {"Sprintf", false, 0},
		"Fprintf": {"Fprintf", false, 1},
		"Appendf": {"Appendf", false, 1},
		"Errorf":  {"Errorf", false, 0},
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

		"Printf": {"Printf", false, 0},
		"Fatalf": {"Fatalf", false, 0},
		"Panicf": {"Panicf", false, 0},
	},
	"testing": { // methods
		"Errorf": {"Errorf", false, 0},
		"Fatalf": {"Fatalf", false, 0},
		"Logf":   {"Logf", false, 0},
		"Skipf":  {"Skipf", false, 0},
	},
}

// A formatCall is a call that becomes one of a function that takes a format.
type formatCall struct {
	formatFunc
	pkg    *types.Package    // of the function
	method *ast.SelectorExpr // what the call calls, if it is a method
	str    *ast.StringExpr   // the last argument
	takes  bool              // whether the function takes a format already
	text   bool              // whether the format is "%s", with the string after it
}

// inspectFormat looks for the call whose last argument is the string at the end of
// stack, which becomes another one, or gets it as its text.
func (l *lowerer) inspectFormat(stack []ast.Node) {
	s := stack[len(stack)-1].(*ast.StringExpr)
	i := len(stack) - 2
	for i >= 0 && isParen(stack[i]) {
		i--
	}
	if i < 0 {
		return
	}
	call, ok := stack[i].(*ast.CallExpr)
	if !ok || len(call.Args) == 0 || call.Ellipsis.IsValid() {
		return
	}
	last, reordered := call.Args[len(call.Args)-1], l.isReordered(call)
	if reordered { // no function of formatFuncs has default values
		args := l.types.Info.Arguments[call]
		last = call.Args[args[len(args)-1].Index]
	}
	if ast.Unparen(last) != s {
		return
	}
	suspended := false
	if i > 0 {
		switch st := stack[i-1].(type) {
		case *ast.DeferStmt:
			suspended = st.Call == call
		case *ast.GoStmt:
			suspended = st.Call == call
		case *ast.GoExpr:
			suspended = true
		}
	}
	f, ok := l.formatFuncOf(call)
	if !ok || len(call.Args) != f.lead+1 {
		return
	}
	switch {
	case !suspended && !reordered && l.mode != Editor && (l.mode != reference || wraps(s) && (f.pkg.Path() == "errors" || f.takes)):
	case f.takes && (l.mode != Editor || !l.lacks(call.Rparen, ')')):
		f.text = true
	default:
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

// textFormat returns the code for the format before the argument arg of call, and the
// comma, if arg is the text of a function that takes a format and formatCall does not
// write the call.
func (l *lowerer) textFormat(call *ast.CallExpr, arg ast.Expr) code {
	if f := l.formats[call]; !f.text || ast.Unparen(arg) != f.str {
		return nil
	}
	return gen(`"%s", `, l.offset(arg.Pos()))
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
	f.takes = f.name == fn.Name()
	recv := fn.Signature().Recv()
	if recv == nil {
		return f, f.method == nil
	}
	// A method of *log.Logger or of package testing. If it is not the one that takes
	// a format, the other method has to be the one that the receiver has with that
	// name, and not one of a type around it.
	sel := info.Selections[f.method]
	if f.pkg.Path() != "log" && f.pkg.Path() != "testing" || sel == nil {
		return f, false
	}
	switch sel.Kind() {
	case types.MethodVal:
	case types.MethodExpr: // the receiver is the first argument
		f.method = nil
		f.lead++
	default:
		return f, false
	}
	if f.takes {
		return f, true
	}
	obj, _, _ := types.LookupFieldOrMethod(sel.Recv(), true, fn.Pkg(), f.name)
	other, _ := obj.(*types.Func)
	if other == nil || other.Pkg() != fn.Pkg() || other.Signature().Recv() == nil || !types.Identical(other.Signature().Recv().Type(), recv.Type()) {
		return f, false
	}
	return f, true
}

// formatCall returns the code for call, which becomes a call of f.name, or has
// the string as its text. It writes the statements that must run before.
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
	called := func() code {
		if name.Name == f.name { // for the editor to know it
			return l.source(name.Pos(), name.End())
		}
		return gen(f.name, l.offset(name.Pos()))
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
			called(), l.source(name.End(), call.Lparen+1))
		values = values[1:]
	default:
		c = slices.Concat(l.source(call.Pos(), name.Pos()), called(), l.source(name.End(), call.Lparen+1))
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
	if f.text {
		c = append(c, gen(`"%s", `+l.stdPackage("fmt", s.Pos())+".Sprintf(", l.offset(s.Pos()))...)
	}
	c = append(c, l.formatOf(s, f.line)...)
	c = append(c, l.stringValues(s, values)...)
	if f.text {
		c = append(c, gen(")", l.offset(s.End()))...)
	}
	if lost := l.lostComments(s.End(), arg.End()); lost != "" {
		c = append(c, gen(lost, l.offset(s.End()))...)
	}
	return append(c, l.source(arg.End(), call.End())...)
}

// formatOf returns the code for the format of s, with a line break at the end if
// line is set.
func (l *lowerer) formatOf(s *ast.StringExpr, line bool) code {
	if s.Block != nil && line {
		return l.blockFormat(s, l.stringVerbs(s), true, "\n")
	}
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
