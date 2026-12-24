package transpile

import (
	"errors"
	"fmt"
	"go/token"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Lowering: from goty's own syntax to Go.
//
// Go has no expression for most of what goty adds, so a statement that uses it
// becomes several. The value of an if expression, for example, goes into a
// variable first:
//
//	f(a(), if c { x } else { y })
//
//	tmp1 := a(); var tmp2 int; if c { tmp2 = x } else { tmp2 = y }; f(tmp1, tmp2)
//
// What comes out must do the same things in the same order. Go fixes the order
// of calls, receive operations and the operands of && and ||, and goty that of
// its own expressions with them: from left to right. So the calls before an
// expression that moves out of its statement move too, and what depends on a
// condition moves into an if statement with it. Reading a variable has no
// place in that order, as in Go.
//
// The rest of the source is copied as it is, with its comments and lines, and
// what is added goes on the line of what it is for. No line of the source gets
// lost for a debugger, and gofmt lays the result out when somebody wants to
// read it.

// errNeedTypes is the error of a translation that depends on the types of the
// package.
var errNeedTypes = errors.New("the translation needs types")

// errTypes is the error of a translation that needs the type of an expression
// that has none, as the type checker has reported.
var errTypes = errors.New("the package has type errors")

// lowerError is a problem in the code that only the translation finds.
type lowerError struct {
	pos token.Pos
	msg string
}

func (e *lowerError) Error() string { return e.msg }

// A lowerer translates a file.
type lowerer struct {
	*Source
	mode  Mode
	types *Types // nil if not known

	out *code // where the statements go

	// changes holds the nodes that have syntax of goty inside. The rest is
	// copied.
	changes map[ast.Node]bool
	// inTypes holds the expressions of goty in types, where Go wants constants,
	// so there is an error in the file. They are in the order of the source.
	inTypes []ast.Expr
	// hoists holds, among them, the expressions and statements that have an
	// expression that moves to a statement of its own, before the one where it
	// is; but not those that only have it in the body of a function literal,
	// or in the body of a statement.
	hoists map[ast.Node]bool
	// Where the code for an "is" can have && without parentheses of its own, and without those
	// that it has: see andStands.
	andBare, andFree map[ast.Expr]bool
	// The names that matches without a switch statement around their arms declare in the block
	// that they are in: see isPlain.
	plain map[*types.Scope]map[string]bool
	// What else has to be true around each "is" for the parts of a value: see chainOf.
	chains map[*ast.IsExpr]chain
	// The "else" of the statement or expression that has an "is" as a condition.
	elses map[*ast.IsExpr]ast.Node

	names     map[string]bool             // the names in the file
	declared  map[string]bool             // those that the file declares, anywhere
	temps     int                         // the number of names made in the declaration
	known     map[ast.Expr]code           // types of if and match expressions written in the source
	several   map[ast.Expr]bool           // calls with a "?", and go (...), that can have several values
	opened    map[ast.Expr]bool           // operands with a "?." whose if statements are written: see chain
	points    map[*ast.TryExpr]code       // what is before each "?." in them
	notTries  map[*ast.TryExpr]bool       // those with an error, whose code is that of their operand: see notTry
	given     map[ast.Expr]types.Type     // of the expressions that are not in the source: see changesType
	gotos     map[*ast.BranchStmt]string  // goto statements whose label has another name
	starts    map[*ast.LabeledStmt]string // the names for those labels
	breaks    map[*ast.BranchStmt]string  // the labels for break statements that a match is around
	ends      map[*ast.BranchStmt]bool    // the continue statements that end an element: see endsElement
	labels    map[ast.Stmt]string         // the names of the labels to add to statements
	pending   map[token.Pos]code          // the labels to write before the keywords at those places
	methods   map[*ast.FuncDecl]*types.EnumMethod
	oldLabels map[*ast.BranchStmt][]*ast.Ident
	blocks    map[*ast.BlockStmt]bool   // those of the arms that have a value: see armBlock
	usePlaces map[*ast.UseStmt]usePlace // where the lists of statements with one are: see useBlock
	unlabeled map[string]bool           // the labels of statements that become others without one: see withLabel
	uses      []ast.Expr                // the variants of enums, in the order of the source
	literals  []*ast.BasicLit           // those between """, in the same order
	isOperand map[*ast.BasicLit]bool    // those of an index or a slice expression
	defaults  defaults
	// implementing are the types and enums with the attribute implements in a declaration.
	implementing map[ast.Decl][]implementing
	ins          [][]ast.Node             // the nodes around the conditions with "in", and them
	named        [][]ast.Node             // the nodes around the calls that have their arguments in another order, and them
	suspended    map[*ast.CallExpr]bool   // those of them that are of a defer or go statement
	givens       []given                  // the assignments to fields that can be absent
	inParts      map[*ast.AssignStmt]bool // those of them that set the value and that it is there one after the other
	inHeaders    map[*ast.AssignStmt]bool // those of them in the header of a statement
	bare         map[ast.Expr]bool        // those that get their type from where they are
	inParens     map[ast.Expr]bool        // the literals in the header of a statement without parentheses, which Go needs, or their addresses
	hiding       []string                 // the names of the variables that the statement being written declares
	first        ast.Expr                 // the "?" that is all there is in the block that begins: see begins
	hasVars      bool                     // that block can have variables of the program, such as the parameters of a function
	imports      []addedImport
	stdNames     map[string]string       // of the packages that the code uses in an Editor translation, by their paths
	packages     map[*types.PkgName]bool // those that the package uses; nil if it is not known yet
	aliases      []string                // declarations to add at the end of the file
	// elsewhere has the imports that the file uses in other places than the types
	// in patterns and the default values of parameters; nil if it is not known yet.
	elsewhere map[types.Object]bool
	added     []string // see Result.Added

	variantNames map[string]string                 // see Result.Variants
	changed      map[types.Object]bool             // see changing; nil if it is not known yet
	shared       map[types.Object]bool             // the variables that all the iterations of a loop have; changing sets it
	reached      map[types.Object]bool             // see callsChange; nil if it is not known yet
	moved        ast.Expr                          // the first condition of one that moves before its statement: see asked
	evaluated    map[ast.Expr]code                 // the code for the operands of an assert that are already evaluated
	formats      map[*ast.CallExpr]formatCall      // the calls that become others: see inspectFormat
	queries      map[*ast.CallExpr]*ast.StringExpr // those with a query that has arguments: see inspectQuery
	queryTexts   map[*ast.StringExpr]code          // the variables with the text of a query: see keepQuery
	dropped      map[ast.Expr]bool                 // the functions of those that the translation does not have
	messages     messages                          // see inspectMessages

	// What makes the test fail in an assert, when another variable hides it: its other
	// name, and those that the body of each function declares.
	testNames   map[*types.Var]string
	hiddenTests map[*ast.BlockStmt][]*types.Var

	fn       *function // around the code; nil outside functions
	arm      *armBlock // around the code in the function, or nil
	closures bool      // there is no statement around the code
	errName  string    // the name for errors in the declaration; empty if it has none yet
	errTaken bool      // it cannot be err
	enumErrs []enumErr // the names for the errors of the calls that return an enum of them: see errorNameOf
	errs     int       // the number of other names for errors made in the declaration
	// How many names with each of these prefixes the declaration has: see numbered.
	numbers map[string]int

	problems []*lowerError // in an Editor translation, which goes on after them
}

// A function is what the code in the body of a function needs to know of it.
type function struct {
	typ     *ast.FuncType    // nil in a lambda, or a function literal that the translation adds
	sig     *types.Signature // in a lambda; nil if it has errors
	results int              // how many it has
	hasGoto bool             // has goto statements

	// For the errdefer and use statements: see nameError.
	failure string // the name of the error that the function returns; empty if it needs none
	isNamed bool   // it has that name in the source
	pointer string // a variable with its address, for where another one hides it; or empty

	region *region      // if it is a function literal for the statements of a block: see useBlock
	each   *types.GoFor // if it is that of an element of a loop for all at the same time: see goFor
}

// lower returns the pieces of the translation.
//
// An Editor translation takes files with errors, so that the editor helps while
// somebody writes them: what is wrong is translated in some way that keeps the
// rest in its place: see lowerer.problems.
func (f *Source) lower(mode Mode, t *Types) (pieces code, l *lowerer, err error) {
	l = &lowerer{
		Source:    f,
		mode:      mode,
		types:     t,
		changes:   make(map[ast.Node]bool),
		hoists:    make(map[ast.Node]bool),
		andBare:   make(map[ast.Expr]bool),
		andFree:   make(map[ast.Expr]bool),
		chains:    make(map[*ast.IsExpr]chain),
		elses:     make(map[*ast.IsExpr]ast.Node),
		plain:     make(map[*types.Scope]map[string]bool),
		names:     make(map[string]bool),
		declared:  make(map[string]bool),
		known:     make(map[ast.Expr]code),
		several:   make(map[ast.Expr]bool),
		opened:    make(map[ast.Expr]bool),
		points:    make(map[*ast.TryExpr]code),
		notTries:  make(map[*ast.TryExpr]bool),
		given:     make(map[ast.Expr]types.Type),
		gotos:     make(map[*ast.BranchStmt]string),
		oldLabels: make(map[*ast.BranchStmt][]*ast.Ident),
		starts:    make(map[*ast.LabeledStmt]string),
		breaks:    make(map[*ast.BranchStmt]string),
		ends:      make(map[*ast.BranchStmt]bool),
		labels:    make(map[ast.Stmt]string),
		pending:   make(map[token.Pos]code),
		methods:   make(map[*ast.FuncDecl]*types.EnumMethod),
		blocks:    make(map[*ast.BlockStmt]bool),
		unlabeled: make(map[string]bool),
		usePlaces: make(map[*ast.UseStmt]usePlace),
		suspended: make(map[*ast.CallExpr]bool),
		bare:      make(map[ast.Expr]bool),
		inParens:  make(map[ast.Expr]bool),
		inParts:   make(map[*ast.AssignStmt]bool),
		inHeaders: make(map[*ast.AssignStmt]bool),
		isOperand: make(map[*ast.BasicLit]bool),
		stdNames:  make(map[string]string),

		testNames:   make(map[*types.Var]string),
		hiddenTests: make(map[*ast.BlockStmt][]*types.Var),
	}
	defer func() {
		e := recover()
		if e == nil {
			return
		}
		var le *lowerError
		switch known, _ := e.(error); {
		case known == errNeedTypes, known == errTypes, errors.As(known, &le):
			pieces, err = nil, known
		case mode == Editor:
			pieces, err = nil, fmt.Errorf("internal error: %v\n%s", e, debug.Stack())
		default:
			panic(e)
		}
	}()

	l.inspect()
	if l.inTypes != nil {
		l.fail(l.inTypes[0])
	}
	l.out = new(code)
	pos := l.File.Pos(f.skipFor(mode))
	if len(l.changes) == 0 && len(l.uses) == 0 && len(l.literals) == 0 && !l.hasDefaults() { // a Go file
		l.copy(pos, l.File.Pos(l.File.Size()))
		return *l.out, l, nil
	}
	nameEnd := f.AST.Name.End()
	l.copy(pos, nameEnd)
	imports := len(*l.out) // where to add them
	pos = nameEnd
	for i, d := range f.AST.Decls {
		if l.changes[d] {
			l.copy(pos, d.Pos())
			l.decl(d)
			pos = d.End()
			if d, ok := d.(*ast.EnumDecl); ok && !d.Rbrace.IsValid() { // in an Editor translation
				next := l.File.Pos(l.File.Size())
				if i+1 < len(f.AST.Decls) {
					next = f.AST.Decls[i+1].Pos()
				}
				l.between(pos, next)
				pos = next
			}
		}
		if l.defaults.used[d] != nil || l.implementing[d] != nil {
			end := max(pos, d.End())
			if l.mode == Plain {
				end = l.commentEnd(end)
			}
			l.copy(pos, end)
			l.keepDefaults(d)
			l.implementations(d)
			pos = end
			if l.mode == Plain && l.implementing[d] != nil {
				pos = l.skipSemicolon(end) // the lines end the declarations
			}
		}
	}
	end := l.File.Pos(l.File.Size())
	l.copy(pos, end)
	l.addPlaces()
	optional := l.capture(l.optionalType)

	pieces = *l.out
	var c code
	for _, imp := range l.imports {
		if f.imports != nil {
			*f.imports = append(*f.imports, imp.imported())
		} else {
			c = append(c, gen("; import "+imp.imported().String(), l.offset(nameEnd))...)
		}
	}
	pieces = append(pieces[:imports:imports], append(c, pieces[imports:]...)...)
	for _, a := range l.aliases {
		pieces = append(pieces, gen("\n"+a+"\n", l.offset(end))...)
	}
	pieces = append(pieces, optional...)
	return l.withoutUnused(pieces), l, nil
}

// Writing code.

func (l *lowerer) offset(pos token.Pos) int { return l.File.Offset(pos) }

// lacks reports whether c, which the syntax wants at pos, is not there: there
// is a syntax error.
func (l *lowerer) lacks(pos token.Pos, c byte) bool {
	off := l.offset(pos)
	return off >= len(l.Src) || l.Src[off] != c
}

// source returns the code from from to to as it is in the source, but for the
// variants of enums, the default values of parameters, the names of arguments and the literals
// between """.
func (l *lowerer) source(from, to token.Pos) code {
	var c code
	for from < to && from.IsValid() {
		// Of those that are there, the first one has the others inside, or is before
		// them.
		next, end := to, to
		write := func() code { return nil }
		edits := l.defaults.edits
		for i := sort.Search(len(edits), func(i int) bool { return edits[i].from >= from }); i < len(edits) && edits[i].from < next; i++ {
			if e := edits[i]; e.to <= to {
				next, end = e.from, e.to
				write = func() code { return l.edited(e) }
			}
		}
		for i, e := range l.inTypes { // in an Editor translation
			if from <= e.Pos() && e.Pos() < next && e.End() <= to {
				next, end = e.Pos(), e.End()
				write = func() code {
					all := l.inTypes
					defer func() { l.inTypes = all }()
					l.inTypes = slices.Concat(all[:i], all[i+1:])
					return l.closure(e)
				}
			}
		}
		for i := sort.Search(len(l.uses), func(i int) bool { return l.uses[i].Pos() >= from }); i < len(l.uses) && l.uses[i].Pos() < next; i++ {
			if e := l.uses[i]; e.End() <= to {
				next, end = e.Pos(), e.End()
				write = func() code { return l.variant(e, l.values(variantData(e))) }
			}
		}
		for i := sort.Search(len(l.literals), func(i int) bool { return l.literals[i].Pos() >= from }); i < len(l.literals) && l.literals[i].Pos() < next; i++ {
			if e := l.literals[i]; e.End() <= to {
				next, end = e.Pos(), e.End()
				write = func() code { return l.blockLiteral(e) }
			}
		}
		if end <= from || end < next { // the syntax of a broken file can be out of its place
			return append(c, l.copied(from, to)...)
		}
		c = append(c, l.copied(from, next)...)
		c = append(c, write()...)
		from = end
	}
	return c
}

// add writes code.
func (l *lowerer) add(c code) { *l.out = append(*l.out, c...) }

// markAt writes a Mark for pos.
func (l *lowerer) markAt(pos token.Pos) { l.add(mark(l.offset(pos))) }

// copy writes the code from from to to as it is in the source.
func (l *lowerer) copy(from, to token.Pos) { l.add(l.source(from, to)) }

// gen writes text that belongs at pos.
func (l *lowerer) gen(text string, pos token.Pos) { l.add(gen(text, l.offset(pos))) }

// capture returns what write writes.
func (l *lowerer) capture(write func()) code {
	saved := l.out
	defer func() { l.out = saved }()
	l.out = new(code)
	write()
	return *l.out
}

// newName returns a name for a variable the translation adds to a function, one
// that the file does not use.
func (l *lowerer) newName() string {
	for {
		l.temps++
		if name := l.prefix() + strconv.Itoa(l.temps); !l.names[name] && !l.isGlobal(name) {
			return name
		}
	}
}

// isGlobal reports whether the package, or an import of the file, has that name. The
// translation can have it where the source has not: in a type that it infers, or in the
// default value of a parameter.
func (l *lowerer) isGlobal(name string) bool {
	if l.types == nil || l.types.Pkg == nil {
		return false
	}
	file := l.types.Info.Scopes[l.AST]
	return l.types.Pkg.Scope().Lookup(name) != nil || file != nil && file.Lookup(name) != nil
}

// isTaken reports whether the package has something called name, also in the files that are
// not in what goty has checked.
func (l *lowerer) isTaken(name string) bool {
	return l.types.Pkg.Scope().Lookup(name) != nil || l.types.IsTaken != nil && l.types.IsTaken(name)
}

// prefix returns the prefix of the names the translation adds.
func (l *lowerer) prefix() string {
	if l.mode == Editor {
		return EditorPrefix
	}
	return "tmp"
}

// unusedName returns a name that begins with prefix and nothing in the file
// has.
func (l *lowerer) unusedName(prefix string) string {
	for i := 1; ; i++ {
		if name := prefix + strconv.Itoa(i); !l.names[name] && !l.isGlobal(name) {
			l.names[name] = true
			return name
		}
	}
}

// ref returns the code for name, which holds the value of e.
func (l *lowerer) ref(name string, e ast.Expr) code {
	return code{{kind: generated, start: l.offset(e.Pos()), end: l.offset(e.End()), text: name}}
}

// define writes a statement that stores the value of e, whose code is c, in a
// new variable, and returns the code for the variable.
func (l *lowerer) define(e ast.Expr, c code) code {
	name := l.newName()
	l.gen(name+" := ", e.Pos())
	l.add(l.outOfHeader(e, c))
	l.gen("; ", e.End())
	return l.ref(name, e)
}

// defineTyped is define for a value whose type, typ, can be other than the one of c by itself.
func (l *lowerer) defineTyped(e ast.Expr, typ, c code) code {
	name := l.newName()
	l.gen("var "+name+" ", e.Pos())
	l.add(typ)
	l.gen(" = ", e.Pos())
	l.add(c)
	l.gen("; ", e.End())
	return l.ref(name, e)
}

// Looking for the syntax to translate.

// inspect fills in the maps of the lowerer.
func (l *lowerer) inspect() {
	var stack []ast.Node
	type jumps struct{ gotos, others map[string]bool }        // the labels used in a function
	funcs := []*jumps{{map[string]bool{}, map[string]bool{}}} // the first one, for the code outside functions
	var labels []func()                                       // to call at the end
	var errorEnums []*ast.EnumDecl
	ast.Inspect(l.AST, func(n ast.Node) bool {
		if n == nil {
			switch n := stack[len(stack)-1].(type) {
			case *ast.FuncDecl, *ast.FuncLit, *ast.LambdaExpr:
				funcs = funcs[:len(funcs)-1]
			case *ast.BlockStmt:
				if l.blocks[n] {
					funcs = funcs[:len(funcs)-1]
				}
			}
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		declare := func(names ...*ast.Ident) {
			for _, id := range names {
				if id != nil {
					l.declared[id.Name] = true
				}
			}
		}
		declareExprs := func(tok token.Token, list ...ast.Expr) {
			for _, e := range list {
				if id, ok := e.(*ast.Ident); ok && tok == token.DEFINE {
					declare(id)
				}
			}
		}
		switch n := n.(type) {
		case *ast.Ident:
			l.names[n.Name] = true
		case *ast.ImportSpec:
			declare(n.Name)
		case *ast.ValueSpec:
			declare(n.Names...)
		case *ast.TypeSpec:
			declare(n.Name)
			l.inspectAttributes(stack, n)
		case *ast.GenDecl:
			l.inspectAttributes(stack, n)
		case *ast.Field:
			declare(n.Names...)
			if isField(stack) {
				l.inspectField(stack, n)
			} else {
				l.inspectDefaults(stack, n)
			}
		case *ast.CompositeLit:
			l.inspectPresent(stack, n)
			l.inspectLiteral(n)
			if n.InHeader {
				l.changeAll(stack)
				var lit ast.Expr = n
				if and, ok := stack[len(stack)-2].(*ast.UnaryExpr); ok && and.Op == token.AND {
					lit = and // (&T{}) reads better than &(T{})
				}
				l.inParens[lit] = true
			}
		case *ast.AssertStmt:
			l.inspectAssert(stack)
		case *ast.AssignStmt:
			declareExprs(n.Tok, n.Lhs...)
			if n.Coalesce {
				l.needTypes()
				l.mark(stack)
			} else {
				l.inspectGiven(stack, n)
			}
		case *ast.RangeStmt:
			declareExprs(n.Tok, n.Key, n.Value)
			l.inspectRange(stack, n)
		case *ast.GoForExpr:
			declareExprs(n.Tok, n.Key, n.Value)
			l.needTypes()
			l.several[n] = takesSeveral(stack)
			l.mark(stack)
		case *ast.FuncDecl:
			if n.Recv == nil {
				declare(n.Name)
			} else if m := l.enumMethodOf(n); m != nil {
				l.methods[n] = m
				l.changes[n] = true
			}
			funcs = append(funcs, &jumps{map[string]bool{}, map[string]bool{}})
		case *ast.FuncLit:
			funcs = append(funcs, &jumps{map[string]bool{}, map[string]bool{}})
		case *ast.LambdaExpr:
			funcs = append(funcs, &jumps{map[string]bool{}, map[string]bool{}})
			l.needTypes()
			l.mark(stack)
		case *ast.BranchStmt:
			if n.Label != nil && n.Tok == token.GOTO {
				funcs[len(funcs)-1].gotos[n.Label.Name] = true
			} else if n.Label != nil {
				funcs[len(funcs)-1].others[n.Label.Name] = true
			} else if n.Tok == token.BREAK {
				l.labelBreak(stack)
			} else if endsElement(stack) {
				l.ends[n] = true
				l.changeAll(stack)
			}
		case *ast.LabeledStmt:
			// A label stays at the loop it is for. If there are also goto
			// statements to it, they need one before what moves out of the
			// loop statement.
			fn, body := funcs[len(funcs)-1], l.innermostBody(stack)
			labels = append(labels, func() {
				name := n.Label.Name
				if body != nil && l.hoists[n.Stmt] && fn.gotos[name] && fn.others[name] {
					l.starts[n] = l.unusedName(name)
					l.renameGotos(body, name, l.starts[n])
				}
			})
		case *ast.DeferStmt:
			if !n.OnError {
				break
			}
			for _, n := range stack {
				l.changes[n] = true
			}
			if l.mode != Editor {
				l.needTypes()
				l.hoists[n] = l.mode != reference
			}
		case *ast.UseStmt:
			l.inspectUse(stack)
		case *ast.BadStmt:
			if l.isErrdefer(n) {
				for _, n := range stack {
					l.changes[n] = true
				}
			}
		case *ast.EnumDecl:
			l.needTypes()
			l.changes[n] = true
			l.inspectAttributes(stack, n)
			if n.IsError() {
				errorEnums = append(errorEnums, n)
			}
		case *ast.Arm:
			declare(l.patternVars(n)...)
		case *ast.IsExpr:
			l.needTypes()
			declare(l.patternNames(n.Pattern)...)
			l.andBare[n], l.andFree[n] = andStands(stack)
			if isParts(n.Pattern) {
				l.chains[n] = chainOf(stack)
			}
			l.markAs(stack, l.mode != reference && !l.isComparison(n))
		case *ast.InExpr:
			l.needTypes()
			l.ins = append(l.ins, slices.Clone(stack))
		case *ast.BlockStmt:
			if l.blocks[n] {
				funcs = append(funcs, &jumps{map[string]bool{}, map[string]bool{}})
			}
		case *ast.ReturnStmt:
			if body := l.innermostBody(stack); body != nil && l.blocks[body] || inElement(stack) {
				l.changeAll(stack)
			}
		case *ast.MatchExpr:
			l.needTypes()
			l.mark(stack)
			if !l.isMatchStmt(n) {
				for _, a := range n.Arms {
					if a.Body != nil {
						l.blocks[a.Body] = true
					}
				}
			}
		case *ast.IfStmt:
			if n.Else != nil {
				l.addElse(n.Cond, n.Else)
			}
		case *ast.IfExpr:
			l.mark(stack)
			if n.Else != nil {
				l.addElse(n.Cond, n.Else)
			}
		case *ast.BasicLit:
			l.inspectBlock(stack, n)
		case *ast.StringExpr:
			l.needTypes()
			l.mark(stack)
			if !n.Pattern {
				l.inspectFormat(stack)
				l.inspectQuery(stack)
			}
		case *ast.TryExpr:
			l.several[n] = takesSeveral(stack)
			if n.Chain != nil && l.isNilSafe(n) {
				l.several[n.Chain] = takesSeveral(stack[:1+slices.Index(stack, ast.Node(n.Chain))])
			}
			l.mark(stack)
		case *ast.GoExpr:
			l.needTypes()
			l.several[n] = takesSeveral(stack)
			l.mark(stack)
		case *ast.CoalesceExpr:
			l.needTypes()
			l.mark(stack)
		case *ast.CallExpr, *ast.SelectorExpr:
			if call, ok := n.(*ast.CallExpr); ok {
				l.inspectNames(stack, call)
				l.inspectCall(call)
			}
			if e := n.(ast.Expr); l.isVariant(e) {
				l.uses = append(l.uses, e)
				if l.types.Info.Variants[e].Struct != nil {
					l.bare[e] = l.isBare(stack)
				}
			}
		}
		return true
	})
	l.markNamed()
	l.markIns()
	l.markGivens()
	for _, d := range errorEnums {
		l.inspectMessages(d)
	}
	for _, f := range labels {
		f()
	}
	l.sortDefaults()
}

// enumMethodOf returns the method of an enum with data that d declares, or nil.
func (l *lowerer) enumMethodOf(d *ast.FuncDecl) *types.EnumMethod {
	if l.types == nil {
		return nil
	}
	f, ok := l.types.Info.Defs[d.Name].(*types.Func)
	if !ok || f.Signature().Recv() == nil {
		return nil
	}
	enum := types.EnumOf(f.Signature().Recv().Type())
	if enum == nil {
		return nil
	}
	for _, m := range enum.Methods() {
		if m.Func() == f {
			return m
		}
	}
	return nil
}

// isMatchStmt reports whether e is a match expression that is a statement.
func (l *lowerer) isMatchStmt(e *ast.MatchExpr) bool { return l.needTypes().Matches[e] }

// labelBreak gives a label to the last node of stack, a break statement, if
// there is a match between it and the statement that it leaves. In Go, the match
// is a switch statement.
func (l *lowerer) labelBreak(stack []ast.Node) {
	inMatch := false
	for i := len(stack) - 2; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.FuncDecl, *ast.FuncLit, *ast.LambdaExpr:
			return
		case *ast.BlockStmt:
			if l.blocks[n] {
				return // an error
			}
		case *ast.MatchExpr:
			inMatch = true
		case *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
			if !inMatch {
				return
			}
			s := n.(ast.Stmt)
			name := l.labels[s]
			if labeled, ok := stack[i-1].(*ast.LabeledStmt); ok {
				name = labeled.Label.Name
			} else if name == "" {
				name = l.unusedName("loop")
				l.labels[s] = name
			}
			l.breaks[stack[len(stack)-1].(*ast.BranchStmt)] = name
			for _, m := range stack {
				l.changes[m] = true
			}
			return
		}
	}
}

// innermostBody returns the body of the innermost function in stack, or the block
// of an arm, if it is like one.
func (l *lowerer) innermostBody(stack []ast.Node) *ast.BlockStmt {
	for i := len(stack) - 1; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.BlockStmt:
			if l.blocks[n] {
				return n
			}
		case *ast.FuncDecl:
			return n.Body
		case *ast.FuncLit:
			return n.Body
		case *ast.LambdaExpr:
			return n.Body
		}
	}
	return nil
}

// renameGotos makes the goto statements to a label in the body of a function go
// to another. The other statements still use the first one.
func (l *lowerer) renameGotos(body *ast.BlockStmt, label, name string) {
	var stack []ast.Node
	var gotos []*ast.Ident
	var others []*ast.BranchStmt
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil:
			stack = stack[:len(stack)-1]
			return true
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BlockStmt:
			if l.blocks[n] && n != body {
				return false
			}
		case *ast.BranchStmt:
			switch {
			case n.Label == nil || n.Label.Name != label:
			case n.Tok == token.GOTO:
				l.gotos[n] = name
				gotos = append(gotos, n.Label)
				l.changes[n] = true
				l.changeAll(stack)
			case l.mode == Editor && !l.canonical:
				others = append(others, n)
				l.changes[n] = true
				l.changeAll(stack)
			}
		}
		stack = append(stack, n)
		return true
	})
	for _, s := range others {
		l.oldLabels[s] = gotos
	}
}

// placeLabels writes, before s, a statement with a label, the same one with that label as each
// goto statement that has another name for it in the code has it. That gives them a place there:
// see addPlaces. oldLabels has the labels for each s.
//
//	if 0 != 0 { continue both }; continue both
func (l *lowerer) placeLabels(s *ast.BranchStmt) {
	for _, label := range l.oldLabels[s] {
		l.gen("if 0 != 0 { "+s.Tok.String()+" ", s.Pos())
		l.add(l.source(label.Pos(), label.End()).repeat())
		l.gen(" }; ", s.Pos())
	}
}

// addElse records that other is the "else" of what has the condition cond.
func (l *lowerer) addElse(cond ast.Expr, other ast.Node) {
	for _, e := range conditions(cond) {
		if is, ok := e.(*ast.IsExpr); ok {
			l.elses[is] = other
		}
	}
}

// changeAll records that the nodes of stack change.
func (l *lowerer) changeAll(stack []ast.Node) {
	for _, n := range stack {
		l.changes[n] = true
	}
}

// mark records the nodes around the last one of stack, an expression that
// becomes statements, or a lambda or a string with values inside, which do not:
// see changes and hoists.
func (l *lowerer) mark(stack []ast.Node) {
	hoists := l.mode != reference
	switch stack[len(stack)-1].(type) {
	case *ast.LambdaExpr, *ast.StringExpr:
		hoists = false
	}
	l.markAs(stack, hoists)
}

// markAs is mark for an expression that needs statements before it if hoists is set.
func (l *lowerer) markAs(stack []ast.Node, hoists bool) {
	for _, n := range stack {
		l.changes[n] = true
	}
	if hoists {
		l.hoists[stack[len(stack)-1]] = true
	}
	clause := false
	inType := func() {
		i := len(stack) - 1
		for ; i > 0; i-- { // from a "??=" to the if expression that has it in its header
			if _, ok := stack[i].(ast.Expr); ok {
				break
			}
		}
		if e, ok := stack[i].(ast.Expr); ok && (len(l.inTypes) == 0 || l.inTypes[len(l.inTypes)-1].End() <= e.Pos()) {
			l.inTypes = append(l.inTypes, e)
		}
	}
	for i := len(stack) - 2; i >= 0; i-- {
		child := stack[i+1]
		switch n := stack[i].(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return
		case *ast.ArrayType, *ast.TypeSpec:
			inType()
		case *ast.Field:
			if n.Default != nil && child == n.Default.Value {
				l.fail(n) // it is not a constant
				return
			}
			inType()
		case *ast.CompositeLit:
			if child == n.Type {
				inType()
			}
		case *ast.TypeAssertExpr:
			if child == n.Type {
				inType()
			}
		case *ast.IndexListExpr: // several between brackets are types
			if child != n.X {
				inType()
			}
		case *ast.ValueSpec:
			if child == n.Type {
				inType()
			}
		case *ast.BlockStmt:
			if !clause { // otherwise, the one of a switch or select statement
				return
			}
		case *ast.CaseClause:
			if _, ok := child.(ast.Stmt); ok {
				return
			}
			clause = true
		case *ast.CommClause:
			if child != n.Comm {
				return
			}
			clause = true
		case *ast.LabeledStmt, *ast.Variant: // it is in the message of the last one
			return
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if hoists {
				l.hoists[n] = true
			}
			return
		}
		if hoists {
			l.hoists[stack[i]] = true
		}
	}
}

// typeOf returns the type of an expression, as code to declare a variable with
// it at the place of the expression.
func (l *lowerer) typeOf(e ast.Expr) code {
	if x := branching(e); x != nil {
		if c, ok := l.known[x]; ok {
			return c.repeat()
		}
	}
	return l.typeAt(e, e.Pos())
}

// typeAt returns the type of an expression, as code for the place pos.
func (l *lowerer) typeAt(e ast.Expr, pos token.Pos) code {
	what, advice := "cannot name the type of this if expression", "assign it to a variable declared with a type that you can name"
	switch branching(e).(type) {
	case *ast.MatchExpr:
		what = "cannot name the type of this match expression"
	case *ast.CoalesceExpr:
		what = "cannot name the type of this ??"
	case nil:
		if l.chainOf(ast.Unparen(e)) != nil {
			what, advice = "cannot name the type of this operand with ?.", "use an if statement"
		}
	}
	return l.typeNamed(e, pos, what, advice)
}

// typeNamed is typeAt with the error for when no code can name the type: see typeText.
func (l *lowerer) typeNamed(e ast.Expr, pos token.Pos, what, advice string) code {
	info := l.needTypes()
	t := info.TypeOf(e)
	if t == nil {
		t = info.TypeOf(ast.Unparen(e))
	}
	text := ""
	if t != nil && t != types.Typ[types.UntypedNil] {
		var err *lowerError
		text, err = l.typeText(types.Default(t), pos, what, advice)
		if err != nil {
			l.problem(err)
		}
	}
	if text == "" {
		l.failed()
		text = "any"
	}
	return gen(text, l.offset(pos))
}

// needTypes returns what the type checker knows of the package. If it has not
// run, the translation stops there.
func (l *lowerer) needTypes() *types.Info {
	if l.types == nil {
		panic(errNeedTypes)
	}
	return l.types.Info
}

// builtin returns the code at pos for name, a predeclared constant, type or nil. If
// it has another meaning there, and there is no other way to say it, the
// translation fails.
func (l *lowerer) builtin(name string, pos token.Pos) string {
	if !l.declared[name] && (l.types == nil || l.types.Pkg == nil || l.types.Pkg.Scope().Lookup(name) == nil) {
		return name
	}
	if l.needTypes(); l.lookup(name, pos) == types.Universe.Lookup(name) {
		return name
	}
	switch name {
	case "true":
		return "0 == 0"
	case "false":
		return "0 != 0"
	case "bool":
		if l.lookup(name, token.NoPos) == types.Universe.Lookup(name) {
			return l.alias("", name)
		}
	}
	l.problem(&lowerError{pos, "the translation needs the predeclared " + name + ", which has another meaning here: rename what hides it"})
	return name
}

// fail stops the translation because of e, something that is not valid for a
// reason that the parser or the type checker reports. An Editor translation goes
// on.
func (l *lowerer) fail(e ast.Node) {
	l.needTypes()
	l.failed()
}

// failed stops the translation because of something that the type checker has
// reported. An Editor translation goes on.
func (l *lowerer) failed() {
	if l.mode != Editor {
		panic(errTypes)
	}
}

// problem stops the translation because of err. An Editor translation records
// it, and goes on.
func (l *lowerer) problem(err *lowerError) {
	if l.mode != Editor {
		panic(err)
	}
	l.problems = append(l.problems, err)
}

// Declarations.

func (l *lowerer) decl(d ast.Decl) {
	l.temps, l.numbers = 0, nil
	l.errs, l.errName, l.errTaken, l.enumErrs = 0, "", l.mentionsErr(d) || l.isGlobal("err"), nil
	switch d := d.(type) {
	case *ast.EnumDecl:
		l.closures = true
		l.enumDecl(d)
		l.closures = false
	case *ast.FuncDecl:
		if m := l.methods[d]; m != nil {
			l.enumMethod(d, m)
			return
		}
		if d.Body == nil {
			l.copy(d.Pos(), d.End())
			return
		}
		fn := l.newFunction(d.Type, d.Body)
		l.add(l.results(fn, d.Pos(), d.Body.Pos()))
		l.body(fn, d.Body)
	case *ast.GenDecl:
		if d.Tok != token.VAR {
			l.fail(d) // what has to be a constant is not
		}
		if d.Tok == token.TYPE {
			l.copy(d.Pos(), d.End())
			return
		}
		l.closures = true
		pos := d.Pos()
		for _, s := range d.Specs {
			s := s.(*ast.ValueSpec)
			l.knowTypes(s)
			if e := l.canonicalVar(s.Names, s.Values); e != nil {
				l.copy(pos, s.Pos())
				l.addVar(nil, s.Names[0], e)
			} else {
				l.add(l.operands(pos, s.End(), s.Values))
			}
			pos = s.End()
		}
		l.copy(pos, d.End())
		l.closures = false
	default:
		panic(fmt.Sprintf("transpile: unexpected %T", d))
	}
}

// canonicalVar returns the value of the variable that a statement declares, if
// it is an if or match expression, or nil. It is for a canonical translation:
// the statement can say the type of the variable or not.
func (l *lowerer) canonicalVar(names []*ast.Ident, values []ast.Expr) ast.Expr {
	if !l.canonical || len(names) != 1 || len(values) != 1 || conditional(values[0]) == nil {
		return nil
	}
	return values[0]
}

// addVar writes the declaration of the variable id with the value of e, without
// its type, after keyword.
func (l *lowerer) addVar(keyword code, id *ast.Ident, e ast.Expr) {
	c := l.expr(e)
	l.add(keyword)
	l.copy(id.Pos(), id.End())
	l.gen(" = ", id.End())
	l.add(c)
}

// knowTypes records the type that s, the declaration of variables, gives to
// its values.
func (l *lowerer) knowTypes(s *ast.ValueSpec) {
	if s.Type == nil || len(s.Names) != len(s.Values) {
		return
	}
	for _, v := range s.Values {
		if e := conditional(v); e != nil {
			l.known[e] = l.source(s.Type.Pos(), s.Type.End())
		}
	}
}

// newFunction returns what the code in a function of type typ and the given body, or
// nil, needs to know of it.
func (l *lowerer) newFunction(typ *ast.FuncType, body *ast.BlockStmt) *function {
	fn := &function{typ: typ}
	if typ.Results != nil {
		fn.results = typ.Results.NumFields()
	}
	l.nameError(fn, body)
	return fn
}

// inFunction calls write to write the code of the function fn. body is its
// body, or nil if it is an expression.
func (l *lowerer) inFunction(fn *function, body *ast.BlockStmt, write func()) {
	savedFn, savedArm, savedClosures := l.fn, l.arm, l.closures
	defer func() { l.fn, l.arm, l.closures = savedFn, savedArm, savedClosures }()
	l.fn, l.arm, l.closures = fn, nil, false
	if body != nil {
		ast.Inspect(body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit, *ast.LambdaExpr:
				return false
			case *ast.BranchStmt:
				if n.Tok == token.GOTO {
					fn.hasGoto = true
				}
			}
			return !fn.hasGoto
		})
	}
	write()
}

// body writes the body of the function fn.
func (l *lowerer) body(fn *function, body *ast.BlockStmt) {
	l.inFunction(fn, body, func() {
		if l.mode == reference && fn.results > 0 && l.changes[body] {
			l.caught(fn, body, func() { l.funcBlock(fn, body) })
			return
		}
		l.funcBlock(fn, body)
	})
}

// caught writes the body n of the function fn in a reference translation, where the "?" is a panic:
// the test has a function that recovers from it. write writes the block.
func (l *lowerer) caught(fn *function, n ast.Node, write func()) {
	l.gen(fmt.Sprintf("{ return catch%d(func() ", fn.results), n.Pos())
	if fn.typ != nil {
		l.add(l.results(fn, fn.typ.Results.Pos(), fn.typ.Results.End()).repeat())
	} else {
		l.gen("("+strings.Join(fn.withName(l.typeTexts(l.resultTypes(), n.Pos())), ", ")+")", n.Pos())
	}
	write()
	l.gen(") }", n.End())
}

// funcBlock writes body, that of the function fn.
func (l *lowerer) funcBlock(fn *function, body *ast.BlockStmt) {
	l.copy(body.Lbrace, body.Lbrace+1)
	if fn.pointer != "" {
		l.gen(" "+fn.pointer+" := &"+fn.failure+"; ", body.Lbrace+1)
	}
	l.testsAtStart(body)
	l.beginsBlock(body.List)
	l.blockEnd(body)
}

// testsAtStart writes, at the beginning of body, that of a function, the variables with another
// name for what makes the test fail, where another variable hides it.
func (l *lowerer) testsAtStart(body *ast.BlockStmt) {
	for _, t := range l.hiddenTests[body] {
		value := t.Name()
		if l.needsPointer(t) {
			value = "&" + value
		}
		l.gen(" "+l.testNames[t]+" := "+value+"; ", body.Lbrace+1)
	}
}
