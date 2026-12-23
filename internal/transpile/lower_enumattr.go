package transpile

import (
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// The methods that an enum without data has without declaring them. All of them have
// String, unless the package declares it. With attributes, there are more:
//
//	@[flag, json]
//	enum Perm { Read, Write }
//
//	type Perm int
//
//	const (
//		PermRead Perm = 1 << iota
//		PermWrite
//	)
//
//	func (p Perm) String() string { ... }                 // Read|Write
//	func (p Perm) Has(flags Perm) bool { return p&flags == flags }
//	func (p Perm) MarshalText() ([]byte, error) { ... }   // Read|Write
//	func (p *Perm) UnmarshalText(text []byte) error { ... }
//
// And with @[sql], which cannot be with flag, for the text that a value is in a database:
//
//	func (l Level) Value() (driver.Value, error) { ... }
//	func (l *Level) Scan(src any) error { ... }

// flagValue returns the code for the value of v, the variant at i, of an enum whose
// variants are flags: 1 << iota, unless others before it have values.
func (l *lowerer) flagValue(d *ast.EnumDecl, enum *types.Enum, i int, v *ast.Variant) string {
	iota := l.predeclared("iota", d.Name)
	bit := i
	if known := enum.Variant(v.Name.Name); known != nil && known.Decl() == v {
		if val := known.Obj().(*types.Const).Val(); val.Kind() == constant.Int {
			bit = constant.BitLen(val) - 1
		}
	}
	switch {
	case bit < i:
		return "1 << (" + iota + " - " + strconv.Itoa(i-bit) + ")"
	case bit > i:
		return "1 << (" + iota + " + " + strconv.Itoa(bit-i) + ")"
	}
	return "1 << " + iota
}

// An enumWriter writes the methods of an enum without data.
type enumWriter struct {
	l    *lowerer
	d    *ast.EnumDecl
	enum *types.Enum
	name string   // of its type
	pkgs []string // the names of the packages that the methods use
}

// givenMethods writes the methods that the enum gives its type.
func (l *lowerer) givenMethods(d *ast.EnumDecl, enum *types.Enum) {
	w := &enumWriter{l: l, d: d, enum: enum, name: d.Name.Name}
	for _, m := range []struct {
		name  string
		write func()
	}{
		{"String", w.stringer},
		{"Has", w.has},
		{"MarshalText", w.marshal},
		{"UnmarshalText", w.unmarshal},
		{"Value", w.value},
		{"Scan", w.scan},
	} {
		if enum.Gives(m.name) {
			l.nextDecl(d.End())
			w.pkgs = nil
			m.write()
		}
	}
}

// pkg returns the name of the package at path in the file, where a method uses it. It
// has to be there before local.
func (w *enumWriter) pkg(path string) string {
	name := w.l.importName(path, path[strings.LastIndexByte(path, '/')+1:], token.NoPos)
	w.pkgs = append(w.pkgs, name)
	return name
}

// local returns the name of something in a method: name, unless it is that of the enum
// or of a package that the method uses. No constant of the enum has such a name, since
// they have an upper case letter.
func (w *enumWriter) local(name string) string {
	for name == w.name || slices.Contains(w.pkgs, name) {
		name += "_"
	}
	return name
}

// recv returns the name of the receiver of a method.
func (w *enumWriter) recv() string {
	name := strings.ToLower(w.name[:firstLen(w.name)])
	if !unicode.IsLetter([]rune(name)[0]) {
		name = w.l.prefix() + "1"
	}
	return w.local(name)
}

// method writes a method, with the code of its body.
func (w *enumWriter) method(pointer bool, signature, body string) {
	star := ""
	if pointer {
		star = "*"
	}
	w.l.gen("func ("+w.recv()+" "+star+w.name+") "+signature+" { "+body+" }", w.d.End())
}

func (w *enumWriter) predeclared(name string) string { return w.l.predeclared(name, w.d.Name) }

// stringer writes the String method.
func (w *enumWriter) stringer() {
	strconvName, stringsName := w.pkg("strconv"), ""
	if w.enum.IsFlag() {
		stringsName = w.pkg("strings")
	}
	// number returns the code for a value that is not a variant.
	number := func(x string) string {
		text := ""
		switch b, ok := w.enum.Obj().Type().Underlying().(*types.Basic); {
		case ok && b.Info()&types.IsUnsigned != 0:
			text = ".FormatUint(" + w.predeclared("uint64") + "(" + x + "), 10)"
		case ok && b.Kind() == types.Int:
			text = ".Itoa(" + w.predeclared("int") + "(" + x + "))"
		default:
			text = ".FormatInt(" + w.predeclared("int64") + "(" + x + "), 10)"
		}
		return strconv.Quote(w.name+"(") + " + " + strconvName + text + ` + ")"`
	}
	if !w.enum.IsFlag() {
		w.method(false, "String() "+w.predeclared("string"), w.cases(w.enum.Variants(), (*types.Variant).Name, "return %s")+"return "+number(w.recv()))
		return
	}
	list, rest := w.local("names"), w.local("rest")
	header := "if " + rest + " := " + w.rest() + "; " + rest + " != 0"
	if !slices.ContainsFunc(w.enum.Variants(), (*types.Variant).IsZero) {
		header += " || " + w.recv() + " == 0"
	}
	w.method(false, "String() "+w.predeclared("string"), w.cases(w.several(), (*types.Variant).Name, "return %s")+w.collect(list, (*types.Variant).Name)+
		header+" { "+list+" = "+w.predeclared("append")+"("+list+", "+number(rest)+") }; return "+stringsName+`.Join(`+list+`, "|")`)
}

// cases returns the code that does one thing for each one of the variants in list: do,
// with its name between quotes, which is what name returns.
func (w *enumWriter) cases(list []*types.Variant, name func(*types.Variant) string, do string) string {
	code := func(v *types.Variant) string { return strings.Replace(do, "%s", strconv.Quote(name(v)), 1) }
	switch {
	case len(list) == 0:
		return ""
	case len(list) == 1 && w.enum.IsFlag():
		return "if " + w.recv() + " == " + list[0].Obj().Name() + " { " + code(list[0]) + " }; "
	}
	var b strings.Builder
	b.WriteString("switch " + w.recv() + " { ")
	for _, v := range list {
		b.WriteString("case " + v.Obj().Name() + ": " + code(v) + "; ")
	}
	b.WriteString("}; ")
	return b.String()
}

// several returns the variants that are not one flag: zero, and those that are more.
func (w *enumWriter) several() []*types.Variant {
	flags := w.enum.Flags()
	return slices.DeleteFunc(slices.Clone(w.enum.Variants()), func(v *types.Variant) bool { return slices.Contains(flags, v) })
}

// collect returns the code that makes list, the names of the flags that the receiver has.
func (w *enumWriter) collect(list string, name func(*types.Variant) string) string {
	var b strings.Builder
	recv := w.recv()
	b.WriteString("var " + list + " []" + w.predeclared("string") + "; ")
	for _, v := range w.enum.Flags() {
		b.WriteString("if " + recv + "&" + v.Obj().Name() + " != 0 { " + list + " = " + w.predeclared("append") + "(" + list + ", " + strconv.Quote(name(v)) + ") }; ")
	}
	return b.String()
}

// rest returns the code for what the receiver has besides the flags.
func (w *enumWriter) rest() string {
	recv := w.recv()
	var names []string
	for _, v := range w.enum.Flags() {
		names = append(names, v.Obj().Name())
	}
	switch len(names) {
	case 0:
		return recv
	case 1:
		return recv + " &^ " + names[0]
	}
	return recv + " &^ (" + strings.Join(names, " | ") + ")"
}

// has writes the method that says whether a value has some flags.
func (w *enumWriter) has() {
	recv, flags := w.recv(), w.local("flags")
	w.method(false, "Has("+flags+" "+w.name+") "+w.predeclared("bool"), "return "+recv+"&"+flags+" == "+flags)
}

// marshal writes the method that gives the text of a value, for JSON and others.
func (w *enumWriter) marshal() {
	fmtName, stringsName := w.pkg("fmt"), ""
	if w.enum.IsFlag() {
		stringsName = w.pkg("strings")
	}
	signature := "MarshalText() ([]" + w.predeclared("byte") + ", " + w.predeclared("error") + ")"
	done := "return []" + w.predeclared("byte") + "(%s), " + w.predeclared("nil")
	fail := func(what, x string) string {
		return "return " + w.predeclared("nil") + ", " + fmtName + ".Errorf(" + strconv.Quote(what) + ", " + x + ")"
	}
	if !w.enum.IsFlag() {
		w.method(false, signature, w.cases(w.enum.Variants(), (*types.Variant).JSON, done)+fail("%d is not a value of "+w.name, w.recv()))
		return
	}
	list, rest := w.local("names"), w.local("rest")
	w.method(false, signature, w.cases(w.several(), (*types.Variant).JSON, done)+
		"if "+rest+" := "+w.rest()+"; "+rest+" != 0 { "+fail(w.name+" has no flag %d", rest)+" }; "+
		w.collect(list, (*types.Variant).JSON)+strings.Replace(done, "%s", stringsName+".Join("+list+`, "|")`, 1))
}

// value writes the method that gives the text of a value, for a database.
func (w *enumWriter) value() {
	fmtName, driverName := w.pkg("fmt"), w.pkg("database/sql/driver")
	null := w.predeclared("nil")
	w.method(false, "Value() ("+driverName+".Value, "+w.predeclared("error")+")",
		w.cases(w.enum.Variants(), (*types.Variant).SQL, "return %s, "+null)+
			"return "+null+", "+fmtName+".Errorf("+strconv.Quote("%d is not a value of "+w.name)+", "+w.recv()+")")
}

// scan writes the method that reads a value from what a database has.
func (w *enumWriter) scan() {
	fmtName := w.pkg("fmt")
	recv, src, text, str, null := w.recv(), w.local("src"), w.local("text"), w.predeclared("string"), w.predeclared("nil")
	fail := func(what, x string) string {
		if x != "" {
			x = ", " + x
		}
		return "return " + fmtName + ".Errorf(" + strconv.Quote(what) + x + ")"
	}
	var b strings.Builder
	b.WriteString("var " + text + " " + str + "; switch " + src + " := " + src + ".(type) { ")
	b.WriteString("case " + str + ": " + text + " = " + src + "; ")
	b.WriteString("case []" + w.predeclared("byte") + ": " + text + " = " + str + "(" + src + "); ")
	b.WriteString("case " + null + ": " + fail("null is not a value of "+w.name, "") + "; ")
	b.WriteString("default: " + fail("cannot read a value of "+w.name+" from type %T", src) + " }; ")
	b.WriteString("switch " + text + " { ")
	for _, v := range w.enum.Variants() {
		b.WriteString("case " + strconv.Quote(v.SQL()) + ": *" + recv + " = " + v.Obj().Name() + "; ")
	}
	b.WriteString("default: " + fail("unknown "+w.name+" %q", text) + " }; return " + null)
	w.method(true, "Scan("+src+" "+w.predeclared("any")+") "+w.predeclared("error"), b.String())
}

// unmarshal writes the method that reads the text of a value.
func (w *enumWriter) unmarshal() {
	fmtName, stringsName := w.pkg("fmt"), ""
	if w.enum.IsFlag() {
		stringsName = w.pkg("strings")
	}
	recv, text, str, null := w.recv(), w.local("text"), w.predeclared("string"), w.predeclared("nil")
	signature := "UnmarshalText(" + text + " []" + w.predeclared("byte") + ") " + w.predeclared("error")
	// read returns the code that does one thing for the variant that each name is.
	read := func(x, do, unknown string) string {
		var b strings.Builder
		b.WriteString("switch " + x + " { ")
		for _, v := range w.enum.Variants() {
			if v.JSON() != "" || !w.enum.IsFlag() { // no flags is the empty text
				b.WriteString("case " + strconv.Quote(v.JSON()) + ": " + do + v.Obj().Name() + "; ")
			}
		}
		b.WriteString("default: return " + fmtName + ".Errorf(" + strconv.Quote("unknown "+w.name+" %q") + ", " + unknown + ") }")
		return b.String()
	}
	if !w.enum.IsFlag() {
		w.method(true, signature, read(str+"("+text+")", "*"+recv+" = ", text)+"; return "+null)
		return
	}
	flags, name := w.local("flags"), w.local("name")
	w.method(true, signature, "var "+flags+" "+w.name+"; if "+w.predeclared("len")+"("+text+") > 0 { for _, "+name+" := range "+stringsName+".Split("+str+"("+text+`), "|") { `+
		read(name, flags+" |= ", name)+" } }; *"+recv+" = "+flags+"; return "+null)
}
