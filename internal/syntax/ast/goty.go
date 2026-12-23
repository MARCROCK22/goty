package ast

import (
	"go/token"
	"strconv"
	"strings"
)

// This file holds the nodes of goty's own syntax. The parser sets File.Goty in
// files that use it.

// An IfExpr node represents an if expression:
//
//	if Init; Cond { Then } else { Else }
type IfExpr struct {
	If      token.Pos // position of "if" keyword
	Init    Stmt      // initialization statement; or nil
	Cond    Expr      // condition
	Then    *Branch
	ElsePos token.Pos // position of "else" keyword; or token.NoPos if it is missing
	Else    Expr      // *Branch, *IfExpr or *BadExpr
}

// A Branch node represents an expression in braces: a branch of an if
// expression.
type Branch struct {
	Lbrace token.Pos // position of "{"
	X      Expr      // the expression; *BadExpr if it is missing
	Rbrace token.Pos // position of "}", if any (may be missing due to syntax error)
}

// A TryExpr node represents a call whose error, if any, is returned by the
// function around it, or a value of type error that it returns if it is not nil:
//
//	X? Context
//
// Before a selector, as in X?.Sel, it can be instead a value that can be nil, and
// Chain is what is not evaluated then: the selector and what follows it in the
// operand. The types tell them apart.
type TryExpr struct {
	X        Expr      // the call, the error, or the value that can be nil
	Question token.Pos // position of "?"
	Context  Expr      // what to say before the error; or nil
	Chain    Expr      // the operand around, which begins with the TryExpr, if a selector follows it; or nil
}

// A GoExpr node represents several calls that run at the same time, each one in its
// goroutine. It has the results of all of them, one after the other:
//
//	go (Call, Call, ...)
type GoExpr struct {
	Go     token.Pos // position of "go"
	Lparen token.Pos
	Calls  []Expr    // each one is a *CallExpr, or an error
	Rparen token.Pos // position of ")", if any (may be missing due to syntax error)
}

// A GoForExpr node represents a loop that runs its body for all the elements at the same time,
// each one in its goroutine. It has the values of the body, in the order of the elements:
//
//	go for Key, Value := range X { ... }
//	go (Limit) for Key, Value := range X { ... }
//
// The body is like that of a function without parameters, which is the one that has it for all
// that looks for functions.
type GoForExpr struct {
	Go         token.Pos   // position of "go"
	Lparen     token.Pos   // position of "(", if there is a limit
	Limit      Expr        // how many elements can be running; or nil
	Rparen     token.Pos   // position of ")", if there is a limit
	For        token.Pos   // position of "for"
	Key, Value Expr        // may be nil
	TokPos     token.Pos   // position of Tok; invalid if Key == nil
	Tok        token.Token // DEFINE, or ILLEGAL if Key == nil; ASSIGN is an error
	Range      token.Pos   // position of "range"
	X          Expr        // value to range over
	Lbrace     token.Pos   // position of "{"
	Body       *LambdaExpr // without parameters nor arrow; X, if it is an expression alone, is between the braces
	Rbrace     token.Pos   // position of "}", if any (may be missing due to syntax error)
}

// A CoalesceExpr node represents a value with another one for when it is
// missing:
//
//	X ?? Y
type CoalesceExpr struct {
	X     Expr
	OpPos token.Pos // position of "??"
	Y     Expr
}

// An IsExpr node represents a condition that asks whether a value is of a variant of
// an enum:
//
//	X is Pattern
//
// The pattern is like those of an Arm, so it can have variables. They are where the
// condition holds: at the right of an && after it, and in what runs if it is true.
// It can be a type too, as X is int: that of the value.
type IsExpr struct {
	X       Expr
	Is      token.Pos // position of "is"
	Pattern Expr      // *BadExpr if it is missing
}

// An InExpr node represents a condition that asks whether a value is one of others:
//
//	X in Y
type InExpr struct {
	X  Expr
	In token.Pos // position of "in"
	Y  Expr      // what has them: a map, a slice or an array; *BadExpr if it is missing
}

// A TupleExpr node represents several values in parentheses: those of a match
// expression, or the patterns for them in an arm:
//
//	(Elts)
//
// There are at least two, unless there is an error.
type TupleExpr struct {
	Lparen token.Pos // position of "("
	Elts   []Expr
	Rparen token.Pos // position of ")", if any (may be missing due to syntax error)
}

// An AssertStmt node represents a condition that has to be true in a test:
//
//	assert Cond, Message
type AssertStmt struct {
	Assert  token.Pos // position of "assert"
	Cond    Expr
	Message Expr // what the test says before anything else if it is false; or nil
}

// A UseStmt node represents a variable whose value is closed at the end of its block:
//
//	use Decl
type UseStmt struct {
	Use  token.Pos // position of "use"
	Decl Stmt      // an *AssignStmt that declares one variable, unless there is an error
}

// A Default is the value of a parameter in the calls that do not say it, or of a
// field in the composite literals that do not:
//
//	Name Type = Value
type Default struct {
	Assign token.Pos // position of "="
	Value  Expr
}

// An Attributes node represents a list of attributes, which say something more of
// what is before or after them:
//
//	@[List]
type Attributes struct {
	At     token.Pos // position of "@["
	List   []*Attribute
	Rbrack token.Pos // position of "]", if any (may be missing due to syntax error)
}

// An Attribute node represents an attribute:
//
//	Name: Value
//	Name: Types
//
// Its name is not a name of the program, so [Walk] does not visit it.
type Attribute struct {
	Name  *Ident
	Colon token.Pos // position of ":"; or token.NoPos
	Value Expr      // or nil
	Types []Expr    // those of the attribute implements

	// The commas after the attribute, or after each one of its types.
	Commas []token.Pos
}

func (a *Attributes) Pos() token.Pos { return a.At }
func (a *Attributes) End() token.Pos {
	switch n := len(a.List); {
	case a.Rbrack.IsValid():
		return a.Rbrack + 1
	case n > 0:
		return a.List[n-1].End()
	}
	return a.At + 2
}

func (a *Attribute) Pos() token.Pos { return a.Name.Pos() }
func (a *Attribute) End() token.Pos {
	switch n := len(a.Types); {
	case a.Value != nil:
		return a.Value.End()
	case n > 0:
		return a.Types[n-1].End()
	}
	return a.Name.End()
}

// Get returns the attribute called name, or nil. a can be nil.
func (a *Attributes) Get(name string) *Attribute {
	if a != nil {
		for _, attr := range a.List {
			if attr.Name.Name == name {
				return attr
			}
		}
	}
	return nil
}

// An ArgName node is the name of the parameter that an argument of a call is for:
//
//	Name: Arg
type ArgName struct {
	Name  *Ident
	Colon token.Pos // position of ":"
}

func (n *ArgName) Pos() token.Pos { return n.Name.Pos() }
func (n *ArgName) End() token.Pos { return n.Colon + 1 }

// ArgName returns the name of the argument i, or nil if it has none.
func (x *CallExpr) ArgName(i int) *ArgName {
	if i < len(x.Names) {
		return x.Names[i]
	}
	return nil
}

// An EnumDecl node represents the declaration of an enum:
//
//	Attrs
//	enum Name[TypeParams] Type { Variants }
//
// If its type is error, its values are errors, and that of each variant is its message.
type EnumDecl struct {
	Doc        *CommentGroup // associated documentation; or nil
	Attrs      *Attributes   // or nil
	Enum       token.Pos     // position of "enum"
	Name       *Ident
	TypeParams *FieldList // type parameters; or nil
	Type       Expr       // underlying type; or nil
	Lbrace     token.Pos  // position of "{"
	Variants   []*Variant
	Rbrace     token.Pos // position of "}", if any (may be missing due to syntax error)
}

// A Variant node represents a variant of an enum:
//
//	Name(Params) = Value Attrs
//
// It has either data or a value, or none of them. A variant of an enum of errors can have
// both: the value is its message, an expression in which the names of the data are variables.
type Variant struct {
	Doc     *CommentGroup // associated documentation; or nil
	Name    *Ident
	Params  *FieldList    // its data; or nil
	Assign  token.Pos     // position of "="; or token.NoPos
	Value   Expr          // or nil
	Attrs   *Attributes   // or nil
	Comment *CommentGroup // line comments; or nil
}

// A MatchExpr node represents a match expression:
//
//	match X { Arms }
type MatchExpr struct {
	Match  token.Pos // position of "match"
	X      Expr
	Lbrace token.Pos // position of "{"
	Arms   []*Arm
	Rbrace token.Pos // position of "}", if any (may be missing due to syntax error)
}

// An Arm node represents an arm of a match expression:
//
//	Patterns if Guard => X
//
// A variant with data is a CallExpr, whose arguments are patterns too. A variable
// with its type is a PatternVar: one of those arguments, or in parentheses if it
// is for the value.
type Arm struct {
	Patterns []Expr
	If       token.Pos  // position of "if"; or token.NoPos
	Guard    Expr       // or nil
	Arrow    token.Pos  // position of "=>"; or token.NoPos if it is missing
	X        Expr       // the value; or nil if it is a block
	Body     *BlockStmt // the block, or one without braces with only a statement: see Stmt; or nil
}

// Stmt returns the statement of an arm that has one without braces, as n++, or nil. It is in
// Body too, whose position is that of the statement.
func (a *Arm) Stmt() Stmt {
	if a.Body == nil || a.Body.Rbrace.IsValid() || len(a.Body.List) != 1 || a.Body.List[0].Pos() != a.Body.Lbrace {
		return nil
	}
	return a.Body.List[0]
}

// A PatternVar node represents a variable of a pattern with its type:
//
//	Name Type
type PatternVar struct {
	Name *Ident
	Type Expr // also of the names alone before it, as in w, h float64
}

// A ListPattern node represents a pattern for a slice or an array:
//
//	[Elts]
//
// The elements are patterns, and one of them can be a RestPattern. A pattern for a
// struct is a CompositeLit, whose elements are a KeyValueExpr each: the name of a field
// and its pattern.
type ListPattern struct {
	Lbrack token.Pos // position of "["
	Elts   []Expr
	Rbrack token.Pos // position of "]", if any (may be missing due to syntax error)
}

// A RestPattern node represents any number of elements in a ListPattern:
//
//	...Name Type
type RestPattern struct {
	Dots token.Pos // position of "..."
	Name *Ident    // the variable with them; or nil
	Type Expr      // that of the variable; or nil
}

// A LambdaExpr node represents a short function literal:
//
//	Params Results => X
//	Params Results => Body
//
// The parameters have names. All of them have a type or none has, so that the
// Type of the fields is nil. There can only be results if they have.
//
// It is also the body of a GoForExpr, which has no parameters nor arrow in the source.
type LambdaExpr struct {
	Params  *FieldList // without Opening and Closing if it is a name alone
	Results *FieldList // or nil if it does not say them
	Arrow   token.Pos  // position of "=>"
	X       Expr       // the value; or nil if it is a block
	Body    *BlockStmt // the block; or nil
}

// A StringExpr node represents a string with values inside:
//
//	$"text {X:Format} text"
//
// or the same between back quotes or """. In a pattern, it is for a text that is like it, and each
// value is a variable that takes a part: a name, or a PatternVar without parentheses.
type StringExpr struct {
	Dollar  token.Pos // position of "$"
	Values  []*StringValue
	Text    string // all of it, as it is in the source
	Block   *Block // its lines, if it is between """, or nil
	Pattern bool   // it is a pattern
}

// A StringValue is a value in the braces of a [StringExpr]. It is not a node.
type StringValue struct {
	Lbrace token.Pos // position of "{"
	X      Expr      // the value; *BadExpr if it is missing
	Colon  token.Pos // position of ":"; or token.NoPos if it has no format
	Format string    // what is after the colon, as after the "%" of package fmt, or "?" or "$"
	Rbrace token.Pos // position of "}", if any (may be missing due to syntax error)
}

// IsRaw reports whether the string is between back quotes or """, and so it has no escapes.
func (x *StringExpr) IsRaw() bool { return x.Block != nil || len(x.Text) > 1 && x.Text[1] == '`' }

// InLine returns x, a string between """, as one between single quotes, whose text is in one
// line. value returns the code of each value.
func (x *StringExpr) InLine(value func(Expr) string) string {
	var b strings.Builder
	b.WriteString(`$"`)
	for i := range len(x.Values) + 1 {
		text := strconv.Quote(x.TextBefore(i))
		b.WriteString(strings.NewReplacer("{", "{{", "}", "}}").Replace(text[1 : len(text)-1]))
		if i < len(x.Values) {
			v := x.Values[i]
			b.WriteString("{" + value(v.X))
			if v.Colon.IsValid() {
				b.WriteString(":" + v.Format)
			}
			b.WriteByte('}')
		}
	}
	return b.String() + `"`
}

// TextBefore returns the text that x has before its value i, or after the last one if i is
// their number, without escapes.
func (x *StringExpr) TextBefore(i int) string {
	from, to := x.Dollar+2, x.End()-1
	if i > 0 {
		if from = x.Values[i-1].Rbrace + 1; !x.Values[i-1].Rbrace.IsValid() {
			return "" // there is a syntax error
		}
	}
	if i < len(x.Values) {
		to = x.Values[i].Lbrace
	}
	if x.Block != nil && i == len(x.Values) {
		to = x.Dollar + token.Pos(x.Block.Close)
	}
	if from >= to {
		return ""
	}
	text := x.Text[from-x.Dollar : to-x.Dollar]
	var b strings.Builder
	for len(text) > 0 {
		if x.Block != nil {
			off := int(to-x.Dollar) - len(text)
			if skip := x.Block.Skip(off) - off; skip > 0 {
				text = text[min(skip, len(text)):]
				continue
			}
		}
		n := 1
		switch c := text[0]; {
		case (c == '{' || c == '}') && len(text) > 1 && text[1] == c:
			b.WriteByte(c)
			n = 2
		case c == '\\' && !x.IsRaw():
			value, multibyte, rest, err := strconv.UnquoteChar(text, '"')
			if err != nil { // a syntax error too
				b.WriteByte(c)
				break
			}
			if multibyte {
				b.WriteRune(value)
			} else {
				b.WriteByte(byte(value))
			}
			n = len(text) - len(rest)
		case c == '\r' && x.IsRaw():
		default:
			b.WriteByte(c)
		}
		text = text[n:]
	}
	return b.String()
}

// IsArg reports whether the value is an argument of a query of SQL, with the format "?" or
// "$", and not a part of the text.
func (v *StringValue) IsArg() bool { return v.Format == "?" || v.Format == "$" }

// Verb returns the verb that gives the value its format in those of package fmt,
// such as %.2f. It reports false if the format is not valid, or is that of an argument.
func (v *StringValue) Verb() (verb string, ok bool) {
	if !v.Colon.IsValid() {
		return "%v", true
	}
	verb = "%" + v.Format
	rest := strings.TrimLeft(v.Format, "+-# 0")
	rest = strings.TrimLeft(rest, "0123456789")
	if after, found := strings.CutPrefix(rest, "."); found {
		rest = strings.TrimLeft(after, "0123456789")
	}
	switch {
	case v.Format == "" || len(rest) > 1:
		return "", false
	case rest == "":
		return verb + "v", true
	}
	return verb, 'a' <= rest[0] && rest[0] <= 'z' || 'A' <= rest[0] && rest[0] <= 'Z'
}

func (x *IfExpr) Pos() token.Pos  { return x.If }
func (x *Branch) Pos() token.Pos  { return x.Lbrace }
func (x *TryExpr) Pos() token.Pos { return x.X.Pos() }
func (x *GoExpr) Pos() token.Pos  { return x.Go }

func (x *GoForExpr) Pos() token.Pos { return x.Go }

func (x *CoalesceExpr) Pos() token.Pos { return x.X.Pos() }
func (x *IsExpr) Pos() token.Pos       { return x.X.Pos() }
func (x *InExpr) Pos() token.Pos       { return x.X.Pos() }
func (x *TupleExpr) Pos() token.Pos    { return x.Lparen }

func (s *AssertStmt) Pos() token.Pos { return s.Assert }
func (s *UseStmt) Pos() token.Pos    { return s.Use }

func (d *EnumDecl) Pos() token.Pos {
	if d.Attrs != nil {
		return d.Attrs.Pos()
	}
	return d.Enum
}
func (v *Variant) Pos() token.Pos   { return v.Name.Pos() }
func (x *MatchExpr) Pos() token.Pos { return x.Match }
func (a *Arm) Pos() token.Pos       { return a.Patterns[0].Pos() }

func (x *PatternVar) Pos() token.Pos  { return x.Name.Pos() }
func (x *ListPattern) Pos() token.Pos { return x.Lbrack }
func (x *RestPattern) Pos() token.Pos { return x.Dots }
func (x *LambdaExpr) Pos() token.Pos {
	switch {
	case x.Arrow.IsValid():
		return x.Params.Pos()
	case x.Body != nil:
		return x.Body.Pos()
	}
	return x.X.Pos()
}
func (x *StringExpr) Pos() token.Pos { return x.Dollar }

func (x *IfExpr) End() token.Pos { return x.Else.End() }
func (x *Branch) End() token.Pos {
	if x.Rbrace.IsValid() {
		return x.Rbrace + 1
	}
	return x.X.End()
}
func (x *TryExpr) End() token.Pos {
	if x.Context != nil {
		return x.Context.End()
	}
	return x.Question + 1
}
func (x *GoExpr) End() token.Pos {
	if x.Rparen.IsValid() {
		return x.Rparen + 1
	}
	if n := len(x.Calls); n > 0 {
		return x.Calls[n-1].End()
	}
	return x.Lparen + 1
}
func (x *GoForExpr) End() token.Pos {
	if x.Rbrace.IsValid() {
		return x.Rbrace + 1
	}
	return x.Body.End()
}
func (x *CoalesceExpr) End() token.Pos { return x.Y.End() }
func (x *IsExpr) End() token.Pos       { return x.Pattern.End() }
func (x *InExpr) End() token.Pos       { return x.Y.End() }
func (x *TupleExpr) End() token.Pos {
	if x.Rparen.IsValid() {
		return x.Rparen + 1
	}
	if n := len(x.Elts); n > 0 {
		return x.Elts[n-1].End()
	}
	return x.Lparen + 1
}
func (s *AssertStmt) End() token.Pos {
	if s.Message != nil {
		return s.Message.End()
	}
	return s.Cond.End()
}
func (s *UseStmt) End() token.Pos { return s.Decl.End() }
func (d *EnumDecl) End() token.Pos {
	switch n := len(d.Variants); {
	case d.Rbrace.IsValid():
		return d.Rbrace + 1
	case n > 0:
		return d.Variants[n-1].End()
	case d.Lbrace.IsValid():
		return d.Lbrace + 1
	case d.Type != nil:
		return d.Type.End()
	case d.TypeParams != nil:
		return d.TypeParams.End()
	}
	return d.Name.End()
}
func (v *Variant) End() token.Pos {
	switch {
	case v.Attrs != nil:
		return v.Attrs.End()
	case v.Value != nil:
		return v.Value.End()
	case v.Params != nil:
		return v.Params.End()
	}
	return v.Name.End()
}
func (x *MatchExpr) End() token.Pos {
	switch n := len(x.Arms); {
	case x.Rbrace.IsValid():
		return x.Rbrace + 1
	case n > 0:
		return x.Arms[n-1].End()
	case x.Lbrace.IsValid():
		return x.Lbrace + 1
	}
	return x.X.End()
}
func (a *Arm) End() token.Pos {
	if a.Body != nil {
		return a.Body.End()
	}
	return a.X.End()
}

func (x *StringExpr) End() token.Pos { return x.Dollar + token.Pos(len(x.Text)) }
func (x *PatternVar) End() token.Pos { return x.Type.End() }
func (x *ListPattern) End() token.Pos {
	if x.Rbrack.IsValid() {
		return x.Rbrack + 1
	}
	if n := len(x.Elts); n > 0 {
		return x.Elts[n-1].End()
	}
	return x.Lbrack + 1
}
func (x *RestPattern) End() token.Pos {
	switch {
	case x.Type != nil:
		return x.Type.End()
	case x.Name != nil:
		return x.Name.End()
	}
	return x.Dots + token.Pos(len("..."))
}
func (x *LambdaExpr) End() token.Pos {
	if x.Body != nil {
		return x.Body.End()
	}
	return x.X.End()
}

func (*IfExpr) exprNode()     {}
func (*Branch) exprNode()     {}
func (*TryExpr) exprNode()    {}
func (*GoExpr) exprNode()     {}
func (*GoForExpr) exprNode()  {}
func (*MatchExpr) exprNode()  {}
func (*PatternVar) exprNode() {}
func (*LambdaExpr) exprNode() {}
func (*StringExpr) exprNode() {}

func (*CoalesceExpr) exprNode() {}
func (*IsExpr) exprNode()       {}
func (*InExpr) exprNode()       {}
func (*TupleExpr) exprNode()    {}
func (*ListPattern) exprNode()  {}
func (*RestPattern) exprNode()  {}

func (*AssertStmt) stmtNode() {}
func (*UseStmt) stmtNode()    {}

func (*EnumDecl) declNode() {}

// IsError reports whether d is an enum of errors: enum E error { ... }.
func (d *EnumDecl) IsError() bool {
	id, ok := d.Type.(*Ident)
	return ok && id.Name == "error"
}

// HasData reports whether the values of the enum are those of structs: some variant has
// data, or they are errors.
func (d *EnumDecl) HasData() bool {
	if d.IsError() {
		return true
	}
	for _, v := range d.Variants {
		if v.Params != nil {
			return true
		}
	}
	return false
}

// PatternName returns the name of the variable that x is, a pattern or a part of
// one, if it has the form of a variable, or nil.
func PatternName(x Expr) *Ident {
	if paren, ok := x.(*ParenExpr); ok {
		x, _ = paren.X.(*PatternVar)
	}
	switch x := x.(type) {
	case *Ident:
		return x
	case *PatternVar:
		if x != nil {
			return x.Name
		}
	case *RestPattern:
		return x.Name
	}
	return nil
}

// PatternParts returns the patterns that p, a pattern, has right in it: the data of a
// variant, the elements of a slice, the fields of a struct, the parts of a text, or the
// patterns for several values.
func PatternParts(p Expr) []Expr {
	switch p := p.(type) {
	case *CallExpr:
		return p.Args
	case *TupleExpr:
		return p.Elts
	case *ListPattern:
		return p.Elts
	case *StringExpr:
		if !p.Pattern {
			return nil
		}
		list := make([]Expr, len(p.Values))
		for i, v := range p.Values {
			list[i] = v.X
		}
		return list
	case *CompositeLit:
		list := make([]Expr, len(p.Elts))
		for i, elt := range p.Elts {
			if kv, ok := elt.(*KeyValueExpr); ok {
				elt = kv.Value
			}
			list[i] = elt
		}
		return list
	}
	return nil
}

// IsBody reports whether x is the body of a GoForExpr, and not a lambda.
func (x *LambdaExpr) IsBody() bool { return !x.Arrow.IsValid() }

// Signature returns the end of what the lambda has before its arrow.
func (x *LambdaExpr) Signature() token.Pos {
	if x.Results != nil {
		return x.Results.End()
	}
	return x.Params.End()
}

// walkGoty walks the children of a node of goty's syntax. It reports whether
// node is one.
func walkGoty(v Visitor, node Node) bool {
	switch n := node.(type) {
	case *IfExpr:
		if n.Init != nil {
			Walk(v, n.Init)
		}
		Walk(v, n.Cond)
		Walk(v, n.Then)
		Walk(v, n.Else)

	case *Branch:
		Walk(v, n.X)

	case *TryExpr:
		Walk(v, n.X)
		if n.Context != nil {
			Walk(v, n.Context)
		}

	case *GoExpr:
		walkList(v, n.Calls)

	case *GoForExpr:
		if n.Limit != nil {
			Walk(v, n.Limit)
		}
		if n.Key != nil {
			Walk(v, n.Key)
		}
		if n.Value != nil {
			Walk(v, n.Value)
		}
		Walk(v, n.X)
		Walk(v, n.Body)

	case *AssertStmt:
		Walk(v, n.Cond)
		if n.Message != nil {
			Walk(v, n.Message)
		}
	case *UseStmt:
		Walk(v, n.Decl)

	case *CoalesceExpr:
		Walk(v, n.X)
		Walk(v, n.Y)

	case *IsExpr:
		Walk(v, n.X)
		Walk(v, n.Pattern)

	case *InExpr:
		Walk(v, n.X)
		Walk(v, n.Y)

	case *TupleExpr:
		walkList(v, n.Elts)

	case *EnumDecl:
		if n.Doc != nil {
			Walk(v, n.Doc)
		}
		if n.Attrs != nil {
			Walk(v, n.Attrs)
		}
		Walk(v, n.Name)
		if n.TypeParams != nil {
			Walk(v, n.TypeParams)
		}
		if n.Type != nil {
			Walk(v, n.Type)
		}
		walkList(v, n.Variants)

	case *Variant:
		if n.Doc != nil {
			Walk(v, n.Doc)
		}
		Walk(v, n.Name)
		if n.Params != nil {
			Walk(v, n.Params)
		}
		if n.Value != nil {
			Walk(v, n.Value)
		}
		if n.Attrs != nil {
			Walk(v, n.Attrs)
		}
		if n.Comment != nil {
			Walk(v, n.Comment)
		}

	case *MatchExpr:
		Walk(v, n.X)
		walkList(v, n.Arms)

	case *ArgName:
		Walk(v, n.Name)

	case *Attributes:
		walkList(v, n.List)

	case *Attribute:
		if n.Value != nil {
			Walk(v, n.Value)
		}
		walkList(v, n.Types)

	case *PatternVar:
		Walk(v, n.Name)
		Walk(v, n.Type)

	case *ListPattern:
		walkList(v, n.Elts)

	case *RestPattern:
		if n.Name != nil {
			Walk(v, n.Name)
		}
		if n.Type != nil {
			Walk(v, n.Type)
		}

	case *StringExpr:
		for _, value := range n.Values {
			Walk(v, value.X)
		}

	case *LambdaExpr:
		if !n.IsBody() {
			Walk(v, n.Params)
		}
		if n.Results != nil {
			Walk(v, n.Results)
		}
		if n.Body != nil {
			Walk(v, n.Body)
		} else {
			Walk(v, n.X)
		}

	case *Arm:
		walkList(v, n.Patterns)
		if n.Guard != nil {
			Walk(v, n.Guard)
		}
		if n.Body != nil {
			Walk(v, n.Body)
		} else {
			Walk(v, n.X)
		}

	default:
		return false
	}
	return true
}
