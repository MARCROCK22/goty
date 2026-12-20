package ast

import (
	"go/token"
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
// function around it:
//
//	X? Context
//
// Before a selector, as in X?.Sel, it can be instead a value that can be nil, and
// Chain is what is not evaluated then: the selector and what follows it in the
// operand. The types tell them apart.
type TryExpr struct {
	X        Expr      // the call, or the value that can be nil
	Question token.Pos // position of "?"
	Context  Expr      // what to say before the error; or nil
	Chain    Expr      // the operand around, which begins with the TryExpr, if a selector follows it; or nil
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
	Y  Expr      // a *ListExpr, or what has them: a map, a slice or an array; *BadExpr if it is missing
}

// A ListExpr node represents the values of an InExpr, when they are in the source:
//
//	[Elts]
type ListExpr struct {
	Lbrack token.Pos // position of "["
	Elts   []Expr
	Comma  token.Pos // position of the "," that goes after the last one, if there is no "]"
	Rbrack token.Pos // position of "]", if any
}

// An AssertStmt node represents a condition that has to be true in a test:
//
//	assert Cond, Message
type AssertStmt struct {
	Assert  token.Pos // position of "assert"
	Cond    Expr
	Message Expr // what the test says before anything else if it is false; or nil

	// AsGo is what assert (a) or assert (a).b() are if something has that name there, as in
	// Go; or nil. Its nodes are others, except what is in the parentheses and the arguments.
	// Walk does not go there.
	AsGo *ExprStmt
}

// CallOf returns the call of something called name that the expression x begins with, if it
// has one argument. Otherwise, it returns nil.
func CallOf(name string, x Expr) *CallExpr {
	for {
		switch e := x.(type) {
		case *CallExpr:
			if id, ok := e.Fun.(*Ident); ok && id.Name == name && len(e.Args) == 1 && e.Names == nil && !e.Ellipsis.IsValid() {
				return e
			}
			x = e.Fun
		case *IndexExpr:
			x = e.X
		case *IndexListExpr:
			x = e.X
		case *SelectorExpr:
			x = e.X
		case *SliceExpr:
			x = e.X
		case *TryExpr:
			x = e.X
		case *TypeAssertExpr:
			x = e.X
		default:
			return nil
		}
	}
}

// AsGo returns the call that n is if it is an errdefer or an assert that can be one, as in
// Go, and something has that name there. Otherwise, it returns nil.
func AsGo(n Node) *ExprStmt {
	switch n := n.(type) {
	case *AssertStmt:
		return n.AsGo
	case *DeferStmt:
		return n.AsGo
	}
	return nil
}

// InspectAsGo is like Inspect, but in the place of the errdefers and the asserts for which
// isCall returns true it goes to the calls that they are in Go. See AsGo.
func InspectAsGo(node Node, isCall func(Stmt) bool, f func(Node) bool) {
	var visit func(Node) bool
	visit = func(n Node) bool {
		if call := AsGo(n); call != nil && isCall(n.(Stmt)) {
			Inspect(call, visit)
			return false
		}
		return f(n)
	}
	Inspect(node, visit)
}

// WrittenAsGo reports whether s, an errdefer or an assert that can be a call in Go, seems to
// be one, since there is no blank before its parenthesis: assert(a). Only the names in scope
// tell what it is, but gofmt leaves the calls like that.
func WrittenAsGo(s Stmt) bool {
	call := AsGo(s)
	if call == nil {
		return false
	}
	word := "assert"
	if _, ok := s.(*DeferStmt); ok {
		word = "errdefer"
	}
	base := CallOf(word, call.X)
	return base != nil && base.Lparen == s.Pos()+token.Pos(len(word))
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
//
// Its name is not a name of the program, so [Walk] does not visit it.
type Attribute struct {
	Name  *Ident
	Colon token.Pos // position of ":"; or token.NoPos
	Value Expr      // or nil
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
	if a.Value != nil {
		return a.Value.End()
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
// It has either data or a value, or none of them.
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
	Body     *BlockStmt // the block; or nil
}

// A PatternVar node represents a variable of a pattern with its type:
//
//	Name Type
type PatternVar struct {
	Name *Ident
	Type Expr // also of the names alone before it, as in w, h float64
}

// A LambdaExpr node represents a short function literal:
//
//	Params Results => X
//	Params Results => Body
//
// The parameters have names. All of them have a type or none has, so that the
// Type of the fields is nil. There can only be results if they have.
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
// or the same between back quotes.
type StringExpr struct {
	Dollar token.Pos // position of "$"
	Values []*StringValue
	Text   string // all of it, as it is in the source
}

// A StringValue is a value in the braces of a [StringExpr]. It is not a node.
type StringValue struct {
	Lbrace token.Pos // position of "{"
	X      Expr      // the value; *BadExpr if it is missing
	Colon  token.Pos // position of ":"; or token.NoPos if it has no format
	Format string    // what is after the colon, as after the "%" of package fmt
	Rbrace token.Pos // position of "}", if any (may be missing due to syntax error)
}

// IsRaw reports whether the string is between back quotes.
func (x *StringExpr) IsRaw() bool { return len(x.Text) > 1 && x.Text[1] == '`' }

// Verb returns the verb that gives the value its format in those of package fmt,
// such as %.2f. It reports false if the format is not valid.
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

func (x *CoalesceExpr) Pos() token.Pos { return x.X.Pos() }
func (x *IsExpr) Pos() token.Pos       { return x.X.Pos() }
func (x *InExpr) Pos() token.Pos       { return x.X.Pos() }
func (x *ListExpr) Pos() token.Pos     { return x.Lbrack }

func (s *AssertStmt) Pos() token.Pos { return s.Assert }

func (d *EnumDecl) Pos() token.Pos {
	if d.Attrs != nil {
		return d.Attrs.Pos()
	}
	return d.Enum
}
func (v *Variant) Pos() token.Pos   { return v.Name.Pos() }
func (x *MatchExpr) Pos() token.Pos { return x.Match }
func (a *Arm) Pos() token.Pos       { return a.Patterns[0].Pos() }

func (x *PatternVar) Pos() token.Pos { return x.Name.Pos() }
func (x *LambdaExpr) Pos() token.Pos { return x.Params.Pos() }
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
func (x *CoalesceExpr) End() token.Pos { return x.Y.End() }
func (x *IsExpr) End() token.Pos       { return x.Pattern.End() }
func (x *InExpr) End() token.Pos       { return x.Y.End() }
func (x *ListExpr) End() token.Pos {
	if x.Rbrack.IsValid() {
		return x.Rbrack + 1
	}
	if x.Comma.IsValid() {
		return x.Comma + 1
	}
	if n := len(x.Elts); n > 0 {
		return x.Elts[n-1].End()
	}
	return x.Lbrack + 1
}
func (s *AssertStmt) End() token.Pos {
	if s.Message != nil {
		return s.Message.End()
	}
	return s.Cond.End()
}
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
func (x *LambdaExpr) End() token.Pos {
	if x.Body != nil {
		return x.Body.End()
	}
	return x.X.End()
}

func (*IfExpr) exprNode()     {}
func (*Branch) exprNode()     {}
func (*TryExpr) exprNode()    {}
func (*MatchExpr) exprNode()  {}
func (*PatternVar) exprNode() {}
func (*LambdaExpr) exprNode() {}
func (*StringExpr) exprNode() {}

func (*CoalesceExpr) exprNode() {}
func (*IsExpr) exprNode()       {}
func (*InExpr) exprNode()       {}
func (*ListExpr) exprNode()     {}

func (*AssertStmt) stmtNode() {}

func (*EnumDecl) declNode() {}

// HasData reports whether some variant of the enum has data.
func (d *EnumDecl) HasData() bool {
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
	}
	return nil
}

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

	case *AssertStmt:
		Walk(v, n.Cond)
		if n.Message != nil {
			Walk(v, n.Message)
		}
	case *CoalesceExpr:
		Walk(v, n.X)
		Walk(v, n.Y)

	case *IsExpr:
		Walk(v, n.X)
		Walk(v, n.Pattern)

	case *InExpr:
		Walk(v, n.X)
		Walk(v, n.Y)
	case *ListExpr:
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

	case *PatternVar:
		Walk(v, n.Name)
		Walk(v, n.Type)

	case *StringExpr:
		for _, value := range n.Values {
			Walk(v, value.X)
		}

	case *LambdaExpr:
		Walk(v, n.Params)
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
