package types

import (
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the patterns for a text, which are strings with values inside: each
// value is a variable that takes a part of the text, up to the first place where what the
// pattern has after it is. The last one takes all that is left, but for the end of the pattern.

// A Reading is how a part of a text is read as a value of the type that a pattern says.
type Reading int

const (
	NoReading     Reading = iota // there is none
	AsString                     // it is the text
	AsInt                        // strconv.Atoi or strconv.ParseInt
	AsUint                       // strconv.ParseUint
	AsFloat                      // strconv.ParseFloat
	AsBool                       // strconv.ParseBool
	AsDuration                   // time.ParseDuration
	WithUnmarshal                // the method UnmarshalText of a pointer to it
)

// ReadingOf returns how a part of a text is read as a value of type T.
func ReadingOf(T Type) Reading {
	if !isValid(T) || isTypeParam(T) || IsInterface(T) {
		return NoReading
	}
	if _, isPointer := T.Underlying().(*Pointer); isPointer {
		return NoReading // the one that it has is nil
	}
	if isUnmarshaler(T) {
		return WithUnmarshal
	}
	if EnumOf(T) != nil {
		return NoReading // its number says nothing in a text
	}
	if n, ok := Unalias(T).(*Named); ok && n.obj.pkg != nil && n.obj.pkg.path == "time" && n.obj.name == "Duration" {
		return AsDuration
	}
	b, ok := T.Underlying().(*Basic)
	if !ok {
		return NoReading
	}
	switch info := b.Info(); {
	case info&IsString != 0:
		return AsString
	case info&IsUnsigned != 0:
		return AsUint
	case info&IsInteger != 0:
		return AsInt
	case info&IsFloat != 0:
		return AsFloat
	case info&IsBoolean != 0:
		return AsBool
	}
	return NoReading
}

// isUnmarshaler reports whether a pointer to T has the method of encoding.TextUnmarshaler, and a
// new T can use it.
func isUnmarshaler(T Type) bool {
	f := unmarshalText(T)
	return f != nil && !isOfNil(T, f)
}

// isOfNil reports whether f, a method of T, is that of a pointer or an interface that T has
// embedded, which is nil in a new T.
func isOfNil(T Type, f *Func) bool {
	_, _, indirect := LookupFieldOrMethod(T, true, nil, f.name)
	return indirect || IsInterface(f.Signature().Recv().Type())
}

// unmarshalText returns the method UnmarshalText of a pointer to T, if it is that of
// encoding.TextUnmarshaler, or nil.
func unmarshalText(T Type) *Func {
	obj, _, _ := LookupFieldOrMethod(T, true, nil, "UnmarshalText")
	f, ok := obj.(*Func)
	if !ok {
		return nil
	}
	sig := f.Signature()
	if !sig.Variadic() && sig.Params().Len() == 1 && Identical(sig.Params().At(0).Type(), NewSlice(universeByte)) &&
		sig.Results().Len() == 1 && Identical(sig.Results().At(0).Type(), universeError) {
		return f
	}
	return nil
}

// A textValues is what a pattern for a text has: the texts before each one of its variables and
// after the last one, and the type of each variable, or nil if it takes any text.
type textValues struct {
	texts []string
	types []Type
}

// isTextPattern reports whether p is the pattern for a text.
func isTextPattern(p ast.Expr) bool {
	s, ok := p.(*ast.StringExpr)
	return ok && s.Pattern
}

// textPattern checks the pattern p for x, a text.
func (m *matcher) textPattern(p *ast.StringExpr, x *subject) *values {
	check := m.check
	if len(p.Values) == 0 { // a constant
		v := &operand{mode_: constant_, expr: p, typ_: Typ[UntypedString], val: constant.MakeString(p.TextBefore(0))}
		vals := m.constant(p, v, x)
		if v.isValid() {
			check.recordTypeAndValue(p, constant_, Default(v.typ()), v.val)
		}
		return vals
	}

	valid := x.valid
	asks := AnyPattern
	if valid && x.isInterface() {
		asks, valid = m.asks(p, Typ[String], x)
	} else if valid && !m.isText(p, x) {
		valid = false
	}
	text := &textValues{texts: []string{p.TextBefore(0)}}
	for i, v := range p.Values {
		after := p.TextBefore(i + 1)
		text.texts = append(text.texts, after)
		if next := i + 1; after == "" && next < len(p.Values) && v.Rbrace.IsValid() {
			check.errorf(atPos(p.Values[next].Lbrace), InvalidPattern, "there is no text between two values of the pattern, so nothing says where the first one ends: %s", ast.Expr(p))
			valid = false
		}
		typ, ok := m.textPart(v.X)
		valid = valid && ok
		if ReadingOf(typ) == AsString {
			typ = nil
		}
		text.types = append(text.types, typ)
	}
	if !valid {
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: TextPattern, Asks: asks})
	return asking(asks, p, Typ[String], &values{expr: p, kind: TextPattern, text: text})
}

// isText reports whether x, which has the pattern p, is a text. If not, it reports the error.
func (m *matcher) isText(p *ast.StringExpr, x *subject) bool {
	check := m.check
	if x.enum == nil {
		if u, _ := commonUnder(x.typ(), nil); u != nil && allBasic(u, IsString) {
			return true
		}
	}
	advice := ""
	if x.isError() && x.unnamed {
		advice = ": its text is that of its method Error"
	} else if x.isError() {
		advice = ": its text is that of " + ExprString(x.expr) + ".Error()"
	}
	check.errorf(p, InvalidPattern, "this is a pattern for a string, but %s has type %s%s", x.expr, x.typ(), advice)
	return false
}

// textPart checks e, a value of a pattern for a text, which is a variable, and returns its
// type. It reports whether it has no errors.
func (m *matcher) textPart(e ast.Expr) (Type, bool) {
	check := m.check
	switch e := e.(type) {
	case *ast.BadExpr:
		return Typ[Invalid], false

	case *ast.Ident:
		_, isType := check.lookup(e.Name).(*TypeName)
		if check.isPredeclaredType(e) || isType && token.IsExported(e.Name) {
			m.needsName(e)
			m.wrongVariable(e)
			return Typ[Invalid], false
		}
		return Typ[String], m.variable(e, e, Typ[String], true) != nil

	case *ast.PatternVar:
		T := check.varType(e.Type)
		valid := isValid(T)
		if valid && ReadingOf(T) == NoReading {
			valid = false
			check.errorf(e.Type, InvalidPattern, "%s cannot be read from a text%s", T, check.whyNoReading(T))
		}
		return T, m.variable(e, e.Name, T, valid) != nil && valid
	}
	check.use(e)
	check.errorf(e, InvalidPattern, "%s is not a variable, and a value in a pattern is one that takes a part of the text, as in {id} or {id int}", e)
	return Typ[Invalid], false
}

// whyNoReading returns why a text cannot be read as a value of type T, for an error.
func (check *Checker) whyNoReading(T Type) string {
	switch enum := EnumOf(T); {
	case enum != nil && !enum.HasData():
		return check.sprintf(": the enum needs the attribute json, @[json] enum %s", enum.obj.name)
	case isTypeParam(T):
		return ": it could be any type"
	case IsInterface(T):
		return ""
	}
	if ptr, ok := T.Underlying().(*Pointer); ok && ReadingOf(ptr.base) != NoReading {
		return check.sprintf(", but %s can", ptr.base)
	}
	if f := unmarshalText(T); f != nil {
		return check.sprintf(": the method UnmarshalText of *%s is that of something embedded that is nil in a new %s", T, T)
	}
	is := "it is not a string, a number or a boolean"
	if isComplex(T) {
		is = "it is a complex number"
	}
	return check.sprintf(": %s, and *%s has no method UnmarshalText([]byte) error", is, T)
}

// any reports whether v has all the texts.
func (v *textValues) any() bool {
	return len(v.types) == 1 && v.types[0] == nil && v.texts[0] == "" && v.texts[1] == ""
}

// has reports whether s has the pattern of v, as far as goty can know it.
func (v *textValues) has(s string) bool {
	last := len(v.types)
	s, ok := strings.CutPrefix(s, v.texts[0])
	for i, typ := range v.types {
		part := s
		if !ok {
			return false
		}
		if i == last-1 {
			part, ok = strings.CutSuffix(s, v.texts[last])
		} else {
			part, s, ok = strings.Cut(s, v.texts[i+1])
		}
		if !ok || typ != nil && !canRead(part, typ) {
			return false
		}
	}
	return true
}

// canRead reports whether s can be read as a value of type T. It is false if only the program
// can tell it.
func canRead(s string, T Type) bool {
	size := func() int {
		switch T.Underlying().(*Basic).kind {
		case Int8, Uint8:
			return 8
		case Int16, Uint16:
			return 16
		case Int32, Uint32, Float32, Int, Uint, Uintptr: // at least
			return 32
		}
		return 64
	}
	var err error
	switch ReadingOf(T) {
	case AsInt:
		_, err = strconv.ParseInt(s, 10, size())
	case AsUint:
		_, err = strconv.ParseUint(s, 10, size())
	case AsFloat:
		_, err = strconv.ParseFloat(s, size())
	case AsBool:
		_, err = strconv.ParseBool(s)
	case AsDuration:
		_, err = time.ParseDuration(s)
	case WithUnmarshal:
		return false
	}
	return err == nil
}

// have reports whether v has all the texts of w, as far as goty can know it.
func (v *textValues) have(w *textValues) bool {
	if len(v.types) == 1 && v.types[0] == nil {
		return strings.HasPrefix(w.texts[0], v.texts[0]) && strings.HasSuffix(w.texts[len(w.types)], v.texts[1])
	}
	return slices.Equal(v.texts, w.texts) && slices.EqualFunc(v.types, w.types, func(T, U Type) bool {
		return T == nil || U != nil && Identical(T, U)
	})
}
