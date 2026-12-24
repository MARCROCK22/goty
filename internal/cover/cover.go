// Copyright 2013 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package cover

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"github.com/MARCROCK22/goty/internal/cover/coverage"
	"github.com/MARCROCK22/goty/internal/cover/coverage/encodemeta"
	"github.com/MARCROCK22/goty/internal/cover/coverage/slicewriter"
	"github.com/MARCROCK22/goty/internal/cover/edit"
	"github.com/MARCROCK22/goty/internal/syntax/ast" // goty: instead of go/ast, like the other two
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	atomicPackagePath = "sync/atomic"
	atomicPackageName = "_cover_atomic_"
)

// Package holds package-specific state.
//
// goty: it also holds what cmd/cover keeps in global variables, the values of
// its flags among them.
type Package struct {
	mdb            *encodemeta.CoverageMetaDataBuilder
	counterLengths []int

	mode        string                     // coverage mode: set, count, atomic
	varVar      string                     // name of coverage variable to generate
	config      CoverPkgConfig             // params from the config file
	counterStmt func(*File, string) string // nil if functions are not instrumented
	cmode       coverage.CounterMode
	cgran       coverage.CounterGranularity
	seenPos2    map[pos2]bool // tracks whether we have seen a token.Position pair
}

// Function holds func-specific state.
type Func struct {
	units      []coverage.CoverableUnit
	counterVar string
}

// File is a wrapper for the state of a file used in the parser.
// The basic parse tree walker is a method of this type.
type File struct {
	fset    *token.FileSet
	name    string // Name of file.
	src     *Source
	astFile *ast.File
	content []byte
	edit    *edit.Buffer
	mdb     *encodemeta.CoverageMetaDataBuilder
	fn      Func
	pkg     *Package
	returns map[*ast.TryExpr]bool // goty: see findChains
}

// Range represents a contiguous range of executable code within a basic block.
type Range struct {
	pos token.Pos
	end token.Pos
}

// codeRanges analyzes a block range and returns the sub-ranges that contain
// executable code, excluding comment-only and blank lines.
// If no executable code is found, it returns a single zero-width range at
// start, so that callers always get at least one range (required by pkgcfg
// mode, which needs a counter unit for every function body).
func (f *File) codeRanges(start, end token.Pos) []Range {
	var (
		startOffset = f.offset(start)
		endOffset   = f.offset(end)
		src         = f.content[startOffset:endOffset]
		origFile    = f.fset.File(start)
	)

	// Create a temporary File for scanning this block.
	// We use a separate file because we're scanning a slice of the
	// original source, so positions in scanFile are relative to the
	// block start, not the original file.
	scanFile := token.NewFileSet().AddFile("", -1, len(src))

	var s scanner.Scanner
	s.Init(scanFile, src, nil, 0)

	// Build ranges in a single pass through the token stream.
	// We track the last line known to contain code (prevEndLine).
	// When the next token appears on a line beyond prevEndLine+1,
	// a gap (comment or blank lines) has been detected: close the
	// current range and start a new one. Using the token's position
	// directly (rather than the line start) ensures counter insertion
	// lands after any closing "*/" on that line.
	var ranges []Range
	var codeStart token.Pos // start of current code range (in origFile)
	prevEndLine := 0        // last line with code; 0 means no code yet

	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}

		// Skip braces and automatic semicolons: braces are block
		// delimiters, not executable code. The Go spec
		// (https://go.dev/ref/spec#Semicolons) requires the scanner
		// to insert semicolons (with lit == "\n") after }, ), ], etc.
		// These are always on lines already marked by real tokens,
		// except for lone "}" lines. Skipping both prevents a lone
		// "}" from being treated as a separate code range, which
		// would cause counter insertion after return statements.
		if tok == token.LBRACE || tok == token.RBRACE {
			continue
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}

		// Use PositionFor with adjusted=false to ignore //line directives.
		startLine := scanFile.PositionFor(pos, false).Line
		endLine := startLine
		if tok == token.STRING || tok == token.ILLEGAL { // goty: the text of $`...{x}...` is ILLEGAL tokens
			// Only string literals can span multiple lines.
			// TODO(adonovan): simplify when https://go.dev/issue/74958 is resolved.
			endLine = scanFile.PositionFor(pos+token.Pos(len(lit)), false).Line
		}

		if prevEndLine == 0 {
			// First code token — start the first range.
			codeStart = origFile.Pos(startOffset + scanFile.Offset(pos))
		} else if startLine > prevEndLine+1 {
			// Gap detected — close previous range, start new one.
			codeEnd := origFile.Pos(startOffset + scanFile.Offset(scanFile.LineStart(prevEndLine+1)))
			ranges = append(ranges, Range{pos: codeStart, end: codeEnd})
			codeStart = origFile.Pos(startOffset + scanFile.Offset(pos))
		}

		if endLine > prevEndLine {
			prevEndLine = endLine
		}
	}

	// Close any open code range at the end.
	if prevEndLine > 0 {
		if prevEndLine < scanFile.LineCount() {
			// There are non-code lines after the last code line
			// (e.g., a lone "}"). Close at the next line's start.
			codeEnd := origFile.Pos(startOffset + scanFile.Offset(scanFile.LineStart(prevEndLine+1)))
			ranges = append(ranges, Range{pos: codeStart, end: codeEnd})
		} else {
			ranges = append(ranges, Range{pos: codeStart, end: end})
		}
	}

	// If no code was found, return a zero-width range so that callers
	// still get a counter (needed for pkgcfg function registration)
	// but the range doesn't visually cover any source lines.
	if len(ranges) == 0 {
		return []Range{{pos: start, end: start}}
	}

	return ranges
}

// insideStatement reports whether pos falls strictly inside
// (not at the start of) any statement in stmts.
func insideStatement(pos token.Pos, stmts []ast.Stmt) bool {
	// Binary search for the first statement starting at or after pos.
	i, _ := slices.BinarySearchFunc(stmts, pos, func(s ast.Stmt, p token.Pos) int {
		return cmp.Compare(s.Pos(), p)
	})
	// Check if pos falls inside the preceding statement.
	return i > 0 && pos < stmts[i-1].End()
}

// mergeRangesWithinStatements merges consecutive ranges when a later range's
// start position falls strictly inside a statement. This prevents counter
// insertion inside multi-line statements such as const (...) blocks.
type rangeWithStatements struct {
	Range
	numStmt int
}

func mergeRangesWithinStatements(ranges []Range, stmts []ast.Stmt) []rangeWithStatements {
	merged := make([]rangeWithStatements, 0, len(ranges))
	for _, r := range ranges {
		// Statements are sorted by source position, so use binary search to
		// find the statements whose positions fall within this range.
		first, _ := slices.BinarySearchFunc(stmts, r.pos, func(s ast.Stmt, p token.Pos) int {
			return cmp.Compare(s.Pos(), p)
		})
		last, _ := slices.BinarySearchFunc(stmts, r.end, func(s ast.Stmt, p token.Pos) int {
			return cmp.Compare(s.Pos(), p)
		})
		numStmt := last - first

		if len(merged) > 0 && insideStatement(r.pos, stmts) {
			// Extend the previous range to cover this one.
			last := &merged[len(merged)-1]
			last.end = r.end
			last.numStmt += numStmt
		} else {
			merged = append(merged, rangeWithStatements{Range: r, numStmt: numStmt})
		}
	}
	return merged
}

// findText finds text in the original source, starting at pos.
// It correctly skips over comments and assumes it need not
// handle quoted strings.
// It returns a byte offset within f.src.
func (f *File) findText(pos token.Pos, text string) int {
	b := []byte(text)
	start := f.offset(pos)
	i := start
	s := f.content
	for i < len(s) {
		if bytes.HasPrefix(s[i:], b) {
			return i
		}
		if i+2 <= len(s) && s[i] == '/' && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if i+2 <= len(s) && s[i] == '/' && s[i+1] == '*' {
			for i += 2; ; i++ {
				if i+2 > len(s) {
					return 0
				}
				if s[i] == '*' && s[i+1] == '/' {
					i += 2
					break
				}
			}
			continue
		}
		i++
	}
	return -1
}

// Visit implements the ast.Visitor interface.
func (f *File) Visit(node ast.Node) ast.Visitor {
	switch n := node.(type) {
	case *ast.BlockStmt:
		// If it's a switch or select, the body is a list of case clauses; don't tag the block itself.
		if len(n.List) > 0 {
			switch n.List[0].(type) {
			case *ast.CaseClause: // switch
				for _, n := range n.List {
					clause := n.(*ast.CaseClause)
					f.addCounters(clause.Colon+1, clause.Colon+1, clause.End(), clause.Body, false)
				}
				return f
			case *ast.CommClause: // select
				for _, n := range n.List {
					clause := n.(*ast.CommClause)
					f.addCounters(clause.Colon+1, clause.Colon+1, clause.End(), clause.Body, false)
				}
				return f
			}
		}
		f.addCounters(n.Lbrace, n.Lbrace+1, n.Rbrace+1, n.List, true) // +1 to step past closing brace.
	case *ast.IfStmt:
		if n.Init != nil {
			ast.Walk(f, n.Init)
		}
		ast.Walk(f, n.Cond)
		ast.Walk(f, n.Body)
		if n.Else == nil {
			return nil
		}
		// The elses are special, because if we have
		//	if x {
		//	} else if y {
		//	}
		// we want to cover the "if y". To do this, we need a place to drop the counter,
		// so we add a hidden block:
		//	if x {
		//	} else {
		//		if y {
		//		}
		//	}
		elseOffset := f.findText(n.Body.End(), "else")
		if elseOffset < 0 {
			panic("lost else")
		}
		f.insert(elseOffset+4, "{")
		f.insert(f.offset(n.Else.End()), "}")

		// We just created a block, now walk it.
		// Adjust the position of the new block to start after
		// the "else". That will cause it to follow the "{"
		// we inserted above.
		pos := f.fset.File(n.Body.End()).Pos(elseOffset + 4)
		switch stmt := n.Else.(type) {
		case *ast.IfStmt:
			block := &ast.BlockStmt{
				Lbrace: pos,
				List:   []ast.Stmt{stmt},
				Rbrace: stmt.End(),
			}
			n.Else = block
		case *ast.BlockStmt:
			stmt.Lbrace = pos
		default:
			panic("unexpected node type in if")
		}
		ast.Walk(f, n.Else)
		return nil
	case *ast.SelectStmt:
		// Don't annotate an empty select - creates a syntax error.
		if n.Body == nil || len(n.Body.List) == 0 {
			return nil
		}
	case *ast.SwitchStmt:
		// Don't annotate an empty switch - creates a syntax error.
		if n.Body == nil || len(n.Body.List) == 0 {
			if n.Init != nil {
				ast.Walk(f, n.Init)
			}
			if n.Tag != nil {
				ast.Walk(f, n.Tag)
			}
			return nil
		}
	case *ast.TypeSwitchStmt:
		// Don't annotate an empty type switch - creates a syntax error.
		if n.Body == nil || len(n.Body.List) == 0 {
			if n.Init != nil {
				ast.Walk(f, n.Init)
			}
			ast.Walk(f, n.Assign)
			return nil
		}
	case *ast.FuncDecl:
		// Don't annotate functions with blank names - they cannot be executed.
		// Similarly for bodyless funcs.
		if n.Name.Name == "_" || n.Body == nil {
			return nil
		}
		fname := n.Name.Name
		// Skip AddUint32 and StoreUint32 if we're instrumenting
		// sync/atomic itself in atomic mode (out of an abundance of
		// caution), since as part of the instrumentation process we
		// add calls to AddUint32/StoreUint32, and we don't want to
		// somehow create an infinite loop.
		//
		// Note that in the current implementation (Go 1.20) both
		// routines are assembly stubs that forward calls to the
		// internal/runtime/atomic equivalents, hence the infinite
		// loop scenario is purely theoretical (maybe if in some
		// future implementation one of these functions might be
		// written in Go). See #57445 for more details.
		if f.pkg.atomicOnAtomic() && (fname == "AddUint32" || fname == "StoreUint32") {
			return nil
		}
		// Determine proper function or method name.
		if r := n.Recv; r != nil && len(r.List) == 1 {
			t := r.List[0].Type
			star := ""
			if p, _ := t.(*ast.StarExpr); p != nil {
				t = p.X
				star = "*"
			}
			if p, _ := t.(*ast.Ident); p != nil {
				fname = star + p.Name + "." + fname
			}
		}
		walkBody := true
		f.preFunc(n, fname)
		if f.pkg.config.Granularity == "perfunc" {
			walkBody = false
		}
		if walkBody {
			ast.Walk(f, n.Body)
		}
		flit := false
		f.postFunc(n, fname, flit, n.Body)
		return nil
	case *ast.FuncLit:
		// For function literals enclosed in functions, just glom the
		// code for the literal in with the enclosing function (for now).
		if f.fn.counterVar != "" {
			return f
		}

		// Hack: function literals aren't named in the go/ast representation,
		// and we don't know what name the compiler will choose. For now,
		// just make up a descriptive name.
		pos := n.Pos()
		p := f.fset.File(pos).Position(pos)
		fname := fmt.Sprintf("func.L%d.C%d", p.Line, p.Column)
		f.preFunc(n, fname)
		if f.pkg.config.Granularity != "perfunc" {
			ast.Walk(f, n.Body)
		}
		flit := true
		f.postFunc(n, fname, flit, n.Body)
		return nil

	// goty: each branch of an if expression is a block, as if it were a
	// statement.
	case *ast.IfExpr:
		return f.visitExpr(n, "if", nil)
	case *ast.Branch:
		f.addCounters(n.Lbrace, n.Lbrace+1, n.Rbrace+1, []ast.Stmt{&ast.ExprStmt{X: n.X}}, true)

	// goty: and so is each arm of a match, as if it were a case of a switch.
	// One with braces has a block already.
	case *ast.MatchExpr:
		return f.visitExpr(n, "match", nil)
	case *ast.Arm:
		if n.X != nil {
			f.addCounters(n.Arrow+2, n.X.Pos(), n.X.End(), []ast.Stmt{&ast.ExprStmt{X: n.X}}, false)
		} else if s := n.Stmt(); s != nil { // its block has no braces
			f.addCounters(n.Arrow+2, s.Pos(), s.End(), []ast.Stmt{s}, false)
			for _, p := range n.Patterns {
				ast.Walk(f, p)
			}
			if n.Guard != nil {
				ast.Walk(f, n.Guard)
			}
			ast.Walk(f, s)
			return nil
		}

	// goty: what a "?" does with an error is a block with one statement, that
	// of the if statement that would be in Go.
	case *ast.TryExpr:
		if n.Chain != nil {
			break // see findChains
		}
		var x ast.Expr = &ast.BadExpr{From: n.Question, To: n.End()}
		if n.Context != nil {
			x = n.Context
		}
		f.addCounters(n.Question, n.Question+1, n.End(), []ast.Stmt{&ast.ExprStmt{X: x}}, true)

	// goty: the right of a "??" is a block too.
	case *ast.CoalesceExpr:
		if f.fn.counterVar == "" {
			return f.visitExpr(n, "coalesce", nil)
		}
		f.addCounters(n.Y.Pos(), n.OpPos+2, n.Y.End(), []ast.Stmt{&ast.ExprStmt{X: n.Y}}, false)

	// goty: and that of a "??=", which is always in a function.
	case *ast.AssignStmt:
		if n.Coalesce && len(n.Rhs) == 1 {
			y := n.Rhs[0]
			f.addCounters(y.Pos(), n.TokPos+3, y.End(), []ast.Stmt{&ast.ExprStmt{X: y}}, false)
		}

	// goty: so is the call of an errdefer. The body of a function literal is one
	// already.
	case *ast.DeferStmt:
		if n.OnError && !callsFuncLit(n.Call) {
			f.addCounters(n.Call.Pos(), n.Defer+token.Pos(len("errdefer")), n.Call.End(), []ast.Stmt{&ast.ExprStmt{X: n.Call}}, false)
		}

	// goty: a lambda is a function literal. If its body is an expression, that
	// is a block.
	case *ast.LambdaExpr:
		if n.IsBody() { // see GoForExpr
			return f
		}
		if f.fn.counterVar == "" {
			return f.visitExpr(n, "func", n.Body)
		}
		if n.X != nil {
			f.addCounters(n.Arrow+2, n.X.Pos(), n.X.End(), []ast.Stmt{&ast.ExprStmt{X: n.X}}, false)
		}

	// goty: the body of a loop for all the elements at the same time is a block, as that of
	// another loop. If it is an expression, it is one with a statement.
	case *ast.GoForExpr:
		if f.fn.counterVar == "" {
			return f.visitExpr(n, "go for", nil)
		}
		if x := n.Body.X; x != nil {
			f.addCounters(x.Pos(), x.Pos(), x.End(), []ast.Stmt{&ast.ExprStmt{X: x}}, false)
		}

	// goty: the message of a variant of an enum of errors is a block, that of its method Error.
	case *ast.EnumDecl:
		if !n.IsError() {
			break
		}
		for _, v := range n.Variants {
			if v.Value == nil {
				continue
			}
			fname := n.Name.Name + v.Name.Name + ".Error"
			f.preFunc(v.Value, fname)
			if f.pkg.config.Granularity != "perfunc" {
				f.addCounters(v.Value.Pos(), v.Value.Pos(), v.Value.End(), []ast.Stmt{&ast.ExprStmt{X: v.Value}}, false)
				ast.Walk(f, v.Value)
			}
			f.postFunc(v.Value, fname, false, nil)
		}
		return nil
	}
	return f
}

// visitExpr visits n, an expression with blocks. If it is outside functions, it
// is a function, with a name that begins with kind, as function literals are.
// body is its body, if it has one in braces.
//
// goty: it is not in cmd/cover.
func (f *File) visitExpr(n ast.Expr, kind string, body *ast.BlockStmt) ast.Visitor {
	if f.fn.counterVar != "" {
		return f
	}
	p := f.fset.Position(n.Pos())
	fname := fmt.Sprintf("%s.L%d.C%d", kind, p.Line, p.Column)
	f.preFunc(n, fname)
	if f.pkg.config.Granularity != "perfunc" {
		ast.Walk(f, n)
	}
	flit := true
	f.postFunc(n, fname, flit, body)
	return nil
}

func (p *Package) mkCounterVarName(idx int) string {
	return fmt.Sprintf("%s_%d", p.varVar, idx)
}

func (p *Package) mkPackageIdVar() string {
	return p.varVar + "P"
}

func (p *Package) mkMetaVar() string {
	return p.varVar + "M"
}

func (p *Package) mkPackageIdExpression() string {
	ppath := p.config.PkgPath
	if hcid := coverage.HardCodedPkgID(ppath); hcid != -1 {
		return fmt.Sprintf("uint32(%d)", uint32(hcid))
	}
	return p.mkPackageIdVar()
}

func (f *File) preFunc(fn ast.Node, fname string) {
	f.fn.units = f.fn.units[:0]

	// create a new counter variable for this function.
	cv := f.pkg.mkCounterVarName(len(f.pkg.counterLengths))
	f.fn.counterVar = cv
}

func (f *File) postFunc(fn ast.Node, funcname string, flit bool, body *ast.BlockStmt) {

	// Tack on single counter write if we are in "perfunc" mode.
	singleCtr := ""
	if f.pkg.config.Granularity == "perfunc" {
		singleCtr = "; " + f.newCounter(fn.Pos(), fn.Pos(), 1)
	}

	// record the length of the counter var required.
	nc := len(f.fn.units) + coverage.FirstCtrOffset
	f.pkg.counterLengths = append(f.pkg.counterLengths, nc)

	// FIXME: for windows, do we want "\" and not "/"? Need to test here.
	// Currently filename is formed as packagepath + "/" + basename.
	fnpos := f.fset.Position(fn.Pos())
	ppath := f.pkg.config.PkgPath
	filename := ppath + "/" + filepath.Base(fnpos.Filename)

	// The convention for cmd/cover is that if the go command that
	// kicks off coverage specifies a local import path (e.g. "go test
	// -cover ./thispackage"), the tool will capture full pathnames
	// for source files instead of relative paths, which tend to work
	// more smoothly for "go tool cover -html". See also issue #56433
	// for more details.
	if f.pkg.config.Local {
		filename = f.name
	}

	// Hand off function to meta-data builder.
	fd := coverage.FuncDesc{
		Funcname: funcname,
		Srcfile:  filename,
		Units:    f.fn.units,
		Lit:      flit,
	}
	funcId := f.mdb.AddFunc(fd)

	hookWrite := func(cv string, which int, val string) string {
		return fmt.Sprintf("%s[%d] = %s", cv, which, val)
	}
	if f.pkg.mode == "atomic" {
		hookWrite = func(cv string, which int, val string) string {
			return fmt.Sprintf("%sStoreUint32(&%s[%d], %s)",
				f.pkg.atomicPackagePrefix(), cv, which, val)
		}
	}

	// Generate the registration hook sequence for the function. This
	// sequence looks like
	//
	//   counterVar[0] = <num_units>
	//   counterVar[1] = pkgId
	//   counterVar[2] = fnId
	//
	cv := f.fn.counterVar
	regHook := hookWrite(cv, 0, strconv.Itoa(len(f.fn.units))) + " ; " +
		hookWrite(cv, 1, f.pkg.mkPackageIdExpression()) + " ; " +
		hookWrite(cv, 2, strconv.Itoa(int(funcId))) + singleCtr

	// Insert the registration sequence into the function. We want this sequence to
	// appear before any counter updates, so use a hack to ensure that this edit
	// applies before the edit corresponding to the prolog counter update.

	if body == nil {
		// goty: the function is an if or match expression, a lambda whose body is an
		// expression, or the message of an error.
		pos := fn.Pos()
		if l, ok := fn.(*ast.LambdaExpr); ok {
			pos = l.X.Pos()
		}
		f.insert(f.offset(pos), regHook+" ; ")
		f.fn.counterVar = ""
		return
	}

	boff := f.offset(body.Pos())
	ipos := f.fset.File(body.Pos()).Pos(boff)
	ip := f.offset(ipos)
	for _, i := range f.insertions(ip + 1) { // goty: there can be a translation
		f.edit.Replace(i-1, i, string(f.content[ipos-1])+regHook+" ; ")
	}

	f.fn.counterVar = ""
}

// insertions returns where to write in the output what goes before an offset
// of the source.
//
// goty: in cmd/cover, that is the offset.
func (f *File) insertions(off int) []int {
	if f.src.Translation != nil {
		return f.src.Translation.Insertions(off)
	}
	return []int{off}
}

// insert writes text before the code at an offset of the source.
//
// goty: cmd/cover calls f.edit.Insert.
func (f *File) insert(off int, text string) {
	for _, i := range f.insertions(off) {
		f.edit.Insert(i, text)
	}
}

// annotate instruments the source files of a package.
//
// goty: it is a method of the package that Main made, reads the files through
// source and returns errors instead of exiting.
func (p *Package) annotate(names []string, outputfiles []string, source func(string) (*Source, error)) error {
	for k, name := range names {
		src, err := source(name)
		if err != nil {
			return err
		}
		if strings.ContainsAny(src.Name+src.LineName, "\r\n") {
			// annotateFile uses '//line' directives, which don't permit newlines.
			return fmt.Errorf("input path contains newline character: %q", name)
		}
		var out bytes.Buffer
		if err := p.annotateFile(src, &out); err != nil {
			return err
		}
		if err := os.WriteFile(outputfiles[k], out.Bytes(), 0666); err != nil {
			return err
		}
	}
	return nil
}

func (p *Package) annotateFile(src *Source, fd io.Writer) error {
	fset := token.NewFileSet()
	name, content := src.Name, src.Content
	output := content // goty: what to instrument
	if t := src.Translation; t != nil {
		output = t.Content
		if t.Broken {
			fmt.Fprintf(fd, "//line %s:1:1\n%s", src.LineName, output)
			return nil
		}
	}
	parsedFile, err := parser.ParseFile(fset, name, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("%s: %s", name, err)
	}

	file := &File{
		fset:    fset,
		name:    name,
		src:     src,
		content: content,
		edit:    edit.NewBuffer(output),
		astFile: parsedFile,
		mdb:     p.mdb,
		pkg:     p,
	}

	file.findChains() // goty:

	if p.mode == "atomic" {
		// Add import of sync/atomic immediately after package clause.
		// We do this even if there is an existing import, because the
		// existing import may be shadowed at any given place we want
		// to refer to it, and our name (_cover_atomic_) is less likely to
		// be shadowed. The one exception is if we're visiting the
		// sync/atomic package itself, in which case we can refer to
		// functions directly without an import prefix. See also #57445.
		if p.config.PkgPath != "sync/atomic" {
			file.insert(file.offset(file.astFile.Name.End()),
				fmt.Sprintf("; import %s %q", atomicPackageName, atomicPackagePath))
		}
	}
	if p.config.PkgName == "main" {
		file.insert(file.offset(file.astFile.Name.End()),
			"; import _ \"runtime/coverage\"")
	}

	if p.counterStmt != nil {
		ast.Walk(file, file.astFile)
	}
	newContent := file.edit.Bytes()

	fmt.Fprintf(fd, "//line %s:1:1\n", src.LineName) // goty: LineName
	fd.Write(newContent)

	// Emit a reference to the atomic package to avoid
	// import and not used error when there's no code in a file.
	if p.mode == "atomic" {
		fmt.Fprintf(fd, "\nvar _ = %sLoadUint32\n", p.atomicPackagePrefix())
	}
	return nil
}

// setCounterStmt returns the expression: __count[23] = 1.
func setCounterStmt(f *File, counter string) string {
	return fmt.Sprintf("%s = 1", counter)
}

// incCounterStmt returns the expression: __count[23]++.
func incCounterStmt(f *File, counter string) string {
	return fmt.Sprintf("%s++", counter)
}

// atomicCounterStmt returns the expression: atomic.AddUint32(&__count[23], 1)
func atomicCounterStmt(f *File, counter string) string {
	return fmt.Sprintf("%sAddUint32(&%s, 1)", f.pkg.atomicPackagePrefix(), counter)
}

// newCounter creates a new counter expression of the appropriate form.
func (f *File) newCounter(start, end token.Pos, numStmt int) string {
	slot := len(f.fn.units) + coverage.FirstCtrOffset
	if f.fn.counterVar == "" {
		panic("internal error: counter var unset")
	}
	stmt := f.pkg.counterStmt(f, fmt.Sprintf("%s[%d]", f.fn.counterVar, slot))
	stpos := f.position(start)
	enpos := f.position(end)
	stpos, enpos = f.pkg.dedup(stpos, enpos)
	unit := coverage.CoverableUnit{
		StLine:  uint32(stpos.Line),
		StCol:   uint32(stpos.Column),
		EnLine:  uint32(enpos.Line),
		EnCol:   uint32(enpos.Column),
		NxStmts: uint32(numStmt),
	}
	f.fn.units = append(f.fn.units, unit)
	return stmt
}

// addCounters takes a list of statements and adds counters to the beginning of
// each basic block at the top level of that list. For instance, given
//
//	S1
//	if cond {
//		S2
//	}
//	S3
//
// counters will be added before S1 and before S3. The block containing S2
// will be visited in a separate call.
// TODO: Nested simple blocks get unnecessary (but correct) counters
func (f *File) addCounters(pos, insertPos, blockEnd token.Pos, list []ast.Stmt, extendToClosingBrace bool) {
	// Special case: make sure we add a counter to an empty block. Can't do this below
	// or we will add a counter to an empty statement list after, say, a return statement.
	if len(list) == 0 {
		r := f.codeRanges(insertPos, blockEnd)[0]
		f.insert(f.offset(r.pos), f.newCounter(r.pos, r.end, 0)+";")
		return
	}
	// Make a copy of the list, as we may mutate it and should leave the
	// existing list intact.
	list = append([]ast.Stmt(nil), list...)
	// We have a block (statement list), but it may have several basic blocks due to the
	// appearance of statements that affect the flow of control.
	for {
		// Find first statement that affects flow of control (break, continue, if, etc.).
		// It will be the last statement of this basic block.
		var last int
		end := blockEnd
		for last = 0; last < len(list); last++ {
			stmt := list[last]
			end = f.statementBoundary(stmt)
			if f.endsBasicSourceBlock(stmt) {
				// If it is a labeled statement, we need to place a counter between
				// the label and its statement because it may be the target of a goto
				// and thus start a basic block. That is, given
				//	foo: stmt
				// we need to create
				//	foo: ; stmt
				// and mark the label as a block-terminating statement.
				// The result will then be
				//	foo: COUNTER[n]++; stmt
				// However, we can't do this if the labeled statement is already
				// a control statement, such as a labeled for.
				if label, isLabel := stmt.(*ast.LabeledStmt); isLabel && !f.isControl(label.Stmt) {
					newLabel := *label
					newLabel.Stmt = &ast.EmptyStmt{
						Semicolon: label.Stmt.Pos(),
						Implicit:  true,
					}
					end = label.Pos() // Previous block ends before the label.
					list[last] = &newLabel
					// Open a gap and drop in the old statement, now without a label.
					list = append(list, nil)
					copy(list[last+1:], list[last:])
					list[last+1] = label.Stmt
				}
				last++
				extendToClosingBrace = false // Block is broken up now.
				break
			}
		}
		if extendToClosingBrace {
			end = blockEnd
		}
		if pos != end { // Can have no source to cover if e.g. blocks abut.
			// Create counters only for executable code ranges.
			// Merge back ranges that fall inside a statement to avoid
			// inserting counters inside multi-line constructs (e.g. const blocks).
			for i, r := range mergeRangesWithinStatements(f.codeRanges(pos, end), list[:last]) {
				insertOffset := f.offset(r.pos)
				if i == 0 {
					insertOffset = f.offset(insertPos)
				}
				f.insert(insertOffset, f.newCounter(r.pos, r.end, r.numStmt)+";")
			}
		}
		list = list[last:]
		if len(list) == 0 {
			break
		}
		pos = list[0].Pos()
		insertPos = pos
	}
}

// hasFuncLiteral reports the existence and position of the first func literal
// in the node, if any. If a func literal appears, it usually marks the termination
// of a basic block because the function body is itself a block.
// Therefore we draw a line at the start of the body of the first function literal we find.
// TODO: what if there's more than one? Probably doesn't matter much.
func hasFuncLiteral(n ast.Node) (bool, token.Pos) {
	if n == nil {
		return false, 0
	}
	var literal funcLitFinder
	ast.Walk(&literal, n)
	return literal.found(), token.Pos(literal)
}

// statementBoundary finds the location in s that terminates the current basic
// block in the source.
func (f *File) statementBoundary(s ast.Stmt) token.Pos {
	// Control flow statements are easy.
	switch s := s.(type) {
	case *ast.BlockStmt:
		// Treat blocks like basic blocks to avoid overlapping counters.
		return s.Lbrace
	case *ast.IfStmt:
		found, pos := hasFuncLiteral(s.Init)
		if found {
			return pos
		}
		found, pos = hasFuncLiteral(s.Cond)
		if found {
			return pos
		}
		return s.Body.Lbrace
	case *ast.ForStmt:
		found, pos := hasFuncLiteral(s.Init)
		if found {
			return pos
		}
		found, pos = hasFuncLiteral(s.Cond)
		if found {
			return pos
		}
		found, pos = hasFuncLiteral(s.Post)
		if found {
			return pos
		}
		return s.Body.Lbrace
	case *ast.LabeledStmt:
		return f.statementBoundary(s.Stmt)
	case *ast.RangeStmt:
		// goty: cmd/cover does not look here.
		if f.astFile.Goty {
			for _, e := range []ast.Expr{s.Key, s.Value} {
				if e != nil {
					if found, pos := hasFuncLiteral(e); found {
						return pos
					}
				}
			}
		}
		found, pos := hasFuncLiteral(s.X)
		if found {
			return pos
		}
		return s.Body.Lbrace
	case *ast.SwitchStmt:
		found, pos := hasFuncLiteral(s.Init)
		if found {
			return pos
		}
		found, pos = hasFuncLiteral(s.Tag)
		if found {
			return pos
		}
		return s.Body.Lbrace
	case *ast.SelectStmt:
		return s.Body.Lbrace
	case *ast.TypeSwitchStmt:
		found, pos := hasFuncLiteral(s.Init)
		if found {
			return pos
		}
		if f.astFile.Goty { // goty: cmd/cover does not look here
			if found, pos := hasFuncLiteral(s.Assign); found {
				return pos
			}
		}
		return s.Body.Lbrace
	}
	// If not a control flow statement, it is a declaration, expression, call, etc. and it may have a function literal.
	// If it does, that's tricky because we want to exclude the body of the function from this block.
	// Draw a line at the start of the body of the first function literal we find.
	// TODO: what if there's more than one? Probably doesn't matter much.
	found, pos := hasFuncLiteral(s)
	if found {
		return pos
	}
	return s.End()
}

// endsBasicSourceBlock reports whether s changes the flow of control: break, if, etc.,
// or if it's just problematic, for instance contains a function literal, which will complicate
// accounting due to the block-within-an expression.
func (f *File) endsBasicSourceBlock(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.BlockStmt:
		// Treat blocks like basic blocks to avoid overlapping counters.
		return true
	case *ast.BranchStmt:
		return true
	case *ast.ForStmt:
		return true
	case *ast.IfStmt:
		return true
	case *ast.LabeledStmt:
		return true // A goto may branch here, starting a new basic block.
	case *ast.RangeStmt:
		return true
	case *ast.SwitchStmt:
		return true
	case *ast.SelectStmt:
		return true
	case *ast.TypeSwitchStmt:
		return true
	case *ast.ExprStmt:
		// Calls to panic change the flow.
		// We really should verify that "panic" is the predefined function,
		// but without type checking we can't and the likelihood of it being
		// an actual problem is vanishingly small.
		if call, ok := s.X.(*ast.CallExpr); ok {
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "panic" && len(call.Args) == 1 {
				return true
			}
		}
		// goty: so does the "?" that always returns.
		if t, ok := ast.Unparen(s.X).(*ast.TryExpr); ok && f.returns[t] {
			return true
		}
	}
	found, _ := hasFuncLiteral(s)
	return found
}

// isControl reports whether s is a control statement that, if labeled, cannot be
// separated from its label.
func (f *File) isControl(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.SelectStmt, *ast.TypeSwitchStmt:
		return true
	}
	return false
}

// funcLitFinder implements the ast.Visitor pattern to find the location of any
// function literal in a subtree.
type funcLitFinder token.Pos

func (f *funcLitFinder) Visit(node ast.Node) (w ast.Visitor) {
	if f.found() {
		return nil // Prune search.
	}
	switch n := node.(type) {
	case *ast.FuncLit:
		*f = funcLitFinder(n.Body.Lbrace)
		return nil // Prune search.
	case *ast.LambdaExpr:
		// goty: it is a function literal too.
		if *f = funcLitFinder(n.Arrow + 2); n.Body != nil {
			*f = funcLitFinder(n.Body.Lbrace)
		}
		return nil
	case *ast.Branch:
		// goty: the block of a branch of an if expression is like the body of a
		// function literal.
		*f = funcLitFinder(n.Lbrace)
		return nil
	case *ast.GoForExpr:
		// goty: and so is that of a loop for all the elements at the same time.
		if n.Limit != nil {
			ast.Walk(f, n.Limit)
		}
		if !f.found() {
			ast.Walk(f, n.X)
		}
		if !f.found() {
			*f = funcLitFinder(n.Lbrace)
		}
		return nil
	case *ast.MatchExpr:
		// goty: the blocks of a match are in its braces.
		if ast.Walk(f, n.X); !f.found() {
			*f = funcLitFinder(n.Lbrace)
		}
		return nil
	case *ast.TryExpr:
		if n.Chain != nil {
			break // see findChains
		}
		// goty: and so is what a "?" does with an error.
		if ast.Walk(f, n.X); !f.found() {
			*f = funcLitFinder(n.Question)
		}
		return nil
	case *ast.CoalesceExpr:
		// goty: and the right of a "??".
		if ast.Walk(f, n.X); !f.found() {
			*f = funcLitFinder(n.Y.Pos())
		}
		return nil
	case *ast.AssignStmt:
		// goty: and that of a "??=".
		if n.Coalesce && len(n.Lhs) == 1 && len(n.Rhs) == 1 {
			if ast.Walk(f, n.Lhs[0]); !f.found() {
				*f = funcLitFinder(n.Rhs[0].Pos())
			}
			return nil
		}
	case *ast.DeferStmt:
		// goty: and the call of an errdefer.
		if n.OnError && !callsFuncLit(n.Call) {
			*f = funcLitFinder(n.Call.Pos())
			return nil
		}
	}
	return f
}

// callsFuncLit reports whether what call calls is a function literal.
//
// goty: it is not in cmd/cover.
func callsFuncLit(call *ast.CallExpr) bool {
	_, ok := ast.Unparen(call.Fun).(*ast.FuncLit)
	return ok
}

// findChains makes nil the Chain of the "?" that are for the error of a call. The
// others are for a value that can be nil, and they are not blocks, as the operands
// of && are not. The syntax does not tell them apart, but the translation only has a
// place for the counters of the first ones.
//
// It has none either for the "?" after a variant of an enum of errors, which always
// returns: it is part of the block around, as a return statement is. findChains gives them
// a Chain, so that they are not blocks, and leaves them in returns.
//
// goty: it is not in cmd/cover.
func (f *File) findChains() {
	if !f.astFile.Goty {
		return
	}
	ast.Inspect(f.astFile, func(n ast.Node) bool {
		t, ok := n.(*ast.TryExpr)
		if !ok {
			return true
		}
		switch isBlock := len(f.insertions(f.offset(t.Question+1))) > 0; {
		case isBlock:
			t.Chain = nil
		case t.Chain == nil:
			t.Chain = t.X
			if f.returns == nil {
				f.returns = make(map[*ast.TryExpr]bool)
			}
			f.returns[t] = true
		}
		return true
	})
}

func (f *funcLitFinder) found() bool {
	return token.Pos(*f) != token.NoPos
}

// position returns the Position for pos, ignoring //line directives.
func (f *File) position(pos token.Pos) token.Position {
	return f.fset.PositionFor(pos, false)
}

// offset translates a token position into a 0-indexed byte offset.
func (f *File) offset(pos token.Pos) int {
	return f.position(pos).Offset
}

// It is possible for positions to repeat when there is a line
// directive that does not specify column information and the input
// has not been passed through gofmt.
// See issues #27530 and #30746.
// Tests are TestHtmlUnformatted and TestLineDup.
// We use a map to avoid duplicates.

// pos2 is a pair of token.Position values, used as a map key type.
type pos2 struct {
	p1, p2 token.Position
}

// dedup takes a token.Position pair and returns a pair that does not
// duplicate any existing pair. The returned pair will have the Offset
// fields cleared.
func (p *Package) dedup(p1, p2 token.Position) (r1, r2 token.Position) {
	key := pos2{
		p1: p1,
		p2: p2,
	}

	// We want to ignore the Offset fields in the map,
	// since cover uses only file/line/column.
	key.p1.Offset = 0
	key.p2.Offset = 0

	for p.seenPos2[key] {
		key.p2.Column++
	}
	p.seenPos2[key] = true

	return key.p1, key.p2
}

func (p *Package) emitMetaData(w io.Writer) error {
	// If the "EmitMetaFile" path has been set, invoke a helper
	// that will write out a pre-cooked meta-data file for this package
	// to the specified location, in effect simulating the execution
	// of a test binary that doesn't do any testing to speak of.
	if p.config.EmitMetaFile != "" {
		if err := p.emitMetaFile(p.config.EmitMetaFile); err != nil {
			return err
		}
	}

	// Something went wrong if regonly/testmain mode is in effect and
	// we have instrumented functions.
	if p.counterStmt == nil && len(p.counterLengths) != 0 {
		panic("internal error: seen functions with regonly/testmain")
	}

	// Emit package name.
	fmt.Fprintf(w, "\npackage %s\n\n", p.config.PkgName)

	// Emit package ID var.
	fmt.Fprintf(w, "\nvar %sP uint32\n", p.varVar)

	// Emit all of the counter variables.
	for k := range p.counterLengths {
		cvn := p.mkCounterVarName(k)
		fmt.Fprintf(w, "var %s [%d]uint32\n", cvn, p.counterLengths[k])
	}

	// Emit encoded meta-data.
	var sws slicewriter.WriteSeeker
	digest, err := p.mdb.Emit(&sws)
	if err != nil {
		return fmt.Errorf("encoding meta-data: %v", err)
	}
	p.mdb = nil
	fmt.Fprintf(w, "var %s = [...]byte{\n", p.mkMetaVar())
	payload := sws.BytesWritten()
	for k, b := range payload {
		fmt.Fprintf(w, " 0x%x,", b)
		if k != 0 && k%8 == 0 {
			fmt.Fprintf(w, "\n")
		}
	}
	fmt.Fprintf(w, "}\n")

	fixcfg := CoverFixupConfig{
		Strategy:           "normal",
		MetaVar:            p.mkMetaVar(),
		MetaLen:            len(payload),
		MetaHash:           fmt.Sprintf("%x", digest),
		PkgIdVar:           p.mkPackageIdVar(),
		CounterPrefix:      p.varVar,
		CounterGranularity: p.config.Granularity,
		CounterMode:        p.mode,
	}
	fixdata, err := json.Marshal(fixcfg)
	if err != nil {
		return fmt.Errorf("marshal fixupcfg: %v", err)
	}
	if err := os.WriteFile(p.config.OutConfig, fixdata, 0666); err != nil {
		return fmt.Errorf("error writing %s: %v", p.config.OutConfig, err)
	}
	return nil
}

// atomicOnAtomic returns true if we're instrumenting
// the sync/atomic package AND using atomic mode.
func (p *Package) atomicOnAtomic() bool {
	return p.mode == "atomic" && p.config.PkgPath == "sync/atomic"
}

// atomicPackagePrefix returns the import path prefix used to refer to
// our special import of sync/atomic; this is either set to the
// constant atomicPackageName plus a dot or the empty string if we're
// instrumenting the sync/atomic package itself.
func (p *Package) atomicPackagePrefix() string {
	if p.atomicOnAtomic() {
		return ""
	}
	return atomicPackageName + "."
}

func (p *Package) emitMetaFile(outpath string) error {
	// Open output file.
	of, err := os.OpenFile(outpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0666)
	if err != nil {
		return fmt.Errorf("opening covmeta %s: %v", outpath, err)
	}

	if len(p.counterLengths) == 0 {
		// This corresponds to the case where we have no functions
		// in the package to instrument. Leave the file empty file if
		// this happens.
		if err = of.Close(); err != nil {
			return fmt.Errorf("closing meta-data file: %v", err)
		}
		return nil
	}

	// Encode meta-data.
	var sws slicewriter.WriteSeeker
	digest, err := p.mdb.Emit(&sws)
	if err != nil {
		return fmt.Errorf("encoding meta-data: %v", err)
	}
	payload := sws.BytesWritten()
	blobs := [][]byte{payload}

	// Write meta-data file directly.
	mfw := encodemeta.NewCoverageMetaFileWriter(outpath, of)
	err = mfw.Write(digest, blobs, p.cmode, p.cgran)
	if err != nil {
		return fmt.Errorf("writing meta-data file: %v", err)
	}
	if err = of.Close(); err != nil {
		return fmt.Errorf("closing meta-data file: %v", err)
	}
	return nil
}
