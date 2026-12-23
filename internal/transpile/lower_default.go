package transpile

import (
	"cmp"
	"fmt"
	"go/constant"
	"go/token"
	"go/version"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Default values of parameters: Go does not have them, so the calls without some
// arguments get them.
//
//	func connect(host string, port int = 80) {}; connect("localhost")
//
//	func connect(host string, port int) {}; connect("localhost", 80)
//
// Those of fields are the same, for composite literals: see lower_field.go.

// defaults are the changes in the code that is copied, in the order of the
// source.
type defaults struct {
	edits []edit
	ends  []listEnd
	used  map[ast.Decl][]*ast.Field // those with a default value that has names
	local map[ast.Stmt][]*ast.Field // those of the types that are inside the statement
}

// A listEnd is where the arguments of a call end, or the elements of a composite
// literal, if it gets some after them.
type listEnd struct {
	pos token.Pos // of the ")" or "}"
	add func() code
}

// A span is the source from from to to.
type span struct{ from, to token.Pos }

// An edit is something that Go does not have, such as " = 80" in the declaration of a
// parameter or "port: " before an argument.
type edit struct {
	span
	// values takes its place: those of the parameters before the one of the
	// argument that do not have one, after prev.
	values []*types.DefaultValue
	prev   token.Pos
	// missing is the value of the argument, if the source of an Editor translation
	// does not have it yet: see rest.
	missing ast.Expr
	// comments are those inside it, if the translation has them.
	comments []comment
	lost     string // see lostComments
	// data is what takes its place, if it is the name of some data in a message.
	data *dataUse
	// code returns what takes its place, if it is something else.
	code func() code
}

// inspectDefaults looks for default values in f, a parameter of the function
// around it in stack.
func (l *lowerer) inspectDefaults(stack []ast.Node, f *ast.Field) {
	if f.Default == nil {
		return
	}
	l.needTypes()
	l.defaults.edits = append(l.defaults.edits, l.removed(f.Type.End(), f.Default.Value.End()))
	i := slices.IndexFunc(stack, func(n ast.Node) bool { _, ok := n.(*ast.FuncDecl); return ok })
	if i < 0 || !l.canHaveNames(f.Default.Value) { // the first one is an error
		return
	}
	l.useDefault(stack[i].(*ast.FuncDecl), f)
}

// removed returns the edit that removes what is between from and to, but its comments.
func (l *lowerer) removed(from, to token.Pos) edit {
	return edit{span: span{from, to}, lost: l.lostComments(from, to)}
}

// lostComments returns the comments from from to to, which are in something that the
// translation does not have, such as the attributes of a field. Each one is between "/*" and
// "*/", in one line, so that any code can follow. Only an exported translation has them.
func (l *lowerer) lostComments(from, to token.Pos) string {
	if l.mode != Plain {
		return ""
	}
	text := string(l.Src[l.offset(from):l.offset(to)])
	var b strings.Builder
	for i := 0; i < len(text); {
		begin, end := text[i:i+1], ""
		switch {
		case strings.HasPrefix(text[i:], "//"):
			begin, end = "//", "\n"
		case strings.HasPrefix(text[i:], "/*"):
			begin, end = "/*", "*/"
		case strings.HasPrefix(text[i:], `"""`):
			begin, end = `"""`, `"""`
		case begin == `"`, begin == "`", begin == "'":
			end = begin
		}
		i += len(begin)
		start := i
		for i < len(text) && end != "" && !strings.HasPrefix(text[i:], end) {
			if text[i] == '\\' && (begin == `"` || begin == "'") {
				i++
			}
			i++
		}
		i = min(i, len(text))
		if begin == "//" || begin == "/*" {
			fmt.Fprintf(&b, " /* %s */", strings.ReplaceAll(strings.Join(strings.Fields(text[start:i]), " "), "*/", "* /"))
		}
		i = min(i+len(end), len(text))
		for begin == `"""` && i < len(text) && text[i] == '"' { // the first ones were of its text
			i++
		}
	}
	return b.String()
}

// useDefault records that d has f, whose default value has names.
func (l *lowerer) useDefault(d ast.Decl, f *ast.Field) {
	if l.defaults.used == nil {
		l.defaults.used = make(map[ast.Decl][]*ast.Field)
	}
	l.defaults.used[d] = append(l.defaults.used[d], f)
}

// canHaveNames reports whether value, a default value, has names, or is going to: in
// an Editor translation, it can be missing. There, those of predeclared functions count too,
// which addPlaces cannot use alone.
func (l *lowerer) canHaveNames(value ast.Expr) bool {
	if l.mode == Editor {
		_, bad := value.(*ast.BadExpr)
		ast.Inspect(value, func(n ast.Node) bool {
			_, isCall := n.(*ast.CallExpr)
			bad = bad || isCall
			return !bad
		})
		return bad || hasNames(value)
	}
	return hasNames(value)
}

// hasNames reports whether e uses names that are not predeclared.
func hasNames(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && types.Universe.Lookup(id.Name) == nil {
			found = true
		}
		return !found
	})
	return found
}

// inspectCall looks for arguments that call does not have.
func (l *lowerer) inspectCall(call *ast.CallExpr) {
	if l.types == nil {
		return
	}
	if l.trailing(call) != nil && !l.lacks(call.Rparen, ')') {
		l.defaults.ends = append(l.defaults.ends, listEnd{call.Rparen, func() code { return l.defaultArgs(call) }})
	}
	l.nameDefaults(l.types.Info.DefaultsOf(call))
}

// nameDefaults records the names in values, which can be there in the code.
func (l *lowerer) nameDefaults(values []*types.DefaultValue) {
	for _, d := range values {
		if d.Expr != nil {
			ast.Inspect(d.Expr, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if _, isPkg := d.Lookup(id.Name).(*types.PkgName); !isPkg {
						l.names[id.Name] = true // it can be of another file
					}
				}
				return true
			})
		}
	}
}

func (l *lowerer) sortDefaults() {
	slices.SortFunc(l.defaults.edits, func(x, y edit) int { return cmp.Compare(x.from, y.from) })
	slices.SortStableFunc(l.defaults.ends, func(x, y listEnd) int { return cmp.Compare(x.pos, y.pos) })
}

// hasDefaults reports whether the file declares or uses default values, or has
// attributes or names of arguments.
func (l *lowerer) hasDefaults() bool { return l.defaults.edits != nil || l.defaults.ends != nil }

// edited returns the code that takes the place of e.
func (l *lowerer) edited(e edit) code {
	if e.data != nil {
		return l.dataCode(e.data)
	}
	if e.code != nil {
		return e.code()
	}
	end := l.rest(e.missing)
	for _, c := range e.comments {
		end = append(append(end, l.source(c.from, c.to)...), gen(" ", l.offset(c.to))...)
	}
	if e.lost != "" {
		end = append(end, gen(e.lost, l.offset(e.to))...)
	}
	if e.values == nil {
		return end
	}
	var args strings.Builder
	for _, d := range e.values {
		args.WriteString(l.defaultValue(d, e.from))
		args.WriteString(",")
		if l.mode == Plain && strings.Contains(string(l.Src[l.offset(e.prev):l.offset(e.from)]), "\n") {
			args.WriteString("\n") // the arguments have their own lines
		} else {
			args.WriteString(" ")
		}
	}
	return append(gen(args.String(), l.offset(e.from)), end...)
}

// copied returns the code from from to to as it is in the source, with the
// arguments that the calls do not have, and the fields that the literals do not.
func (l *lowerer) copied(from, to token.Pos) code {
	var c code
	ends := l.defaults.ends
	for i := sort.Search(len(ends), func(i int) bool { return ends[i].pos >= from }); i < len(ends) && ends[i].pos < to; i++ {
		if from < ends[i].pos {
			c = append(c, piece{kind: copied, start: l.offset(from), end: l.offset(ends[i].pos)})
		}
		c = append(c, ends[i].add()...)
		from = ends[i].pos
	}
	if from < to {
		c = append(c, piece{kind: copied, start: l.offset(from), end: l.offset(to)})
	}
	return c
}

// defaultArgs returns the code for the arguments that call does not have, which
// goes before its closing parenthesis.
func (l *lowerer) defaultArgs(call *ast.CallExpr) code {
	var args strings.Builder
	end := ""
	if l.mode == Build {
		end = "," // after it, what follows can have its position: see positioner
	}
	if n := len(call.Args); n > 0 {
		last := call.Args[n-1].End()
		if !l.hasComma(last, call.Rparen) {
			args.WriteString(", ")
		} else if l.mode == Plain && strings.Contains(string(l.Src[l.offset(last):l.offset(call.Rparen)]), "\n") {
			end = ",\n" // the arguments have their own lines
		}
	}
	for i, d := range l.trailing(call) {
		if i > 0 {
			args.WriteString(", ")
		}
		value := l.defaultValue(d, call.Rparen)
		if i == 0 && l.mode == Editor {
			value = "(" + value + ")" // gopls completes nothing next to a literal
		}
		args.WriteString(value)
	}
	at := l.offset(call.Rparen)
	if l.mode == Editor {
		return append(mark(at), gen(args.String(), at)...) // where the next argument goes
	}
	return gen(args.String()+end, at)
}

// hasComma reports whether there is a comma from from to to, which has nothing
// else but comments.
func (l *lowerer) hasComma(from, to token.Pos) bool {
	return HasComma(string(l.Src[l.offset(from):l.offset(to)]))
}

// HasComma reports whether text, some code that has nothing else but comments, has a
// comma.
func HasComma(text string) bool {
	for {
		text = strings.TrimLeft(text, " \t\r\n")
		switch {
		case strings.HasPrefix(text, ","):
			return true
		case strings.HasPrefix(text, "//"):
			_, text, _ = strings.Cut(text, "\n")
		case strings.HasPrefix(text, "/*"):
			_, text, _ = strings.Cut(text, "*/")
		default:
			return false
		}
	}
}

// defaultValue returns the code for a default value at pos. It is the one that
// the declaration has, if it can mean the same there, and otherwise a literal.
// In an Editor translation it is a literal, since names there would be uses of
// them that the source does not have.
func (l *lowerer) defaultValue(d *types.DefaultValue, pos token.Pos) string {
	if d.Expr == nil {
		l.failed()
		return "nil"
	}
	if d.Value == nil || l.mode != Editor && !l.isOld() {
		if text, ok := l.constantText(d, d.Expr, pos); ok {
			return text
		}
	}
	if d.Value != nil {
		return l.literal(d, pos)
	}
	if id, ok := ast.Unparen(d.Expr).(*ast.Ident); !ok || id.Name != "nil" {
		l.failed()
		return "nil"
	}
	l.problem(&lowerError{pos, "the default value of " + d.Param.Name() + " is nil, which has another meaning here: rename what hides it"})
	return "nil"
}

// isOld reports whether the package is for a version of Go that does not have all the
// constant expressions: those of the default values of other modules can be newer.
func (l *lowerer) isOld() bool {
	v := l.types.Pkg.GoVersion()
	return v != "" && version.Compare(v, "go1.13") < 0
}

// constantText returns the code for e, a part of a default value, at pos, if it
// is simple and the code there can use what it names.
func (l *lowerer) constantText(d *types.DefaultValue, e ast.Expr, pos token.Pos) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Value, !strings.Contains(e.Value, "\n")
	case *ast.Ident:
		obj := d.Lookup(e.Name)
		if _, ok := obj.(*types.Var); obj == nil || ok { // len(v) uses v for go, which can be a cycle
			return "", false
		}
		return l.objectName(obj, pos)
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if pkg, ok := d.Lookup(x.Name).(*types.PkgName); ok {
				obj := pkg.Imported().Scope().Lookup(e.Sel.Name)
				if _, ok := obj.(*types.Var); obj == nil || ok {
					return "", false
				}
				return l.objectName(obj, pos)
			}
		}
		if v := variantIn(d, e); v != nil {
			return l.objectName(v.Obj(), pos)
		}
	case *ast.ParenExpr:
		x, ok := l.constantText(d, e.X, pos)
		return "(" + x + ")", ok
	case *ast.UnaryExpr:
		x, ok := l.constantText(d, e.X, pos)
		if strings.HasPrefix(x, e.Op.String()) { // "--" is another operator
			x = " " + x
		}
		return e.Op.String() + x, ok
	case *ast.BinaryExpr:
		x, ok := l.constantText(d, e.X, pos)
		if !ok {
			return "", false
		}
		y, ok := l.constantText(d, e.Y, pos)
		return x + " " + e.Op.String() + " " + y, ok
	case *ast.CallExpr:
		if len(e.Args) == 1 { // a conversion, or a function such as len
			fun, ok := l.constantText(d, e.Fun, pos)
			if !ok {
				return "", false
			}
			arg, ok := l.constantText(d, e.Args[0], pos)
			return fun + "(" + arg + ")", ok
		}
	}
	return "", false
}

// variantIn returns the variant of an enum that e, a part of a default value,
// denotes, or nil.
func variantIn(d *types.DefaultValue, e *ast.SelectorExpr) *types.Variant {
	var obj types.Object
	switch x := e.X.(type) {
	case *ast.Ident:
		obj = d.Lookup(x.Name)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if pkg, ok := d.Lookup(id.Name).(*types.PkgName); ok {
				obj = pkg.Imported().Scope().Lookup(x.Sel.Name)
			}
		}
	}
	if t, ok := obj.(*types.TypeName); ok {
		if enum := types.EnumOf(t.Type()); enum != nil {
			return enum.Variant(e.Sel.Name)
		}
	}
	return nil
}

// objectName returns the code that denotes obj at pos, if there is one. It only
// adds an import for a package of the standard library.
func (l *lowerer) objectName(obj types.Object, pos token.Pos) (string, bool) {
	pkg := obj.Pkg()
	if pkg != nil && pkg != l.types.Pkg {
		if !obj.Exported() {
			return "", false
		}
		if name, _ := l.importedAs(pkg.Path(), pos); name == "" && !l.importsNames(pkg.Path()) {
			first, _, _ := strings.Cut(pkg.Path(), "/")
			if pkg.Path() == "unsafe" || strings.Contains(first, ".") {
				return "", false
			}
		}
	}
	n := &typeNamer{l: l, pos: pos}
	if n.object(obj); n.hidden || n.problem != "" {
		return "", false
	}
	if pkg != nil {
		if name := n.qualifier(pkg); name != "" {
			return name + "." + obj.Name(), true
		}
	}
	return obj.Name(), true
}

// literal returns the code for the value of d, with names only if it has to.
func (l *lowerer) literal(d *types.DefaultValue, pos token.Pos) string {
	// In a variable of an interface type, the type of the value is the one that
	// the literal has by itself.
	_, isIface := d.Param.Type().Underlying().(*types.Interface)
	basic, _ := d.Type.Underlying().(*types.Basic)
	switch {
	case basic == nil: // an error
		return "nil"
	case basic.Info()&types.IsBoolean != 0:
		value := constant.BoolVal(d.Value)
		text := strconv.FormatBool(value)
		if l.lookup(text, pos) == types.Universe.Lookup(text) {
			return text
		}
		return map[bool]string{true: "0 == 0", false: "0 != 0"}[value]
	case basic.Info()&types.IsString != 0:
		return strconv.Quote(constant.StringVal(d.Value))
	case basic.Info()&types.IsInteger != 0:
		v, _ := constant.Int64Val(constant.ToInt(d.Value))
		if isIface && basic.Kind() == types.Int32 {
			if r := rune(v); r >= 0 && strconv.QuoteRune(r) != strconv.QuoteRune('\uFFFD') {
				return strconv.QuoteRune(r)
			}
			return `'\x00' + ` + strconv.FormatInt(v, 10)
		}
		return constant.ToInt(d.Value).ExactString()
	case basic.Info()&types.IsComplex != 0:
		im := floatText(constant.Imag(d.Value))
		if !strings.HasPrefix(im, "-") {
			im = "+" + im
		}
		return "(" + floatText(constant.Real(d.Value)) + im + "i)"
	}
	text := floatText(d.Value)
	if isIface && !strings.ContainsAny(text, ".e") {
		text += ".0"
	}
	return text
}

func floatText(v constant.Value) string {
	f, _ := constant.Float64Val(v)
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// commentEnd returns the end of the comment at the end of the line of pos, if there is
// nothing else from there, or else pos.
func (l *lowerer) commentEnd(pos token.Pos) token.Pos {
	line, _, _ := strings.Cut(string(l.Src[l.offset(pos):]), "\n")
	text := strings.TrimSpace(line)
	if strings.HasPrefix(text, "//") || strings.HasPrefix(text, "/*") && strings.Index(text, "*/") == len(text)-2 {
		return pos + token.Pos(len(strings.TrimRight(line, "\r")))
	}
	return pos
}

// keepDefaults writes, after the declaration d, a use of the default values of its
// parameters or fields, for which the code has no place any more. The necessary ones
// are those that use a package that nothing else in the file does, since it would be
// an error to import it. The editor needs them all, to know what is in them.
func (l *lowerer) keepDefaults(d ast.Decl) {
	fn, _ := d.(*ast.FuncDecl)
	if fn != nil && (fn.Body == nil || l.lacks(d.End()-1, '}')) && l.mode == Editor { // an error
		return
	}
	for _, f := range l.defaults.used[d] {
		value := f.Default.Value
		if !l.keeps(value) {
			continue
		}
		l.nextDecl(d.End())
		typed := l.mode == Editor && !hasTypeParams(d)
		if fn != nil && typed {
			obj, ok := l.types.Info.Defs[fn.Name].(*types.Func)
			typed = ok && obj.Signature().TypeParams() == nil && obj.Signature().RecvTypeParams() == nil
		}
		l.keepDefault(f, d.End(), typed)
	}
}

// keeps reports whether the code needs a use of value, a default value.
func (l *lowerer) keeps(value ast.Expr) bool {
	if l.mode == Editor {
		return !l.canonical && !l.changes[value] // the second one is an error
	}
	return l.onlyThere(value)
}

// keepDefault writes a declaration that uses the default value of f. typed tells that
// it can have the type of f.
func (l *lowerer) keepDefault(f *ast.Field, pos token.Pos, typed bool) {
	value := f.Default.Value
	if l.mode == Editor {
		l.gen("var _ ", f.Type.Pos())
		if typed { // the editor knows better what can be there
			l.add(l.source(f.Type.Pos(), f.Type.End()).repeat())
		}
		if _, bad := value.(*ast.BadExpr); bad {
			l.gen(" ", f.Default.Assign)
			l.copy(f.Default.Assign, value.Pos())
			l.gen(" _", value.Pos())
			return
		}
		l.gen(" = ", f.Default.Assign)
	} else {
		l.gen("const _ = ", pos)
	}
	l.copy(value.Pos(), value.End())
}

// hasTypeParams reports whether d declares a type with type parameters.
func hasTypeParams(d ast.Decl) bool {
	if d, ok := d.(*ast.GenDecl); ok {
		for _, s := range d.Specs {
			if s, ok := s.(*ast.TypeSpec); ok && s.TypeParams != nil {
				return true
			}
		}
	}
	return false
}
