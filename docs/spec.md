# The goty specification

goty is Go plus syntax of its own. This document defines that syntax, how it is
translated to Go and what errors it gives. It grows with each feature of the
[plan](PLAN.md).

## Relation to Go

Every valid Go program that does not use goty's [keywords](#keywords) as names is a valid
goty program and means the same. A `.gty` file that contains only such Go compiles as if it
were called `.go`. Apart from its keywords, goty's own syntax only takes constructs that are
syntax errors in Go, so it never changes the meaning of Go code.

The files of goty can end in `.goty` too, which means the same: this document, the
commands and the editor say `.gty` for both. A project can have files with one and with the
other, but not two that only differ in that, because they would be the same file for go:
`both NAME.goty and NAME.gty exist; remove one of them`.

### Keywords

goty has seven keywords besides those of Go: `assert`, `enum`, `errdefer`, `in`, `is`,
`match` and `use`. In a `.gty` file they are keywords as `defer` is: nothing there can have one of them as
its name, neither a variable, a constant, a function, a type, a field, a method, a parameter, a
label, a package nor the [name of an argument](#names-of-arguments). So `errdefer(f)()` and
`assert(a == b)` are always the statements, and what follows `match` can begin with anything,
as in `match -x {` and `match *p {`.

In a `.go` file they are names, as in Go, also if its package has `.gty` files. But a `.gty`
file cannot write them:

- A package whose name is one of them, such as testify's `assert`, needs another one where a
  `.gty` file imports it: `import check "github.com/stretchr/testify/assert"`.
- What has such a name in Go, such as a function `match` in a `.go` file of the package, a field
  `in` of a struct or a parameter `is`, cannot be used by its name from a `.gty` file. The
  completions of the editor do not offer it there, and the editor refuses to rename something
  to one of them if a `.gty` file has its name.
- The [types that `goty fmt` writes](#types-that-goty-fmt-writes) never have them: it does not
  write a type with a field or a parameter called so.
- On the standard input, which has no name, `goty fmt` reads Go if the text is Go, and writes
  what gofmt writes, also its errors: `assert(x)` is a call there. Otherwise it reads goty. So
  a text whose only syntax of goty is `assert (x)` or `errdefer (f)()`, which is Go too, keeps
  them as they are, without the blank; it means the same in goty. A rule of `-r` is read both
  ways too, and changes the files where it is right: `in -> input` only changes `.go` files,
  where `in` can be a name. A rule whose replacement cannot be in a file where its pattern
  finds something is an error there, as `count -> in` in a `.gty` file that uses `count`.

| Error | When |
|---|---|
| `in is a keyword of goty, so it cannot be a name` | A name, where something declares it or uses it. |
| `assert is a keyword of goty, so it cannot be a name: import the package with another one` | The name of a package that the file imports without one, whose path ends in the keyword. |
| `expected an expression after errdefer` | `errdefer`, `assert` or `match` at the end of a line, or before a `}`. |
| `match is a keyword of goty, so it cannot be a name` | `match(x)` without a `{` after the value, which in Go would be a call. |

## Translation

Each `NAME.gty` is translated to a virtual `NAME.go` in the same directory;
goty passes it to go with `-overlay` and never writes it to disk, except for
[`goty export`](#goty-export). A package cannot have both `NAME.gty` and `NAME.go`,
unless the second one is what `goty export` wrote.

The translation of a file without goty's syntax is the file itself. In the
others, goty replaces the statements and declarations that have some of it, and
copies the rest byte for byte, with its comments. What it writes is ordinary Go
without a runtime package. Every piece of the translation is recorded in a
position map (`internal/srcmap`) between the `.gty` and the `.go` file:

- A position in copied text corresponds exactly to the same one in the other
  file.
- A position inside generated text corresponds to the construct of goty that
  produced it.

There are two translations of the same file:

- **Build**, the one go compiles. It starts with `//line PATH.gty:1:1`, so that
  compiler errors, panics, stack traces and test logs name the `.gty` file. The
  relative `//line` and `/*line*/` directives of the file become absolute,
  relative to the directory of the `.gty` file, because go compiles the
  translation from a temporary directory. Code that does not stay in its place
  gets `//line` directives with its line and column, so that all the positions
  the compiler and the debugger know are those of the `.gty` file.
- **Editor**, the one goty-lsp gives gopls. It has neither the header nor the
  directives: gopls reports positions in it, and the map takes them to the
  `.gty` file. It exists for files with errors too.

The examples below show the translation without directives and laid out by gofmt.

### Order

A statement with goty's syntax often becomes several, but it does the same
things in the same order as if Go had that syntax. Go fixes the order of function
calls, also of built-in functions such as `len`, method calls, receive operations
and the operands of `&&` and `||`; in goty, the expressions of its own are in that order too, from left to right, and
evaluate only the parts they need. When such an expression has to move out of
its statement to the lines before it, what comes before it in that order moves
too, into variables `tmp1`, `tmp2`...; and if it is in the right operand of `&&`
or `||`, it moves into an `if` statement, so that it is evaluated only when it
should be. As in Go, the order between reading a variable and a call that changes
it is not specified.

### Types

Most of goty's syntax is translated without knowing any type, file by file. When
a translation depends on types (each section says when), goty type-checks the
package with a fork of `go/types` that knows goty's syntax
(`internal/syntax/types`), with the types that go compiles for the packages it
imports. goty keeps these translations in its cache (`goty/translations` in the
user's cache directory) until the package or what it imports changes.

If such a file has type errors, they are reported like go's, in the same format,
place and order: there is no translation, so goty gives go a stub that has an
error in the position of each one, and puts its message there when go reports
it.

### cgo

Files with `import "C"` can use all of goty's syntax. If a translation of the
package needs types, goty has cgo find out what the names `C.x` are, with a file
that has the preamble and those names only.

## If expressions

```go
max := if a > b { a } else { b }
fmt.Println("found", n, if n == 1 { "file" } else { "files" })
var out io.Writer = if quiet { io.Discard } else { os.Stdout }

func sign(n int) int {
	return if n < 0 { -1 } else if n > 0 { 1 } else { 0 }
}

port := if p, err := strconv.Atoi(s); err == nil {
	p
} else {
	8080
}
```

### Syntax

```ebnf
Operand = /* those of Go */ | IfExpr .
IfExpr  = "if" [ SimpleStmt ";" ] Expression Branch "else" ( IfExpr | Branch ) .
Branch  = "{" Expression [ newline ] "}" .
```

- The `else` is mandatory, and goes on the line of the `}` before it, as in an
  `if` statement.
- Each branch has exactly one expression, with one value. There are no statements
  in it: for that, there is the `if` statement or a function literal.
- The variables that the statement before `;` declares are visible in the
  condition after it, in both branches and in the rest of the chain.
- An `if` at the beginning of a statement, or after a line break that Go takes
  for a semicolon, is an `if` statement. Anywhere else
  where Go expects an expression, it is an if expression, even after `if`, `for`
  or `switch`: `for if fast { ready() } else { done() } { ... }`.
- It is an operand, like a function literal: `1 + if c { a } else { b } * 2`
  multiplies the value of the whole expression by 2, and
  `if c { f } else { g }(x)` calls the function it gives. `goty fmt` leaves
  the parentheses that help to read it.
- As in an `if` statement, a composite literal in the condition [needs no
  parentheses](#composite-literals-in-the-header-of-a-statement):
  `if p == Point{1, 2} { a } else { b }`.

`goty fmt` leaves an if expression on one line if it is on one line, and
otherwise gives each branch lines of its own. If something in it needs several, such
as a function with two statements, the expression does too.

### Type and value

The condition is a boolean. Only the branch it chooses is evaluated, after it.
An if expression is a value: it is never a constant, even if the condition and
the branches are, and it is not addressable. Its type depends on where it is:

1. **Where a value is assigned to a type that is known**, that is the type of the
   expression, and *each branch* is assigned to it as if it were there on its
   own. This is so in an assignment, the declaration of a variable with a type, a
   `return`, an argument of a function, an element of a composite literal, what
   is sent to a channel and the index of a map; and in a conversion `T(if ...)` if
   all the branches can be assigned to `T`. So each branch can have a type of
   its own:

   ```go
   var err error = if ok { nil } else { &MyError{} }
   var r io.Reader = if name == "-" { os.Stdin } else { strings.NewReader(name) }
   var x float64 = if half { 0.5 } else { 1 }
   ```

2. **Anywhere else, the branches decide.** If some have a type, it is the first
   of those types, in the order of the source, that all the branches can be
   assigned to: `if c { i } else { 1 }` is an `int` if `i` is;
   `if c { nil } else { p }` has the type of `p`; with a `*MyError` and an `error`,
   it is an `error`. If all are untyped constants, the expression is untyped, of
   the kind that an operation between them would have, and takes its type from
   where it is, like a constant, or the default one: in
   `x := if c { 1 } else { 2.5 }`, `x` is a `float64`.

If no type works, it is an error; goty does not look for an interface that both
have:

```
the branches of the if expression have different types: int and string
```

The branches of a chain `else if`, and of an if expression that is directly a
branch, count as branches of the whole.

A branch can be a [variant of an enum of errors with a `?`](#type-and-value-1), which returns it from the
function, or a call of `panic`. They have no value, so the others decide the type, and one of them has to have a
value, unless the if expression is a branch of another expression:

```go
price := if n > 0 { n * 2 } else { StoreError.Bad(n)? }
half := if n%2 == 0 { n / 2 } else { panic($"{n} is odd") }
```

### Translation

Where the value of the if expression is all that the statement needs to do its
work (a `return`, an assignment, a send), the statement goes to each branch, and
no types are needed. The same goes for the declaration of a variable with a type:

```go
return if c { a } else { f() }, nil
```
```go
if c {
	return a, nil
} else {
	return f(), nil
}
```

```go
var s string = if c { "a" } else { "b" }
```
```go
var s string
if c {
	s = "a"
} else {
	s = "b"
}
```

In a condition, it becomes `if` statements that set a `bool`, without types
either. In any other place, such as an argument, an operand or the declaration of
a variable without a type (`x := if ...`), its value goes to a variable, whose
type comes from the type checker:

```go
fmt.Println(f(), if ok && n > 0 { n } else { g() }, h())
```
```go
tmp1 := f()
var tmp2 any
if ok && n > 0 {
	tmp2 = n
} else {
	tmp2 = g()
}
fmt.Println(tmp1, tmp2, h())
```

- In the header of an `if`, `for` or `switch`, the statements go where they run as
  often as the header does: an `else if` becomes an `if` inside the `else`; a `for`
  evaluates its condition at the beginning of the body and leaves with `break`;
  the cases of a `switch` after one with goty's syntax are compared one by one,
  before a `switch` on the number of the chosen one.
- The variable of a package, and anything else outside functions, has no
  statements around it: the expression becomes a function literal that is called
  in place.
- The type of a variable is written as the file would write it, adding the import
  of a package if it is missing. If a local declaration hides a name that the type
  needs, the file gets an alias at its end (`type tmpType1_shapes = *Square`, in
  `shapes.gty`). If the type has type parameters of the function, the alias has them too, which
  needs `go 1.24` or later in go.mod.
- `tmp1`, `tmp2`... skip the names that the file uses. So do the imports and the aliases that a
  file gets with those that anything in the package has, in any of its files: if it declares
  `fmt`, the import is `tmpPkg1 "fmt"`.

### Errors

Besides those of Go for the branches and the condition:

| Error | When |
|---|---|
| `if expression must have an else` | There is no `else` after the first branch. |
| `the else of an if expression must be on the line of the } before it` | |
| `missing expression in {}` | An empty branch. |
| `expected '}' after the expression of the branch, found ...` | A branch with something else after its expression. |
| `expected operand, found 'return'` (or another keyword) | A statement in a branch. |
| `non-boolean condition in if expression` | |
| `the branches of the if expression have different types: T and U` | There is no type that all the branches can be assigned to, and nothing around the expression has one. |
| `use of untyped nil in ...` | All the branches are `nil`, and nothing around them has a type. |
| `the if expression has no value: none of its branches has one` | All of them are calls of `panic`, or variants with a `?`. |
| `... is not constant`, `array length ... must be constant` | Go needs a constant there. |
| `cannot name the type of this if expression, T: ...; assign it to a variable declared with a type that you can name` | The value needs a variable, and its type has names that the file cannot write, such as a type that another package does not export. |

### Coverage

With `-cover`, each branch of an if expression is a block with one statement, so
the profile shows which values the tests have used. What comes after the first
branch in the same statement (an `else if` condition, the rest of the arguments)
belongs to no block, as what comes after a function literal in Go.

### Debugger and editor

Breakpoints and steps go through the branches of an if expression as through
those of an `if` statement: a branch on a line of its own can have a breakpoint.
The variables `tmp1`... appear among the local variables in the debugger. In
the editor, hover, definitions, references, rename and completion work inside
the condition and the branches.

## Composite literals in the header of a statement

```go
if p == Point{1, 2} { ... }
for _, name := range Names{"a", "b"} { ... }
for p := Point{}; p != Point{3, 3}; p = p.next() { ... }
switch Point{x, y} { ... }
match User{Name: name} { ... }
```

A composite literal of a type with a name, such as `Point{1, 2}`, `geo.Point{}` or
`Pair[int, string]{1, "a"}`, needs no parentheses in the header of a statement or an expression. In Go
it does, because its braces could be those of the block. What comes after them says whose they are:

- They are those of a literal if after the `}` there is another `{`, an operator, `is`, `in`, `??`, `?.`,
  a `.`, a `[` or a comma, or the `;` that the header has to have there: that of the statement before the
  condition, `if p := Point{1, 2}; p.X > 0 {`, and the one after the condition of a `for`. None of that can
  come after a block.
- Otherwise they are those of the block, as in Go: `if p == q { a }`.
- In the header of a [`go for`](#go-for-all-the-elements-of-a-list-at-the-same-time), whose block can have an
  operator after it, they are those of a literal only if another `{` comes next. So
  `go for _, x := range (List{1, 2}[1:]) { ... }` needs its parentheses.
- If that `go for` is in another header, the braces of this one come after its own, so the ones before them are its body:
  `match go for _, x := range list { f(x) } { [] => 0, _ => 1 }`. There is a literal if there are more:
  `match go for _, x := range List{1, 2} { f(x) } { [] => 0, _ => 1 }`. A `match` with the `go for`, and another one
  after it in the same header, need parentheses: `if (match go for ... { ... } { ... }) == match x { ... } {`.
- In that of a [`match`](#match), braces with arms, `x => y`, are those of the match.

So no code of Go changes its meaning. `goty fmt` leaves the parentheses that a literal has, which are Go too.

The translation adds the parentheses: `if p == (Point{1, 2}) {`.

## `?`: return the error

```go
func Load(path string) (*Config, error) {
	data := os.ReadFile(path)?
	cfg := parse(data)? "parsing " + path
	cfg.check()?
	return cfg, nil
}
```

`f()?` does the call and, if its error is not nil, returns it from the function
at once. With a context, `f()? "context"`, it returns
`fmt.Errorf("context: %w", err)`, so `errors.Is` and `errors.As` still find the
error of the call. With a function, `f()? err => &ConfigError{Path: path, Err: err}`,
it returns what the function gives for the error.

The error of the call can also be an [enum of errors](#enums-of-errors), `func parse(text string) (Line, ParseError)`:
the function returns it as an `error`. If the last result of the function is that same enum, it returns it as it is:

```go
func (e Env) Port() (int, EnvError) {
	text := e.lookup("PORT")? // its error is an EnvError
	return strconv.Atoi(text)? err => EnvError.Bad("PORT", err), nil
}
```

What is before the `?` can also be an error that no call returns there: one in a variable, `err?`, in a
field, `r.err? "writing"`, or that comes from a channel, `(<-errs)?`.

After a variant of an [enum of errors](#enums-of-errors), the `?` always returns it, so it can be where
the others give a value:

```go
item := s.items[id] ?? StoreError.NotFound("item", id)?
```

### Syntax

```ebnf
PrimaryExpr = /* those of Go */ | PrimaryExpr "?" [ Context ] .
Context     = Expression .
```

- What is before the `?` is a function or method call, in parentheses or not, or another
  operand whose value is an error: `err?`, `errs[0]?`, `v.(error)?`. An operation needs
  parentheses: `<-errs?` is `<-(errs?)`.
- The context begins with a name, a literal, a [string with
  values](#strings-with-values-inside), `func`, `if`, `match` or the parameters of a
  [lambda](#lambdas), as in `f()? (err error) error => wrap(err)`, and takes all the
  expression that follows, up to a comma, a closing parenthesis, bracket or
  brace, or the end of the statement: in `f()? "a" + b, c`, the context is
  `"a" + b`. Anything else after the `?` goes on with the expression that the call
  is in, as after the call itself: `open()?.Name()`, `count()? + 1`, `list()?[0]`.
  To go on after a context, put the call in parentheses:
  `(open()? "opening").Name()`. Other parentheses go on with the expression too, even
  around a lambda: `f()? (x)` and `f()? (e => wrap(e))` call what `f` returns.
- After a call whose last result is not an `error`, `?.` is the operator for [values that
  can be nil](#--and--values-that-can-be-missing), and also after what is not a call:
  `err?.Error()` calls the method if there is an error, and returns nothing from the function. So it is after a
  call that has only an enum of errors, `check()?.Error()`. After one with other results, `open()?.Name()`, the
  `?` is for the error.
- A `?` after another one needs parentheses, `(f()?)?`, because `??` is an operator. There is no `c ? a : b`:
  [`if` is an expression](#if-expressions).
- The `func` of a context is that of a function literal: a conversion to a function
  type, `f()? func() string(g)()`, is an error.
- A line break after a `?` ends the statement, as after a `)`.

`goty fmt` writes the `?` next to the call and one space before the context.

### Type and value

- The last result of the call must be of type `error`, or of that of an [enum of
  errors](#enums-of-errors), and so must that of the function, or function literal, that the `?` is in; it returns
  from that one. Another type that implements `error`, such as `*MyError`, is not enough for either.
- A function whose last result is an enum of errors can only return those errors. So there, a `?` alone is for
  an error of that type: that of `f()?`, `err?` or `StoreError.Closed?`, or those of all the calls of
  [`go (f(), g())?`](#go--several-calls-at-the-same-time). For any other, such as an `error`, a function after the `?`
  says which one it is: `strconv.Atoi(text)? err => EnvError.Bad("PORT", err)`. A string is an error there, since
  `fmt.Errorf` makes another one.
- What is not a call must be of type `error` too, or of that of an [enum of
  errors](#enums-of-errors), and `err?` has no value: it is a statement, or the
  arm of a `match` that has none. A conversion is a value: `error(e)?`. A nil pointer of a type
  that implements `error` is not a nil `error`, so a `*MyError` is not enough here either.
- A variant that is written there, as in `StoreError.Closed?` or `StoreError.NotFound("item", id)?`, is
  never nil, so the `?` always returns it, with its context if it has one:
  `StoreError.Closed? "opening"`. It has no value, but since nothing runs after it, it can be where
  the others have one: on the right of a [`??` or a `??=`](#--and--values-that-can-be-missing), in a branch of an
  [if expression](#if-expressions), in an arm of a [`match`](#match), and as the whole body of a [lambda](#lambdas) or of a
  [`go for`](#go-for-all-the-elements-of-a-list-at-the-same-time). One of the branches has to have a value, but an
  `if` or a `match` that is itself a branch can have none. As a statement it ends the function, as a `return`
  does, and so does an `if` whose branches all end so. Alone on its line, `return 0, StoreError.Closed` says it better.
- The value of `f()?` has the other results of `f`: none, one or several. It can be
  anywhere a call with those results can: alone as a statement (even if it has
  results, which nothing uses, as with `f()`), in an expression, on the right
  side of `x, y := f()?`, or as all the arguments of a function, `g(f()?)`.
- When there is an error, the rest of the results of the function are the zero
  values of their types, even if they have names and other values. Deferred
  functions run as with any `return`, and see those values.
- The context is a `string`, or a function that takes the error and gives the one to
  return: it has one parameter, to which an `error` can be assigned, and one result,
  which can be assigned to the last one of the function around. It can be a function with a name, `f()? wrap`, a
  method value, `f()? l.wrap`, a call that returns one, `f()? wrapper(path)`, a generic
  function, which takes its type arguments from there, or a lambda. A lambda
  without types, `err => ...`, has those of `func(error) error`, which [`goty fmt` does
  not write](#types-that-goty-fmt-writes), since they are always those. If the function around returns an enum
  of errors, it is `func(error) EnvError`.
- The context is evaluated only if there is an error, before returning it, and the
  function is called then with the error. It can have calls with a `?` of their own; in
  the lambda, one returns from the lambda, whose result the function around returns.
- An `if` or `match` with a value can give the function, but none of its branches can
  be `nil`, nor can the right operand of a `??`. A variable whose function is nil when there is an error panics, as with any
  call of a nil function.
- It works wherever an expression does: `for` and `switch` headers, the right
  operand of `&&`, a branch of an if expression. It respects the
  [order](#order) of the statement: `g(f(), h()?)` calls `f` before `h`.
- With cgo, the form of a call with two values, `n, err := C.f()`, is not one
  with a `?`: `C.f()?` is an error, because `C.f` has no result of type `error`.

### Translation

A call with a `?` becomes the statements that you would write, in front of the
statement it is in:

```go
data := os.ReadFile(path)?
cfg.check()? "checking " + path
total += count(data)? * 2
```
```go
data, err := os.ReadFile(path)
if err != nil {
	return nil, err
}
if err := cfg.check(); err != nil {
	return nil, fmt.Errorf("%s: %w", "checking "+path, err)
}
tmp1, err := count(data)
if err != nil {
	return nil, err
}
total += tmp1 * 2
```

The error of a variable needs no other one, unless something can change it before the function returns
it: a variable of the package, or one that a function literal uses, if the context calls something.

```go
err?
(<-errs)? "waiting"
```
```go
if err != nil {
	return nil, err
}
if err := <-errs; err != nil {
	return nil, fmt.Errorf("waiting: %w", err)
}
```

A variable for the error of a call that has the type of an enum of errors cannot have the others: Go would assign
them to it. So each of those types has its own name, and the first one is `err`:

```go
line := parse(text)?
cents := strconv.Atoi(line.Price)? "price"
```
```go
line, err := parse(text) // err is a ParseError
if err != nil {
	return 0, err
}
cents, err1 := strconv.Atoi(line.Price)
if err1 != nil {
	return 0, fmt.Errorf("price: %w", err1)
}
```

In a function whose last result is the enum, its errors go as they are, and what a function gives for the
others is a value of the enum:

```go
func (e Env) Port() (int, EnvError) {
	text := e.lookup("PORT")?
	return strconv.Atoi(text)? err => EnvError.Bad("PORT", err), nil
}
```
```go
func (e Env) Port() (int, EnvError) {
	text, err := e.lookup("PORT") // err is an EnvError
	if err != nil {
		return 0, err
	}
	tmp1, err1 := strconv.Atoi(text)
	if err1 != nil {
		err := err1
		return 0, EnvErrorBad{Name: "PORT", Err: err}
	}
	return tmp1, nil
}
```

A variant has no `if`, since it is never nil: the `?` is a `return`. A variable whose value is missing
is looked at after it has one:

```go
item := s.items[id] ?? StoreError.NotFound("item", id)?
price := match kind {
	"book" => 10,
	"pen"  => 2,
	_      => StoreError.NotFound(kind, id)? "pricing",
}
```
```go
item, ok := s.items[id]
if !ok {
	return 0, StoreErrorNotFound{Kind: "item", Id: id}
}
var price int
switch kind {
case "book":
	price = 10
case "pen":
	price = 2
default:
	return 0, fmt.Errorf("pricing: %w", StoreErrorNotFound{Kind: kind, Id: id})
}
```

With a function, the `return` calls it with the error. It writes the type arguments of a generic one that Go cannot
infer from the error, `wrap[string](err)`. A lambda whose body is an
expression is not called: its expression is there, after `e := err` if its parameter
has another name than the variable of the error and the expression uses it:

```go
data := os.ReadFile(path)? err => &ConfigError{Path: path, Err: err}
n := count(data)? wrap
```
```go
data, err := os.ReadFile(path)
if err != nil {
	return nil, &ConfigError{Path: path, Err: err}
}
n, err := count(data)
if err != nil {
	return nil, wrap(err)
}
```

If the variable has the type of an [enum of errors](#enums-of-errors), what the context sees is an `error`
all the same. It becomes one first where that makes a difference, as in an `is`, in a `match` or in a call of a
generic function:

```go
line := parse(text)? err => if err is ParseError.Empty { nil } else { err }
check(text)? wrapAny
```
```go
line, err := parse(text)
if err != nil {
	var err error = err
	if errors.Is(err, ParseErrorEmpty{}) {
		return 0, nil
	} else {
		return 0, err
	}
}
if err := error(check(text)); err != nil {
	return 0, wrapAny(err)
}
```

A lambda with a block, or whose types are not an `error` and the last result of the function, is a function
literal that the `return` calls with the error, as are the lambdas whose parameter has
the name of something that the `return` writes, such as the type of a result.

The comments that are in the parentheses of a `?`, or around it, are in the Go code too.

How many results the call has, and the zero values of those of the function,
take types, so goty type-checks every package with a `?`. If the file uses the
name `err` in the declaration in another way, other than for a field or a method, the variables are called `err1`,
`err2`... goty adds the import of `fmt` if it is missing. The `%` of a literal
context are escaped.

### Errors

Besides those of Go for the call and the context:

| Error | When |
|---|---|
| `a ? after another one needs parentheses: (f()?)?` | |
| `there is no operator ?: in goty: write if c { a } else { b }` | |
| `the context of ? cannot begin with a function type` | |
| `cannot use ? outside a function` | In the variable of a package. |
| `cannot use ? in a function whose last result is not error` | Nor an enum of errors. |
| `cannot use ? on strconv.Atoi(text) (value of type (int, error)): the function returns a value of type EnvError, and not any error (to say which one, write a function after the ?: err => ...)` | The last result of the function is an enum of errors, and this error, or one of those of a `go (...)`, is not of that type. |
| `cannot use a string as the context of ?: it makes another error, and the function returns a value of type EnvError (to say which one, write a function: err => ...)` | |
| `cannot use ? on a call whose last result is not error: ...` | Nor an enum of errors. |
| `cannot use ? on a conversion: ...` | It is not to `error`, nor to an enum of errors. |
| `cannot use ? on x (variable of type int): it is not a call, and its type is not error` | Also with a pointer to a type that implements `error`. |
| `cannot use ? on errs (variable of type chan error): for the error that comes from it, write (<-errs)?` | Also if it is of an enum of errors. |
| `cannot use ... as string value in the context of ?` | It is not a function either. |
| `cannot use E.V (value of interface type E) as the context of ?: it is not a function (to return it, write _ => E.V)` | |
| `cannot use ... as the context of ?: it is not a function that gives a value of type EnvError for the error, as in err => ...` | The function around returns an enum of errors, so it cannot be a string either. |
| `cannot use E.V (value of interface type E) as EnvError value in ?: E does not implement EnvError (it is not one of its variants)` | A variant of another enum, `E.V?`, in a function that returns one. |
| `cannot use f (value of type func(x, y error) error) as the context of ?: a function there must have one parameter, for the error, and one result, the error to return` | |
| `cannot use f (value of type func(errs ...error) error) as the context of ?: its parameter, for the error, cannot be variadic` | |
| `cannot use f (value of type func(float64) error) as the context of ?: an error cannot be assigned to its parameter, of type float64` | |
| `cannot use f (value of type func(error) int) as the context of ?: its result, of type int, is not an error` | If the function around returns an enum of errors, the message ends in `is not of type EnvError, as the last one of the function`. |
| `cannot use (x int) => e (value of type func(x int) error) as func(error) error value in the context of ?` | A lambda whose types cannot be those. |
| `the function after ? cannot be nil: it is called when there is an error` | A branch of an `if` or `match` that gives the function, or the right operand of a `??`, is `nil`. |
| `f()? (no value) used as value` | `f` returns nothing but the error, or it is an error and not a call: `err?`. For a variant, it is where nothing else gives the value: `x := StoreError.Closed?`. |
| `cannot use ? here: cannot name the type of a result of the function, T: ...; declare it with another name` | The zero value needs a type with names that the file cannot write, because a local declaration hides them. |

### Coverage

With `-cover`, what a `?` does when there is an error is a block with one
statement, from the `?` to the end of the context, as the body of the `if` in Go:
the profile shows which errors the tests have caused. After a variant, it is not a block of its own,
but a statement of the one that it is in, as a `return`.

### Debugger and editor

A step over a line with a `?` does the call and goes on to the next line, or
leaves the function if there is an error. `err` is among the local variables.

In the editor, the code action "Convert error check to ?" turns

```go
data, err := os.ReadFile(path)
if err != nil {
	return nil, fmt.Errorf("reading: %w", err)
}
```

into ``data := os.ReadFile(path)? "reading"``. When the error that is returned is
another expression, the context is a lambda that gives it:
`return nil, &ConfigError{Path: path, Err: err}` becomes
``data := os.ReadFile(path)? err => &ConfigError{Path: path, Err: err}``, with `_` as
the parameter if the expression does not use `err`. The code action is there only when
the function would do the same: the other results are zero values, the expression does
not use the other results of the call, and nothing uses `err` later. If `err` is of an [enum of
errors](#enums-of-errors), the expression can only pass it on, since in the lambda it is an `error`: a `match` on
one looks for the errors inside too. Otherwise only the check
becomes a `?`, as for an error that comes from somewhere else: `data, err := os.ReadFile(path)` stays,
and `err?` goes after it.

## `errdefer`: undo after an error

```go
func Create(path string, data []byte) (*os.File, error) {
	f := os.Create(path)?
	errdefer os.Remove(path)
	errdefer f.Close()
	f.Write(data)?
	return f, nil
}
```

`errdefer f()` is as `defer f()`, but the call only happens if the function returns an
error: after a `?`, or any other `return` with one.

### Syntax

```ebnf
Statement    = /* those of Go */ | ErrdeferStmt .
ErrdeferStmt = "errdefer" Expression .
```

- The expression is a function or method call, as that of `defer`.
- `errdefer` is a [keyword](#keywords): before a parenthesis, as in
  `errdefer (() => { f.Close() })()` or `errdefer(f)()`, it is the statement too. The call in
  parentheses, `errdefer (f())`, is an error, as with `defer`.
- The expression begins on the line of `errdefer`.

`goty fmt` writes it as a `defer`, with a blank after the keyword: `errdefer(f)()` is
`errdefer (f)()`.

### Type and value

- The last result of the function, or function literal, that the statement is in must be of
  type `error`. That of an enum of errors, which is enough for a [`?`](#type-and-value-1), is not here. The call happens if that result is not nil when
  its turn comes.
- The calls of `errdefer` and those of `defer` are in the same list, and the last one goes
  first. A function that an earlier `defer` has can still change the error, so a call sees
  the error as the ones after it in the source have left it.
- The function and the arguments of the call are evaluated when the statement runs, whether
  there is an error later or not, as those of a `defer`. A function literal sees the variables as
  they are at the end: also the error, if the result has a name, and it can change it.
- It is for the whole function, and not for the block that it is in: in a loop, each turn
  adds its call.
- A panic is not an error. While the function panics, the call only happens if the error
  result has a value already, which takes a result with a name, a panic in a deferred
  function after a `return` with an error, or an error of the `Close` of a
  [`use`](#use-close-a-value-at-the-end-of-its-block). For that reason `errdefer recover()` is an error, and
  `recover` gives nil in the functions that an `errdefer` calls.
- It cannot be in an arm of a `match` whose [block has a value](#blocks-with-a-value), because
  that value never is the error of the function. It can in a function literal there.
- With a nil function, the panic comes when the call happens, as in a `defer`. It can also
  come then, and not at the statement as in a `defer`, with the method of a nil interface and
  with the address of a field through a nil pointer, as in `errdefer p.mu.Unlock()`.

### Translation

It is a `defer` of a function literal that looks at the error, which gets the name `err` if it
has none. The example at the beginning becomes:

```go
func Create(path string, data []byte) (_ *os.File, err error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	if _, err := f.Write(data); err != nil {
		return nil, err
	}
	return f, nil
}
```

- What the call needs stays in it if nothing can change it before: a constant, a function, a
  variable that the file never gives another value, or a composite literal of these. A map
  literal whose keys can have an interface is not one of them, since hashing a key can panic.
  The rest goes into variables before the `defer`:

```go
errdefer s.file.Close()
errdefer fmt.Println("job", n, len(jobs))
n++
```
```go
tmp1 := s.file
defer func() {
	if err != nil {
		tmp1.Close()
	}
}()
tmp2 := n
tmp3 := len(jobs)
defer func() {
	if err != nil {
		fmt.Println("job", tmp2, tmp3)
	}
}()
n++
```

- The statements of a function literal without parameters nor results are in the `if`:

```go
errdefer func() {
	f.Close()
	os.Remove(path)
}()
```
```go
defer func() {
	if err != nil {
		f.Close()
		os.Remove(path)
	}
}()
```

- If `err` is another variable in the source, the result is `err1`, `err2`... If the result has
  a name in the source and another variable hides it where the `errdefer` is, what the function
  literal looks at is a pointer to it: `tmp1 := &err`, at the beginning of the function.

### Errors

Besides those of Go for a deferred call, such as `expression in errdefer must be function call`
and `errdefer discards result of len(s) (value of type int)`:

| Error | When |
|---|---|
| `cannot use errdefer in a function whose last result is not error` | Also if it is an enum of errors, and in a function literal inside of one that returns an error. |
| `cannot use errdefer in a block with a value, which never is an error` | In an arm of a `match`. |
| `errdefer cannot call recover, because a function that panics does not return an error` | |
| `cannot name the type of this operand of errdefer, T: ...; do the call in a function literal` | The value of a comparison or a shift needs a variable, and its type has names that the file cannot write, such as a type that another package does not export. |

### Coverage

With `-cover`, the call is a block with one statement, which tells whether the tests have caused an
error after it. If it calls a function literal, its body is that block, as with `defer`.

### Debugger and editor

A step over the statement does not go into the call, which is among the deferred ones: a
breakpoint in its line stops when the statement runs and when the function returns. In a
function literal, the breakpoints go in its lines.

In the editor, `errdefer` has the color of `defer`, and everything works in the call as in any
other. Completion offers it at the beginning of a statement of a function that returns an error,
and the other words of goty where they can be: `enum` in a declaration, `assert` in a statement of a test file,
`match` and the `if` of an if expression where there can be a value, `is` after a value of an
enum, and `in` after any. After the first name of a `for` there is only `is`, and only if it is
of an enum: it is where `:=` and `range` go.

## `use`: close a value at the end of its block

```go
func Find(paths []string, word string) (string, error) {
	for _, path := range paths {
		use f := os.Open(path)?
		if f.Stat()?.Size() == 0 { continue }
		use z := gzip.NewReader(f)? $"reading {path}"
		if strings.Contains(string(io.ReadAll(z)?), word) { return path, nil }
	}
	return "", errors.New($"no file has {word:q}")
}
```

`use f := x` is as `f := x`, and calls `f.Close()` when the block that it is in ends. A `defer`
in a loop waits for the end of the function, and loses the error of `Close`.

### Syntax

```ebnf
Statement = /* those of Go */ | UseStmt .
UseStmt   = "use" identifier ":=" Expression .
```

- It declares one variable, which cannot be `_`.
- It goes where a `:=` can be a statement of its own: not in an `if`, a `for` or a `switch`
  before their `{`, nor after a label.
- `use` is a [keyword](#keywords): nothing else can have that name.

`goty fmt` writes it as the declaration, with a blank after the keyword.

### Type and value

- The variable has a method `Close` without parameters, which returns an `error` or nothing.
  Its type can be any that has it: a pointer, a value, an interface or a type parameter. What
  ends with a method of another name, such as a `sync.Mutex` or a `context`, needs a type
  with a `Close`.
- The variables of a block are closed when it ends, the last one first, and each one before
  what comes after the block. It does not matter how it ends: at its last statement, with a
  `return`, a `break`, a `continue` or a `goto`, with a `?`, or with a panic. As with a `defer`,
  `os.Exit` closes nothing.
- A block is what is between two braces, or in a clause of a `switch` or a `select`. In a loop,
  each turn closes what it opens.
- The error of `Close` is the one of the function if there is no other before. In the body of
  the function it is as if the last `return` had it, and in another block, as if there were a
  `?` at its end: the function returns it, and nothing of what is after the block runs. So the
  last result of the function has to be of type `error`, unless `Close` returns nothing. That of an enum of
  errors, which is enough for a [`?`](#type-and-value-1), is not here.
- The other results of a `return` stay as they are, also if the error is that of `Close`.
- If the function panics and a deferred function recovers, its results have what a `return` of
  its body gave them, and its error, that of a `Close` of its body. Those of a `return` or a
  `Close` in another block are lost: a panic there, or in one of its calls of `Close`, comes
  before they get to the results.
- The variable cannot get another value, because the one that it has is what has to be closed.
  The fields of that value can. That `use` declares it is enough for Go not to say that it is
  not used.
- In the body of a function, `use` and `defer` are in the same list: the last one goes first.
  In another block, a `defer`, an [`errdefer`](#errdefer-undo-after-an-error) or a `recover`
  after a `use` is an error. They are for the function, and the translation of the block has
  another one. They can be before the `use`, or in a function literal.
- A `goto` can leave the block, but it cannot jump to a label of the block that is before the
  `use`: the variable would be there twice.
- In the block with a [value](#blocks-with-a-value) of an arm of a `match`, it is closed when
  the block has its value.

### Translation

In the body of a function, or a function literal, it is a `defer`. The error gets the name `err`
if it has none:

```go
func Pack(dst, text string) error {
	use out := os.Create(dst)?
	use z := zip.NewWriter(out)
	io.WriteString(z.Create("text")?, text)?
	return nil
}
```
```go
func Pack(dst, text string) (err error) {
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { err = cmp.Or(err, out.Close()) }()
	z := zip.NewWriter(out)
	defer func() { err = cmp.Or(err, z.Close()) }()
	tmp1, err := z.Create("text")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(tmp1, text); err != nil {
		return err
	}
	return nil
}
```

In another block, what is from the first `use` to the end goes into a function literal, whose end
is that of the block. The example at the beginning becomes:

```go
func Find(paths []string, word string) (string, error) {
	for _, path := range paths {
		if done, tmp3, err := func() (_ bool, _ string, err error) {
			f, err := os.Open(path)
			if err != nil {
				return false, "", err
			}
			defer func() { err = cmp.Or(err, f.Close()) }()
			tmp1, err := f.Stat()
			if err != nil {
				return false, "", err
			}
			if tmp1.Size() == 0 {
				return false, "", nil
			}
			z, err := gzip.NewReader(f)
			if err != nil {
				return false, "", fmt.Errorf("reading %v: %w", path, err)
			}
			defer func() { err = cmp.Or(err, z.Close()) }()
			tmp2, err := io.ReadAll(z)
			if err != nil {
				return false, "", err
			}
			if strings.Contains(string(tmp2), word) {
				return true, path, nil
			}
			return false, "", nil
		}(); done || err != nil {
			return tmp3, err
		}
	}
	return "", fmt.Errorf("no file has %q", word)
}
```

- The first result says how the block ends, if it can in more than one way. If there are
  several besides its end, it is a string:

```go
if next, tmp1, err := func() (_ string, _ int, err error) {
	// ...
	if i == 0 {
		return "continue outer", 0, nil
	}
	if i == 1 {
		return "break", 0, nil
	}
	return "return", 1, nil
}(); next == "return" || err != nil {
	return tmp1, err
} else if next == "continue outer" {
	continue outer
} else if next == "break" {
	break
}
```

- If nothing of the block leaves it, there is only the error, `if err := func() (err error) {`,
  and without errors, a call: `func() {`.
- If nothing of the function goes on after the block, it returns what the literal does:
  `return func() (_ int, err error) {`.
- If `Close` returns nothing, it is `defer f.Close()`. If the method takes a value and not a
  pointer, and something can change that value, it is `defer func() { f.Close() }()`. With a nil
  interface, the first one panics at the `use`, and not at the end.
- `cmp.Or` is from Go 1.22. If the `go.mod` or the `//go:build` of the file has an earlier
  version, it is `if err1 := f.Close(); err == nil { err = err1 }`.
- A `:=` after the `use` that gives a value to a variable from before it, such as an `err`,
  declares another one in the literal. If the code could tell, because a function literal or a
  pointer has the variable, or because the other one would not have its type, its declaration
  goes into the literal too.
- A label that only what is in the literal goes to is not in the translation.
- If the function around calls `t.Helper()` of package testing before the block, the literal
  does it too.
- `done`, `next` and `err` are other names if the file has them.

### Errors

| Error | When |
|---|---|
| `use needs a value with a method Close, and f, of type T, has no method Close` | |
| `use needs a method Close without parameters that returns an error or nothing, and that of f is Close(now bool) error` | |
| `the error of closing f would be lost: use needs a function whose last result is error` | `Close` returns an error and the function, such as `main`, does not, or its last result is an enum of errors. |
| `cannot return the error of closing f from a lambda that nothing gives a type: assign it to a variable declared with one` | As for a [`?`](#type-and-value-1). |
| `use declares a variable: use f := os.Open(path)?` | `use f`, or `use f = x`. |
| `use declares only one variable: use f := os.Open(path)?` | `use f, err := os.Open(path)`. |
| `expected a variable after use: use f := os.Open(path)?` | `use` at the end of a line. |
| `a use cannot have a label` | `again: use f := x`. |
| `cannot assign to f: the value that use gives it is the one that is closed` | |
| `a defer cannot be after a use in a block that is not the body of the function: do it before, or put the block in another function` | Also an `errdefer` and a `recover`. A `recover` in the value of the `use` is an error too. |
| `goto again jumps back over the use at line 8: put what is after the label in a block` | |
| `cannot assign to err with := here, because the block declares it before its first use: declare the other variables with var, and assign with =` | The declaration of `err` has to go into the function literal, and there is a `defer` or a `recover` between it and the `use`. |

### Coverage

With `-cover`, what is in the block is counted as without the `use`, and the calls of `Close` are
not.

### Debugger and editor

In the body of a function, a step over a `use` is one over a declaration. In another block, Go
calls the function literal from the line of the `}` that ends it: a step over that line does all
the block, and a step into it goes to the `use` and from there line by line. A breakpoint in the
block stops there, with its variables and those from before.

In the editor, `use` has the color of `defer`, completion offers it at the beginning of a
statement, and the variable is as any other.

## `go (...)`: several calls at the same time

```go
func load(ctx context.Context, api *API, id int) (*Page, error) {
	user, orders, total := go (api.User(ctx, id), api.Orders(ctx, id))? $"loading {id}"
	rate, tips := go (api.Rate(ctx, user.Country), api.Tips(ctx, orders[0].ID))?
	return &Page{user, orders, total, rate, tips}, nil
}
```

`go (f(), g())` does the calls at the same time, each one in its goroutine, waits for all of
them, and has the results of all.

### Syntax

```ebnf
Expression = /* those of Go */ | GoExpr .
GoExpr     = "go" "(" Expression "," Expression { "," Expression } [ "," ] ")" .
```

- There are two calls at least. `go (f(), g())` is an error in Go, so that no code changes its
  meaning: a `go` with one call, with parentheses in its function or not, is the statement of
  Go, which does not wait. `go (f())` is an error, as there.
- It is an operand, so it can be wherever Go takes a value, and `go (f(), g())?` has its `?`
  after the parentheses. It can also be a statement, with a `?` or without it.
- The calls can be in several lines, with a comma after the last one, as the arguments of a
  call.

`goty fmt` writes it with a blank after `go`, and the calls as the arguments of a call.

### Type and value

- Each expression is a call of a function or a method. A conversion, a variant of an enum, or a
  built-in function that a statement cannot call, such as `len`, is an error. So is a call after
  a `?.`.
- The value has the results of all the calls in the order of the source, as if they were those
  of one call: `a, err1, b, err2 := go (f(), g())`. A call without results adds none. If there
  is only one in all of them, it can be anywhere that a value can, and if there are several,
  where Go takes a call with several: an assignment, a `return`, or all the arguments of a call. They can also be
  [the value of a `match`](#the-results-of-a-call).
- With a [`?`](#-return-the-error), the last result of each call that has an `error` there, or an enum of errors, is
  not in the value. If one is not nil, the function returns it. One of the calls has to have it
  at least, and the others do not need to. If the function returns an enum of errors, all of them must be of that
  type, or a function after the `?` says which one it returns.
- It always waits for all the calls, also when one fails. The error that a `?` returns is the
  first one in the order of the source, and not in time, so that it is always the same.
- If one fails, the others go on: what stops them is a `context`, if they look at it.
- The functions, their receivers and the arguments are evaluated before any call begins, from
  left to right, as those of a `go` statement: an error in one of them, such as that of a `?` in
  an argument, comes before the calls. As in an [`errdefer`](#errdefer-undo-after-an-error), the
  panic of the method of a nil interface, or of the address of a field through a nil pointer,
  comes with the call, in its goroutine.
- The calls run in goroutines of their own. What several of them change needs a mutex, or
  something like it, as in any goroutine. What is after `go (...)` sees all that they did.
- A panic in one of the calls ends the program, as in any goroutine: a `recover` in the function
  that has the `go (...)` does not see it. In the same way, `runtime.Goexit` only ends the call
  that it is in, whose results are zero values, so that a `t.Fatal` or an
  [`assert`](#assert-what-has-to-be-true-in-a-test) there does not end the test.

### Translation

The results are variables, and a `sync.WaitGroup` waits for the calls. The example at the
beginning becomes:

```go
func load(ctx context.Context, api *API, id int) (*Page, error) {
	var (
		user       *User
		orders     []Order
		total      int
		err1, err2 error
		wg         sync.WaitGroup
	)
	wg.Go(func() { user, err1 = api.User(ctx, id) })
	wg.Go(func() { orders, total, err2 = api.Orders(ctx, id, 1) })
	wg.Wait()
	if err := cmp.Or(err1, err2); err != nil {
		return nil, fmt.Errorf("loading %v: %w", id, err)
	}
	tmp1 := user.Country
	tmp2 := orders[0].ID
	var (
		rate       float64
		tips       []string
		err3, err4 error
		wg2        sync.WaitGroup
	)
	wg2.Go(func() { rate, err3 = api.Rate(ctx, tmp1) })
	wg2.Go(func() { tips, err4 = api.Tips(ctx, tmp2) })
	wg2.Wait()
	if err := cmp.Or(err3, err4); err != nil {
		return nil, err
	}
	return &Page{user, orders, total, rate, tips}, nil
}
```

- What the calls need goes into variables before them if something can change it, as in an
  [`errdefer`](#translation-3): what a goroutine reads, nothing writes. The statements of a
  function literal without parameters nor results are in the function of the goroutine.
- The variables of a `:=` are those of the results. In any other place, such as an assignment or
  the argument of a call, the results have variables of their own, `tmp1`, `tmp2`..., which what
  is around uses. A result that nothing uses has none.
- `err1`, `err2`..., `wg` and `wg2` are other names if the file has them.
- `sync.WaitGroup` has the method `Go` since Go 1.25, and `cmp.Or` is from Go 1.22. If the
  `go.mod` or the `//go:build` of the file has an earlier version, the calls are in `go`
  statements with `wg.Add(1)` and `defer wg.Done()`, and `if err1 == nil { err1 = err2 }` finds
  the first error.

### Errors

| Error | When |
|---|---|
| `go (...) is for several calls at the same time: there have to be two at least` | `x := go (f())`. |
| `expression in go must not be parenthesized` | That of Go, for the statement `go (f())`. |
| `go (...) is for calls of functions, and x is not one` | |
| `the ? for calls at the same time goes after the parentheses, and is for all of them: go (...)?` | `go (f()?, g())`. |
| `cannot use ? on calls of which none has an error as its last result: go (f(), g()) (...)` | |
| `a call after ?. cannot be in go (...), since there may be nothing to call: do it in a function literal` | `go (a?.f(), g())`. |
| `the left of ?? cannot be go (...): put its results in variables` | |
| `assignment mismatch: 1 variable but go (f(), g()) returns 2 values` | As for a call. |
| `cannot name the type of this operand of a call of go (...), T: ...; do the call in a function literal` | As with `errdefer`: a value that needs a variable has a type that the file cannot write. |
| `cannot name the type of a result of this call, T: ...; do the call in a function literal whose results have types that you can name` | The variable for the result needs a type, and it has names that the file cannot write, such as a type that another package does not export. |

### Coverage

With `-cover`, the calls are part of the block that they are in. What the `?` does with an error
is a block with one statement, as after one call, and so is the body of a function literal.

### Debugger and editor

A step over `go (...)` goes through the lines of its calls, which begins them, and then to what
is after it, when all of them have ended. A breakpoint in a function that one of them calls
stops in its goroutine.

In the editor, `go` has the color of a keyword, everything works in the calls as in any other,
and the variables have the types of the results. Completion offers `go` where a value goes.

## `go for`: all the elements of a list at the same time

```go
func thumbnails(ctx context.Context, store *Store, urls []string) ([]Thumb, error) {
	thumbs := go(8) for i, url := range urls {
		use body := store.Get(ctx, url)?
		img := decode(body)? $"decoding {url}"
		name := $"{i:04d}.png"
		store.Put(ctx, name, img)?
		return Thumb{URL: url, Name: name, Width: img.Width}
	}? $"{len(urls)} thumbnails"
	return thumbs, nil
}

users := go for _, id := range ids { api.User(ctx, id) }?

go(4) for _, service := range services { service.Ping(ctx) }?
```

[`go (...)`](#go--several-calls-at-the-same-time) is for a number of calls that is known. `go for`
does the same for each element of a list: it runs the body for all of them at the same time, each
one in its goroutine, waits for all, and has their values in the order of the list. `go(8) for`
runs 8 at the same time at most.

### Syntax

```ebnf
Expression = /* those of Go */ | GoForExpr .
GoForExpr  = "go" [ "(" Expression ")" ] "for" [ Identifier [ "," Identifier ] ":=" ] "range" Expression Body .
Body       = "{" Expression "}" | Block .
```

- It is only for a loop with `range`, and its variables are always new ones, with `:=`. The list
  can be all that `range` takes: a slice, an array, a string, a map, an integer, a channel or an
  iterator.
- It is an operand, so it can be wherever Go takes a value, and a `?` for the whole goes after the
  `}`. It can also be a statement.
- The `for` is in the line of the `go`. What is between the `for` and the `{` is as in a loop of
  Go. A composite literal there [needs parentheses](#composite-literals-in-the-header-of-a-statement)
  only if it is not the whole list.
- In Go, `go for` and `go (8) for` are errors, so no code changes its meaning.

`goty fmt` writes it as the loop that it is, with the limit next to `go`. A body in one line stays
in one line.

### The body

The body is as a function that each element calls:

- If it is an expression alone, that is the value of the element. If it is a call with a value and
  an error, they are those of the element. If the call has none, neither has the element, nor if it
  is a [variant with a `?`](#type-and-value-1).
- Otherwise it is a block, and `return v` gives the value. All the values have the same type, as
  in a [lambda](#lambdas), and each way through the block ends in a `return` if some have a
  value.
- A [`?`](#-return-the-error) in the body returns the error from the element, and not from the function
  around. `return err`, with an `err` of the type `error`, does the same, as `return v, err` does with
  both.
- The error can have the type of an [enum of errors](#enums-of-errors), as that of `{ parse(text) }`. Without
  another value, as in `{ check(text) }`, it is the value of the element, unless the loop has a `?`, which returns it.
  In a loop that is a statement, `{ return check(text) }` is the error of the element, which would be lost.
- `continue` ends an element that has no value, as `return` alone does. `break` is an error, since
  the others are running, and so is a `break`, a `continue` or a `goto` to a label from out of the
  body.
- `defer`, [`errdefer`](#errdefer-undo-after-an-error) and
  [`use`](#use-close-a-value-at-the-end-of-its-block) are for the element: what they do comes when it
  ends.
- To give a value to a variable from out of the body, or to a field of one, is an error, since all
  the elements would do it at the same time. Those of the loop and those that the body declares are
  of the element. What the compiler does not see is as in any goroutine: `list[i] = v` is right
  if each element has its `i`, and a map or what a pointer points to needs a mutex.
- An `if` or a `match` that begins a block is a statement, as everywhere else. A `match` that is
  the whole body has the value of its arms if something uses that of the loop. An `if` needs a
  `return`: `{ return if n > 0 { n } else { -n } }`.

### Type and value

- If the elements have a value of type `T`, that of the whole is a `[]T` with one for each element,
  in the order of the list, and not in that of time. For a map, that is the order of this run of the
  loop. For an empty list it is an empty slice, and not nil.
- If the body can give an error, the whole has one too, after the slice: `users, err := go for ...`.
  It is the first one in the order of the list, so that it is always the same with the same
  errors, and nil if there are none. The slice has the value that each element gives, also with its
  error: that of `return v, err` is `v`, and that of a `?` or of `return err` is zero, as those of the
  elements that did not start.
- The error of the whole is of type `error`, also if those of the elements are of an enum of errors. In a function
  that returns such an enum, the `?` after the `}` needs a function: `go for ... { ... }? err => EnvError.Bad("all", err)`.
- With a `?` after the `}`, the value is only the slice, and the function returns the error. If
  the loop is a statement whose body has a `?`, returns an error or has a `use` that can give one, it
  needs that `?`, or the error would be lost. As in Go, the error of a call that is the whole body,
  `{ check(id) }`, can be left without looking at it.
- If the elements have neither a value nor an error, the loop is a statement.

### When each element runs

- What is after `range` and the limit are evaluated once, first the limit. A limit that is a
  constant below 1 is an error, and any other one below 1 counts as 1. As the size of a channel, it
  has to fit in an `int`.
- Without a limit, all the elements of a list start. With one, each element waits for its turn,
  in the order of the list, and after one ends with an error no other starts. So does the loop
  with a channel or an iterator, with a limit or without it, but it only sees that when it has the
  next value.
- It always waits for all that have started, also after an error. What stops those is a `context`,
  if they look at it: the errors that they give then are as any other, and one of them can be the first
  in the order of the list.
- All that comes after the loop sees what the elements did.
- A panic in the body ends the program, as in any goroutine: a `recover` in the function around
  does not see it. In the same way, a `t.Fatal` or an
  [`assert`](#assert-what-has-to-be-true-in-a-test) in the body only ends its element, whose value
  is zero: the test fails, but goes on.
- An iterator runs in the function around, as in any loop. If it panics, nothing waits for the elements
  that have started.

### Translation

A `sync.WaitGroup` waits for the elements, whose values and errors are in slices, and a channel has
a place for each one that can be running. The example at the beginning becomes:

```go
func thumbnails(ctx context.Context, store *Store, urls []string) ([]Thumb, error) {
	var (
		thumbs = make([]Thumb, len(urls))
		errs   = make([]error, len(urls))
		limit  = make(chan struct{}, 8)
		failed atomic.Bool
		wg     sync.WaitGroup
	)
	for i, url := range urls {
		limit <- struct{}{}
		if failed.Load() {
			break
		}
		wg.Go(func() {
			defer func() { <-limit }()
			thumbs[i], errs[i] = func() (_ Thumb, err error) {
				body, err := store.Get(ctx, url)
				if err != nil {
					return Thumb{}, err
				}
				defer func() { err = cmp.Or(err, body.Close()) }()
				img, err := decode(body)
				if err != nil {
					return Thumb{}, fmt.Errorf("decoding %v: %w", url, err)
				}
				name := fmt.Sprintf("%04d.png", i)
				if err := store.Put(ctx, name, img); err != nil {
					return Thumb{}, err
				}
				return Thumb{URL: url, Name: name, Width: img.Width}, nil
			}()
			if errs[i] != nil {
				failed.Store(true)
			}
		})
	}
	wg.Wait()
	if err := cmp.Or(errs...); err != nil {
		return nil, fmt.Errorf("%v thumbnails: %w", len(urls), err)
	}
	return thumbs, nil
}

users := go for _, id := range ids { api.User(ctx, id) }?

// is

var (
	users = make([]*User, len(ids))
	errs  = make([]error, len(ids))
	wg    sync.WaitGroup
)
for i, id := range ids {
	wg.Go(func() { users[i], errs[i] = api.User(ctx, id) })
}
wg.Wait()
if err := cmp.Or(errs...); err != nil {
	return nil, err
}
```

- What the loop does not need is not there: without a limit there is no channel, and without errors
  neither `errs` nor `failed`.
- A channel or an iterator has no length that is known, so the slices grow, and a `sync.Mutex`
  locks them.
- `errs`, `limit`, `failed`, `mu`, `next` and `wg` are other names if the file has them, or if there
  are several loops in the function.
- If the `go.mod` or the `//go:build` of the file has a Go before 1.22, whose loops have the same
  variables for all the elements, each element has a copy of them, and a loop finds the first error in
  place of `cmp.Or`. Before Go 1.25 there are `go` statements with `wg.Add(1)` and `defer wg.Done()`,
  and before 1.19 an `int32` in place of the `atomic.Bool`.

### Errors

| Error | When |
|---|---|
| `go for is only for a loop with range: go for i, x := range list { … }` | `go for i := 0; i < n; i++ { ... }`, or without anything. |
| `each element of go for has its own variables: declare them with :=` | `go for _, x = range list { ... }`. |
| `missing limit in go () for: how many elements can run at the same time` | |
| `the limit of go for must be at least 1, and is 0: no element could run` | A constant. |
| `the limit of go for is how many elements can run at the same time, an integer, and not x` | |
| `cannot assign to total in the body of go for: total is not of the element, and all of them would do it at the same time` | `go for _, x := range list { total += x }`. Return the values, and add them after the loop. |
| `break cannot end a go for, whose elements are all running: return an error for no other one to start` | |
| `the error would be lost: put a ? after the body of go for, or give its error to a variable` | A statement `go for ... { f()? }`. |
| `cannot use ? on a go for whose body never gives an error` | |
| `missing return` | Some ways through the body return a value, and others end without one. |
| `the element has no value here, and others have one: return it` | A `continue`, or a `return` alone, in a body with values. |
| `the body of go for returns values of different types: T and U` | As in a lambda. |
| `x is an error, and others give a value of type T: return it after a value, or convert it to error` | `return &NotFound{}` alone, whose type is not `error`: write `return zero, &NotFound{}`. |
| `each element of go for has one value, or one and an error, and not 3` | |
| `the value of an element of go for cannot be an error, which is that of the element` | `return err, nil`. |
| `an if that begins a statement has no value: write return if … for the value of the element` | `x := go for ... { if a { 1 } else { 2 } }`. |
| `cannot use errdefer in the body of a go for that never gives an error` | |
| `the left of ?? cannot be go for: put its value in a variable` | |
| `assignment mismatch: 1 variable but go for … gives 2 values` | As for a call: the body can fail, so there is an error too. |
| `cannot name the type of the values of this go for, T: ...; give them one that you can name` | The slice needs a type, and it has names that the file cannot write. |

### Coverage

With `-cover`, the body is a block, or several, as that of any other loop, also if it is an
expression alone. What a `?` does with an error is a block with one statement.

### Debugger and editor

A step over `go for` does the whole loop. A breakpoint in the body stops in the goroutine of an
element, with the variables of the loop and those that the body declares, and the steps from there
are in that element.

In the editor, completion offers `for` after `go`, and everything in the body has its information.
"Convert to ?" is also for the errors that the body returns.

## `?.`, `??` and `??=`: values that can be missing

```go
city := user?.Address?.City         // "" if user or its address is nil
name := user?.Name ?? "nobody"      // if user is nil
port := config.Port ?? 8080         // Port is a *int, and port an int
count := stock["milk"] ?? -1        // if the map does not have the key
number := strconv.Atoi(text) ?? 0   // if there is an error
home := os.LookupEnv("HOME") ?? "/" // if there is no such variable
defer file?.Close()                 // nothing if file is nil

options ??= &Options{}              // if options is nil
options.Log ??= slog.Default()      // if it has no Log
ages["ana"] ??= 18                  // if the map does not have the key
```

`x?.name` is `x.name`, but if `x` is nil, instead of a panic there is a zero value.
`a ?? b` is `a`, or `b` if there is nothing in `a`. `a ??= b` assigns `b` to `a` if there is
nothing in `a`.

### Syntax

```ebnf
PrimaryExpr = /* those of Go */ | PrimaryExpr "?" Selector .
Expression  = /* those of Go */ | Expression "??" Expression .
Assignment  = /* those of Go */ | Expression "??=" Expression .
```

- After the `?.` there is a name: a field or a method. A type assertion, `x?.(T)`, is an
  error.
- `??` has its precedence between the comparisons and `+`, as in Swift and Kotlin:
  `user?.Age ?? 0 >= 18` is `(user?.Age ?? 0) >= 18`, and `a ?? b + 1` is `a ?? (b + 1)`.
  It goes from right to left, so `a ?? b ?? c` is the first one that there is.
- Where there are several `?` together, the first ones are for the error of a call:
  `f()??.name` is the `name` of the result of `f()?` if it is not nil, and `f()??? x` is
  `f()? ?? x`.
- A line break after a `??` goes on with the expression, and before it ends the statement,
  as with any operator.
- `??=` is a statement, as `+=`: it has no value, and it can be in the header of an `if`, a
  `switch` or a `for`, as in `if o ??= options(); o.Log == nil`. There is one expression at
  each side.

`goty fmt` writes no spaces around `?.`, and one at each side of `??` and `??=`.

### Type and value

- What is before a `?.` can be nil: a pointer, an interface, or a type with methods that is
  a function, a map, a slice or a channel. If it is a call whose last result is an `error`, or an
  [enum of errors](#enums-of-errors) after other results, it is the [other `?`](#-return-the-error):
  the types tell them apart, so a program with `open()?.Name()` means what it did.
- If `x` is nil, all that follows the `?.` in the operand is skipped: the other selectors,
  the calls with their arguments, the indexes, the type assertions. In
  `user?.Address.City`, no second `?.` is necessary for a nil `user`; it is if the address
  can be nil too. Parentheses end the operand: `(user?.Address).City` panics.
- The value then is the zero value of the type that the operand has, which does not change:
  `user?.Name` is a `string`. If it is a call with several results, they all are zero
  values; if it has none, it is a statement, also in `defer` and `go`.
- `x` is evaluated once.
- The operand is a value, not a variable: there is no `user?.Name = "x"` and no
  `&user?.Name`. Nor is it a constant, or the form with two values of an index or a type
  assertion.
- The left of a `??` is one of these, in parentheses or not:
  - an operand with `?.`, which is missing if a nil skipped something. If it can be nil
    itself, also if it is nil: in `user?.Port ?? 8080`, with a `*int`, if there is no user
    or the user has no port;
  - the index of a map, `m[k]`, also after a `?.`, which is missing if the map does not have
    the key. If its values can be nil, also if it is nil;
  - a call with two results, a value and an `error`, an [enum of errors](#enums-of-errors) or a boolean, also
    after a `?.`. The value is missing if the error is not nil, or the boolean is false, whatever the value
    is: `strconv.Atoi(text) ?? 0` is 0 for a number that is too big, and not the biggest
    one. If it can be nil, also if it is nil without an error. With a `?` for the error
    before, as in `f()? ?? x`, it is what the call returns without it;
  - a [field that can be absent](#fields-that-can-be-absent), which is missing if it is;
  - any other value that can be nil, which is missing if it is.

  Zero values are not missing: `user?.Name ?? "nobody"` is `""` if there is a user without a
  name. For that there is `cmp.Or`. If the left can never be missing, it is an error.
- A `??` loses the error of the call: nothing returns it or shows it. To return it there is
  `?`, and to look at it, an `if`. A call with more results, or with others, cannot be the
  left of a `??`.
- The right is evaluated only if the left is missing. It can have calls with a `?`, which
  return from the function. It can also be a [variant of an enum of errors with a
  `?`](#type-and-value-1), which always returns it: `s.items[id] ?? StoreError.NotFound("item", id)?`. The type
  is then that of the left, and a pointer stays a pointer, which is not nil. So can a call of `panic`, for what is
  missing only because of a mistake in the program: `handlers[name] ?? panic($"no handler {name:q}")`.
- The type of `a ?? b` is that of `a`, if `b` can be assigned to it. Otherwise, if `a` is a
  pointer and `b` can be assigned to what it points to, it is that type, and the value is
  `*a`. Otherwise, it is the type of `b`, if `a` can be assigned to it: `file ?? os.Stdin`,
  with an `io.Reader` on the right. The place where it goes does not matter:
  `var port any = config.Port ?? 8080` is an `int`, never a pointer.
- The result of a `??` is not a variable either, and never a constant.
- The left of a `??=` is what can be at the left of an assignment, so it has no `?.`, and can be
  missing as for a `??`: a value that can be nil, if it is, or the index of a map, if the map
  does not have the key, or if it has a nil, or a field that can be absent, if it is. If it can never
  be missing, it is an error.
- The right of a `??=` is evaluated only if the left is missing, and can be assigned to it. The
  left keeps its type: with a `*int`, `port ?? 8080` is an `int`, but `port ??= 8080` is an error,
  which says to write `new(8080)`. The right can be nil, and then so is the left.
- The calls at the left of a `??=` run once, before the right, and an index has the value that it
  had before the right: in `list[i] ??= next()`, it does not matter if `next` changes `i`. So has
  any other value on the way, such as that of `list[i].(*T)` in `list[i].(*T).p ??= next()`. As in
  any other assignment, there is a panic for a key of a nil map, for an index that is not in a
  slice and for a field of a nil pointer.

### Translation

Each `?.` is an `if` statement, and a `??` is an [if expression](#if-expressions) in which
the left is the first branch:

```go
city := user?.Address?.City
defer file()?.Close()
port := config.Port ?? 8080
count := stock["milk"] ?? -1
number := strconv.Atoi(text) ?? 0
if user?.Admin { ... }
```
```go
var city string
if user != nil {
	if tmp1 := user.Address; tmp1 != nil {
		city = tmp1.City
	}
}
if tmp1 := file(); tmp1 != nil {
	defer tmp1.Close()
}
var port int
if tmp1 := config.Port; tmp1 != nil {
	port = *tmp1
} else {
	port = 8080
}
var count int
if tmp1, ok := stock["milk"]; ok {
	count = tmp1
} else {
	count = -1
}
var number int
if tmp1, err := strconv.Atoi(text); err == nil {
	number = tmp1
} else {
	number = 0
}
if user != nil && user.Admin { ... }
```

A `??=` is an `if` statement:

```go
opts.Log ??= slog.Default()
opts.Headers["User-Agent"] ??= "goty"
c.users[id] ??= c.fetch(id)?
c.counts[strings.ToUpper(name)] ??= len(name)
```
```go
if opts.Log == nil {
	opts.Log = slog.Default()
}
if _, ok := opts.Headers["User-Agent"]; !ok {
	opts.Headers["User-Agent"] = "goty"
}
if c.users[id] == nil {
	tmp1, err := c.fetch(id)
	if err != nil {
		return nil, err
	}
	c.users[id] = tmp1
}
tmp2 := strings.ToUpper(name)
if _, ok := c.counts[tmp2]; !ok {
	c.counts[tmp2] = len(name)
}
```

A variable of the function is read again instead of going to a `tmp`. In the variables of a
package, where there are no statements, they are in a function literal. All this takes
types, so goty type-checks every package with a `?.`, a `??` or a `??=`.

### Errors

| Error | When |
|---|---|
| `?. must come before a name, not before a type assertion` | |
| `cannot use ?. on a value that is never nil: ...` | Such as a struct. |
| `cannot use ? on f() (value of type T): its last result is not error, and it is never nil` | The same, for a call. |
| `cannot use ?. on nil`, `the left of ?? is nil` | |
| `cannot assign to x?.f: there is no variable if what is before the ?. is nil` | |
| `the left of ?? is never missing: ...` | With numbers and strings, it says that for a zero value there is `cmp.Or`. After a `?`, that this one returns the error already. |
| `the left of ?? can be one value, or one and an error or a bool, but not f() (value of type (T, U))` | |
| `the left of ?? cannot be a type assertion, which panics if the value has another type: ...` | |
| `the sides of ?? have different types: T and U` | If one of them is a variant of an enum of errors, the message says how to return it: `(to return the error, write E.V?)`, if the function around can return it. So do those of the branches of an `if` and of the arms of a `match`. |
| `the left of ??= is never missing: ...` | As with `??`. |
| `cannot use 8080 (untyped int constant) as *int value in assignment: the right of ??= has the type of the left (write new(8080))` | Before Go 1.26, where `new` takes no values, it says to write `&v`, with a variable. |
| `assignment operation ??= requires single-valued expressions` | `a, b ??= f()`, as with `+=`. |
| `cannot name the type of this operand with ?., T: ...; use an if statement` | As with [if expressions](#errors). |
| `the translation needs the predeclared nil, which has another meaning here: rename what hides it` | The comparison with `nil` needs it, also for the `?` after a call. The same can happen with `panic` and a `match`, and with `len` and a pattern for a slice. |

### Coverage

With `-cover`, the right of a `??` or a `??=` is a block, as a branch of an if expression: the
profile shows whether the tests have needed it. A `?.` is not, as the operands of `&&` are not.

### Debugger and editor

A step goes to the lines of the operand that run, and not to those that a nil skips. The
editor knows the fields and methods after a `?.` as after a `.`. The hover of a `??` says when
the value is the one on its right, and whether an error is lost, and that of a `??=`, when it
assigns something.

The code action "Convert to ??=" turns `if x == nil { x = v }` and
`if _, ok := m[k]; !ok { m[k] = v }` into `x ??= v` and `m[k] ??= v`. It is not there if the
program would not do the same: if there is a call in `x`, which would run once, if `v` could
change an index of `x`, which the `if` reads again, or if the values of the map can be nil, since
one would be missing too. `goty fmt` does not do it by itself.

## Default values of parameters

```go
func Connect(host string, port int = 80, wait time.Duration = 5*time.Second) (*Conn, error) { ... }

Connect("localhost")                     // port 80, waits for 5 seconds
Connect("localhost", 8080)               // waits for 5 seconds
Connect("localhost", 8080, time.Minute)
```

A call can leave out the last arguments if their parameters have a default value, and, if it
gives [names to the others](#names-of-arguments), any of them.

### Syntax

```ebnf
ParameterDecl = /* those of Go */ | identifier Type "=" Expression .
```

- Only the parameters of declared functions and methods can have one: not those of a
  function literal, a [lambda](#lambdas), a function type or a method of an interface, nor a
  receiver, a result or the data of an [enum](#enums).
- The parameter needs its name and its own type: in `a, b int = 1` it is not clear which of
  them has the value, so it is an error.

`goty fmt` writes one space at each side of the `=`.

### Type and value

- The value is a constant or `nil`, and can be assigned to the parameter. So it is the same
  in every call, and no call runs code that it does not have. A variant of an enum without
  data, such as `Level.Info`, is a constant.
- The names in it mean what they do where the function is declared, outside the function: it
  cannot use the other parameters.
- If the type of the parameter is an interface, the value is `nil` or an untyped constant,
  whose default type it gets, as in any conversion of Go. The type cannot be a type
  parameter, but it can have one: `list []T = nil`.
- All the parameters after one with a default value need one too, but for a final `...`,
  which can already be missing and cannot have one.
- A call can leave out arguments from the last one. To leave out one in the middle, those
  after it need [their names](#names-of-arguments). With a final `...`, the arguments for it
  need all the others before them. `f(g())`, where `g` has
  several results, and `f(list...)` have to give them all.
- The call has to name the function or the method: `Connect(...)`, `net.Connect(...)`,
  `conn.Close(...)`, `Make[int](...)`. The type of a function does not have its default
  values, as in Go it has no names of parameters that matter: in a variable,
  `connect := Connect`, in a field, as an argument, in a method expression such as
  `(*Conn).Close` or behind an interface it needs all its arguments.
- Every `.gty` file can leave them out, of functions in any file, package or module. A `.go`
  file has to give them all.

### Translation

The function loses its default values, and the calls get them:

```go
func Connect(host string, port int = 80, wait time.Duration = 5*time.Second) (*Conn, error) { ... }

Connect("localhost")
```
```go
func Connect(host string, port int, wait time.Duration) (*Conn, error) { ... }

Connect("localhost", 80, 5*time.Second)
```

The value is written as the function has it, with the packages that its names need, if there
it means the same. If it does not, because it has a name that is not exported or that the
call cannot see, it is a literal: the constant that it is. A package that uses a function
with default values, its own or one of another package, is type-checked.

As the values are in the calls, changing one in a library takes compiling again what uses
it, as with a constant. go does it by itself.

### Errors

| Error | When |
|---|---|
| `only the parameters of a declared function or method can have default values` | |
| `a default value must come after the name and the type of its parameter` | In `f(int = 1)` or `f(n = 1)`. |
| `a default value is for one parameter, which needs its own type` | In `f(a, b int = 1)`. |
| `the default value of a parameter must be a constant or nil: ...` | |
| `the default value of a parameter of an interface type must be an untyped constant or nil: ...` | |
| `parameter x cannot have a default value: its type is a type parameter` | |
| `parameter x needs a default value, since the parameter before it has one` | |
| `the last parameter of a variadic function has no default value: it can already be missing` | |
| `cannot use ... as T value in default value` | It is not of the type of the parameter. |
| `not enough arguments in call to f` | As in Go, with all the parameters. |
| `the default value of x is nil, which has another meaning here: rename what hides it` | At the call. |

### Coverage

The calls have the positions of the source, with or without the values that goty adds to
them. A default value is not a block.

### Debugger and editor

In a debugger, the function has its values as any other argument. In the editor, hovers and
the help for the arguments of a call show the default values, and there are no errors or
hints about the arguments that goty adds.

## Names of arguments

```go
func Connect(host string, port int = 80, wait time.Duration = 5*time.Second) (*Conn, error) { ... }

Connect("localhost", wait: time.Minute)       // port 80
Connect(host: "localhost", port: 8080)
strings.Repeat("-", count: 20)
Shape.Rect(width: 2, height: 3)
```

An argument can have before it the name of its parameter. Then it is for that one, whatever
its place is, and the parameters before it can be missing if they have a [default
value](#default-values-of-parameters).

### Syntax

```ebnf
Arguments = /* those of Go */ | "(" ArgumentList [ "," ] ")" .
ArgumentList = Argument { "," Argument } .
Argument = [ identifier ":" ] Expression .
```

- An argument without a name is for the parameter that is in its place, as in Go. It can come after
  others that have one if those are in the places of their parameters too, as in
  `Connect(host: "localhost", 8080)` and `retry(times: 3, () => { ... })`. After one that is out of its place,
  all have a name.
- An argument with a name is one value: not `list...`, nor the results of a call that has
  several.

`goty fmt` gives them the form of the fields of a composite literal.

### Type and value

- The call has to name a declared function or a method: `Connect(...)`, `net.Connect(...)`,
  `conn.Close(...)`, `Make[int](...)`. It can be in any file, package or module, in `.go`
  files and in the standard library too, because the name is the one that the parameter has
  in its declaration. The type of a function says nothing about the names, so there are none
  in the call of a variable, a field, an argument, a function literal, a method expression
  such as `(*Conn).Close` or a method of an interface. The methods of an enum with data are
  declared, so they do have them. There are none for built-in functions, conversions, and the
  functions of C in cgo.
- The [data of a variant](#enums-with-data) of an enum have names in the same way. All of
  them are still necessary. In the patterns of a [`match`](#match), the data go in order,
  without names.
- Each parameter gets one argument. The last one of a variadic function cannot have a name,
  since it can get any number of them.
- The arguments are evaluated in the order in which the call has them, not in the one of the
  parameters.
- The type parameters that a call leaves out are inferred as if the arguments were in the
  order of the parameters.

A parameter of an exported function that gets another name breaks the calls of other
packages that use it, as a field does.

### Translation

The names go away, and each argument goes to the place of its parameter, with the [default
values](#default-values-of-parameters) of those that are missing:

```go
Connect("localhost", wait: time.Minute)
Connect(port: 8080, host: "localhost")
```
```go
Connect("localhost", 80, time.Minute)
Connect("localhost", 8080, 5*time.Second)
```

If another place changes the [order](#order) in which things happen, what would come too
late goes to a variable before the statement:

```go
draw(y: next(), x: next())
```
```go
tmp1 := next()
draw(next(), tmp1)
```

The data of a variant become the fields of its composite literal, with their names.

A package with names of arguments is type-checked.

### Errors

| Error | When |
|---|---|
| `an argument without a name cannot come after one that is out of its place: port is the argument 2 of Connect` | `Connect(port: 8080, "localhost")` |
| `what comes before the : of an argument must be the name of a parameter` | In `f(a.b: 1)`. |
| `missing the value of the argument` | In `f(a: )`. |
| `an argument with ... cannot have a name` | |
| `f has no parameter called x` | |
| `x has two arguments in call to f` | |
| `missing x in call to f` | It has no default value. |
| `x of f cannot have a name in a call: it can have any number of arguments` | |
| `cannot use a name for the 2 values of g()` | |
| `cannot use a name for an argument here: ...` | What it calls is not a declared function or method. |
| `E.V has no x: ...`, `E.V has two values for x`, `missing x in E.V: ...` | With the data of a variant. |

### Coverage

The calls have the positions of the source. The names are not code that runs.

### Debugger and editor

In a debugger, the function has its arguments where they always are. In the editor, the name
of an argument is the parameter: hover shows it, "Go to Definition" goes to it, references
finds the names too, and a new name for the parameter changes them in all the `.gty` files.
Completion offers the names of the parameters that a call does not have yet, and the help for
the arguments shows the one of the name. There are no hints for arguments that have their
name already.

## Required fields and default values of fields

```go
type Server struct {
	Host string        @[required]
	Port int           = 8080
	Wait time.Duration = 30 * time.Second
}

Server{Host: "localhost"}           // port 8080, waits for 30 seconds
Server{Host: "localhost", Port: 80} // waits for 30 seconds
Server{Port: 80}                    // an error: Host is missing
```

A composite literal can leave out the fields that have a default value, and not those that are
required.

### Syntax

```ebnf
FieldDecl  = ( IdentifierList Type | EmbeddedField ) [ "=" Expression ] [ Tag ] [ Attributes ] .
Attributes = "@[" Attribute { "," Attribute } [ "," ] "]" .
Attribute  = identifier [ ":" ( Expression | Type { "," Type } ) ] .
```

- They are in that order, in the line of the field: first the default value, then the tag, and
  the attributes at the end.
- They can be in any struct type: that of a declaration, in a function too, and the one of a
  literal, as in `[]struct { in string @[required]; want int = -1 }{...}`.
- A list of attributes can have several lines, with a comma after the last one. `goty fmt` joins
  them in one, unless there are comments in it.
- The field with a default value needs its name and its own type: not `a, b int = 1`, nor an
  embedded field. The value begins in the line of the `=`.
- `required` is the only attribute that a field has, and it has no value. `@[required]` is for
  all the names before it, `a, b int @[required]`, and can be in an embedded field.
- Any other name is an error, as are the same one twice, two lists, and attributes anywhere
  else. Those of [enums](#attributes) are others, and so is the one of
  [types](#interfaces-that-a-type-has-to-implement), the only one whose value is a list of types.
- `@` means nothing else in goty, as in Go.

`goty fmt` puts the default values, the tags and the attributes in the column where Go has the
tags, and the fields of a struct that has any of the first or the last in their own lines.

### Type and value

- The default value is a constant or `nil`, with the rules of [those of
  parameters](#default-values-of-parameters): it can be assigned to the field, its names mean what they do
  where the struct is declared, and for a field of an interface type it is `nil` or an untyped
  constant. If the type of the field is a type parameter, it cannot have one.
- A literal with the names of the fields, or without any, gets the default values of those that
  it leaves out, and it is an error if one of them is required. One without names,
  `Server{"localhost", 80, 0}`, already has them all in Go.
- A field cannot be required and have a default value, and one called `_` can be neither.
- All this is for composite literals in `.gty` files: `Server{...}`, `&Server{...}`, and those
  without their type, in a slice, an array or a map. Whatever else makes a struct gives it the
  zero value, as in Go: `var s Server`, `new(Server)`, the elements that `make` adds, a field
  that a literal leaves out, whatever its type has, or `json.Unmarshal`. And so do the literals
  in `.go` files, which do not need the required fields either.
- A type whose definition has another struct, `type Proxy Server`, has its fields, with their
  default values and those that are required. An alias is the same type.
- The literals of a generic struct, `List[int]{}`, are like the others. One whose type is a type
  parameter, `T{}`, must have the fields that are required or have a default value in some type
  of the constraint of `T`, since each of them can have its own.

The fields of an embedded struct, if it is not a pointer, are also those of the struct around it:

```go
type Base struct {
	ID   string @[required]
	Kind string = "user"
}

type User struct {
	Base
	Name string
}

User{ID: "a", Name: "Ann"}      // Base: Base{ID: "a", Kind: "user"}
User{Base: Base{ID: "a"}}       // the same: this literal has its own fields
User{Name: "Ann"}               // an error: Base.ID is missing
User{Base: base}                // base has what it has
```

- A literal that has the embedded struct, with its name, says all that is in it. Otherwise, it
  needs its required fields, and gets its default values.
- `@[required]` in the embedded field asks for the struct itself, or for one of its fields.
- A literal can have the fields of an embedded struct since Go 1.27. If the go.mod file says an
  older version, the ones with a default value are an error that asks for the embedded struct.

The fields that are not exported are only for the package that declares the struct. If one that is
required, or has a default value other than `nil`, is missing in a literal of another package, it
is an error: the package has to have a function that makes the struct.

### Translation

The struct loses the default values and the attributes, and the literals get the former:

```go
type Server struct {
	Host string @[required]
	Port int    = DefaultPort `json:"port"`
}

s := Server{Host: "localhost"}
```
```go
type Server struct {
	Host string
	Port int `json:"port"`
}

s := Server{Host: "localhost", Port: DefaultPort}
```

The value is written as in [those of parameters](#default-values-of-parameters), and as a literal if its names
mean something else there. `nil` is not written: it is already the zero value. The fields go at
the end, so what the literal has is evaluated in the same order.

A package that has a composite literal of a named type is type-checked if there is a struct with
required fields or default values in the module, or in those that it requires.

### Errors

| Error | When |
|---|---|
| `missing required field X in struct literal of type T` | With all that are missing. Those of an embedded struct have its name: `Base.ID`. |
| `only package p can have a struct literal of type p.T: its field x, which is required, is not exported` | Or `which has a default value`. If the field is in an embedded struct that is not exported, it has its name: `base.x`. |
| `missing field Base in struct literal of type T: its field x, which is required, is not exported by package p` | A field of an embedded struct, as the next two. |
| `missing field Base in struct literal of type T: its field X, which has a default value, is hidden by another with the same name` | By a field, or by a method. |
| `missing field X in struct literal of type T, a type parameter: it is required in A` | Or `it has a default value in A`. |
| `default value of promoted field Base.X in struct literal of type T requires go1.27 or later` | |
| `a required field cannot have a default value, since all the literals have the field` | |
| `a field called _ cannot be required, since no literal can give it one` | Or `cannot have a default value`. |
| `the default value of a field must be a constant or nil: ...` | And the others of the default values of parameters. |
| `a default value must come after the name and the type of its field` | In an embedded field, or without a type. |
| `a default value is for one field, which needs its own type` | In `a, b int = 1`. |
| `missing the default value, which must be on the line of the '='` | |
| `the default value of a field must come before its tag` | Or `before its attributes`. |
| `the tag of a field must come before its attributes` | |
| `all the attributes of a field must be in one list: @[a, b]` | Also `of an enum`, and `of a variant`. |
| `attributes must come after the field, on its line` | Or `after the variant`. |
| `attributes must come before a type or an enum outside functions, or after a field or a variant, on its line` | Before another declaration, or in a parameter. |
| `unknown attribute x: a field can have required` | |
| `the attribute required is there twice` | |
| `the attribute required has no value` | In `@[required: true]`. |

### Coverage

The literals have the positions of the source, with or without the fields that goty adds. A
default value is not a block.

### Debugger and editor

In a debugger, the struct has all its fields. In the editor, hovering over a struct or a field
shows its default values and attributes, and `@[` completes the names of the attributes. The code
action "Add the required fields" adds to a literal those that it does not have, with their zero
values, for the error that says that they are missing. "Fill T", of gopls, adds all the fields, also
those with a default value.

## Fields that can be absent

```go
type UserPatch struct {
	Name?  string  `json:"name"`  // can be absent, but not null
	Email? *string `json:"email"` // can be absent, null, or a text
}

func (u *User) apply(p UserPatch) {
	if p is UserPatch{Name: name} { // only if it is there
		u.Name = name
	}
	if p is UserPatch{Email: email} { // only if it is there, and it can be nil
		u.Email = email
	}
}
```

A `?` after the name of a field says that a value of the struct can have it or not, which is not the
same as having it with a zero value or with `nil`. In a JSON such as the body of a `PATCH`, one without
the email leaves it as it is, and one with `"email": null` removes it.

### Syntax

```ebnf
FieldDecl = /* those of above */ | identifier "?" Type [ Tag ] .
```

- The `?` is for one field with its own type: `a?, b? int` is an error, and so is one in an embedded
  field, or after the type.
- It can be in any struct type, as [default values](#required-fields-and-default-values-of-fields), and
  in a field that is not exported.

`goty fmt` writes the `?` next to the name, and the types in their column.

### Type and value

- The `?` says nothing about nil: that is for the type of the field. `Name? string` can be absent, and
  `Email? *string` can be absent, and nil if it is there.
- What gives the field a value makes it present: a literal that has it, with its name or without
  any, and an assignment, also with `nil`: `UserPatch{Email: nil}`, `p.Email = nil`. The value is one
  of the type that is written, `p.Name = "Ann"`. In all else that makes a struct the field is absent:
  a literal without it, `var p UserPatch`, `new(UserPatch)`.
- Only what asks whether the field is there can read it. `p.Name` is an error in any other place, and
  so are `&p.Name`, `p.Age++`, `p.Tags[0] = "a"` and `p.Home.City = "Vigo"`, which read it before. These
  can:
  - a pattern of the struct in [`is`](#is) or in [`match`](#slices-arrays-and-structs);
  - the left of a `??`, `p.Name ?? "nobody"`, which is missing if the field is absent, and that of a
    `??=`, `p.Age ??= 18`. If the type of the field can be nil, it is an error: for a `??`, nil is
    missing too, so `p.Email ?? u.Email` would lose the null.
- A pattern with the field takes the struct only if the field is there: `UserPatch{Email: nil}` if it is
  nil, `UserPatch{Email: email}` with any value, and `UserPatch{Email: _}` to only ask. So a `match`
  with patterns for all its values still needs an arm for when it is absent, and the error says it:

  ```go
  func (p UserPatch) says() string {
  	return match p {
  		UserPatch{Email: nil}   => "without email",
  		UserPatch{Email: email} => *email,
  		_                       => "the same email", // missing UserPatch{} (where Email is absent)
  	}
  }
  ```

- Nothing makes a field absent again, other than a new struct. A copy of the struct has the fields that
  it has. A field alone is not copied with its absence, `q.Email = p.Email`: ask for it.
- It cannot be `@[required]`, nor have a default value: with any of them, it would never be absent. It
  cannot be called `_`.
- The fields of an embedded struct can be absent too, and are those of the struct around it, as any
  other.
- Two values of the struct can be compared if the types of its fields can. A field that is absent is not
  equal to one with a zero value.
- `encoding/json` knows these fields, if the program uses it:

  | JSON | `Email? *string` | Written again |
  |---|---|---|
  | `{}` | absent | `{}` |
  | `{"email": null}` | nil | `{"email":null}` |
  | `{"email": "a@x"}` | `a@x` | `{"email":"a@x"}` |

  A null for a type that cannot be nil, `{"name": null}`, is an error of the type
  `*json.UnmarshalTypeError`, and not a zero value: `json: cannot unmarshal null into Go struct field
  UserPatch.name of type string`. From Go 1.27 on, that of the library has only the type. It is so also if
  the type has an `UnmarshalJSON` that takes a null: write `*T` for one that can be null.

  What is there is always written, also an empty text: with these fields, the option `omitempty` of
  the tag does nothing. (With `encoding/json/v2`, it leaves out a null and an empty text that are there.)

  As for any type with an `UnmarshalJSON`, `encoding/json` does not tell it the options of a `Decoder` or an
  `Encoder`. So `DisallowUnknownFields` says nothing of the fields of a struct that is in one of these
  fields, `UseNumber` does not change the numbers in one, and `SetEscapeHTML(false)`, its texts.
- Any other library that uses reflection sees [what the field is in Go](#translation-11), a struct with
  `Set` and `Value`: those for YAML, forms, databases, or validators.

### Translation

The field has a type that goty adds to the package, once, at the end of one of its files:

```go
type UserPatch struct {
	Name?  string  `json:"name"`
	Email? *string `json:"email"`
	Age?   int
}

p := UserPatch{Name: "Ann"}
p.Email = nil
name := p.Name ?? "nobody"
p.Age ??= 18
if p is UserPatch{Email: email} {
	u.Email = email
}
```
```go
type UserPatch struct {
	Name  Field[string]  `json:"name,omitzero"`
	Email Field[*string] `json:"email,omitzero"`
	Age   Field[int]     `json:",omitzero"`
}

p := UserPatch{Name: Field[string]{Set: true, Value: "Ann"}}
p.Email = Field[*string]{Set: true, Value: nil}
var name string
if p.Name.Set {
	name = p.Name.Value
} else {
	name = "nobody"
}
if !p.Age.Set {
	p.Age = Field[int]{Set: true, Value: 18}
}
if p.Email.Set {
	email := p.Email.Value
	u.Email = email
}

// A Field is a field that can be absent: Set says whether it is there.
type Field[T any] struct {
	Set   bool
	Value T
}

func (f *Field[T]) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		switch t := reflect.TypeFor[T](); t.Kind() {
		case reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		default:
			return &json.UnmarshalTypeError{Value: "null", Type: t}
		}
	}
	if err := json.Unmarshal(data, &f.Value); err != nil {
		return err
	}
	f.Set = true
	return nil
}

func (f Field[T]) MarshalJSON() ([]byte, error) { return json.Marshal(&f.Value) }

func (f Field[T]) IsZero() bool { return !f.Set }
```

- The files in Go of the package, and those of others, use `p.Name.Set` and `p.Name.Value`, and
  `Field[string]{Set: true, Value: "Ann"}` to give it a value. In a `.gty` file, the name `Field` does not
  exist, and the package cannot declare something else with it, nor import with a dot another package that
  has these fields too.
- The tag of an exported field gets the option `omitzero`, or a tag with it if there is none, unless
  the one for JSON is `"-"`. `encoding/json` has it since Go 1.24, so an older version in the go.mod
  file is an error.
- The option `string` of the tag, `json:"age,string"`, is an error if it would do something: for
  `encoding/json`, the field is a struct. It is so also for a type parameter that can be a number or a text.
- Each package has its own type, since goty has no library. So `struct{ City? string }`, without a name,
  is not the same type in two packages.
- An assignment with several values, `p.Name, err = read()`, makes the field present also if `err` is not
  nil: it is an assignment like any other.
- In [`goty export`](#goty-export), the file with the type has to be one that is in all the builds that
  have some of these fields. If there is none, because each one has constraints of its own, it is an error.
  `goty export a.gty` also writes the file of the package that has the type, or that had it, if it is another one.

What a library of reflection has to know can be in a file in Go. This one tells the validator of gin, for
`Name? string` with `binding:"omitempty,min=2"`, which panics without it:

```go
func init() {
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterCustomTypeFunc(value[string], Field[string]{}) // and the other types
	}
}

func value[T any](field reflect.Value) any {
	if f := field.Interface().(Field[T]); f.Set {
		return f.Value
	}
	return nil
}
```

### Errors

| Error | When |
|---|---|
| `p.Name can be absent: ask for it with p is UserPatch{Name: name}, or say what to use without it: p.Name ?? v` | To read it without asking. Without the second part if its type can be nil. |
| `the left of ?? can be absent, or present and nil, which would be the same for it: ask for it with ...` | Also `of ??=`. |
| `match is not exhaustive: missing UserPatch{} (where Email is absent)` | With several values that have such a field, it says of which one: `(where p.Email and q.Email are absent)`. |
| `a field that can be absent cannot be required` | |
| `a field that can be absent cannot have a default value: with it, the field would never be absent` | |
| `a field called _ cannot be absent, since no pattern can ask for it` | |
| `a ? is for one field, which needs its own type` | In `a, b? int`. |
| `an embedded field cannot have a ?: only one with a name can be absent` | In `*User?`. |
| `expected the type of User after the ?: an embedded field cannot be absent` | In `User?`. |
| `the ? of a field must come after its name: Email? T` | In `Email *string?`. |
| `a field can only have one ?, after its name` | |
| `a field that can be absent requires go1.24 or later` | |
| `encoding/json does not see the option string in a field that can be absent, and would write a value without quotes` | |
| `a field that can be absent has in Go a type called Field, so the package cannot have something else with that name` | In any of its files. If it is one that the build leaves out, the error ends with `: a_test.go declares it`. |
| `a field that can be absent has in Go a type called Field, and package p has something with that name too: import it with a name, and not with a dot` | |
| `packages p and q have fields that can be absent, for which both have in Go a type called Field: import one of them with a name, and not with a dot` | |
| `cannot use x (...) as T value in ...: the type of a field that can be absent is not the same in two packages` | With structs without a name. |
| `cannot name the type of the field Name, which can be absent, T: ...` | In an assignment or a literal, if its type has a name that the place cannot write. |
| `a field that can be absent needs the predeclared string, but the package declares another string` | And the others that the type has: `any`, `bool`, `byte`, `error`, `nil`, `true`. |
| `in Go, only one file of the package can have the type of the fields that can be absent, but this one would have it in some builds, as linux/amd64, and a.gty in others: ...` | In `goty export`. |

### Coverage

The code of the type is not in the profile. The right of a `??` or a `??=` is a block, as with any other.

### Debugger and editor

In a debugger, the field is a struct with `Set` and `Value`. In the editor, a field has the type that is
written, with its `?`, when hovering over it or over the struct, in the completions and in the list of
symbols, and those of a `.go` file have the one in Go. The completions in the braces of a pattern have the
fields, and `p.Name.` has none. The definition of the type of a field is that of its values. A rename changes the field in the files of both languages.

## Enums

```go
enum Level int { Debug, Info, Warn, Error }

enum Opcode uint8 {
	Nop = 0x90
	Ret = 0xc3
}

// A Shape is a figure.
enum Shape {
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

enum Option[T any] { Some(value T); None }

func (s Shape) Area() float64 {
	return match s {
		Shape.Circle(r)  => math.Pi * r * r,
		Shape.Rect(w, h) => w * h,
		Shape.Empty      => 0,
	}
}

func main() {
	shapes := []Shape{Shape.Circle(2), Shape.Rect(1, 2), Shape.Empty}
	var name Option[string] = Option.None
	fmt.Println(Level.Warn, shapes[0].Area(), Option.Some(3), name)
}
```

An enum is a type whose values are one of its variants. A variant can have data,
each with a name and a type.

### Syntax

```ebnf
TopLevelDecl = /* those of Go */ | EnumDecl .
EnumDecl     = [ Attributes ] "enum" identifier [ TypeParameters ] [ Type ] "{" Variant { Separator Variant } [ Separator ] "}" .
Variant      = identifier [ Parameters ] [ "=" Expression ] [ Attributes ] .
Separator    = "," | ";" | newline .
```

- An enum is declared outside functions. `enum` is a [keyword](#keywords).
- The name of a variant begins with an upper case letter, because its name in Go
  has the name of the enum before: whether other packages see it depends on the
  enum.
- The data of a variant are written as the parameters of a function, and all have
  a name. There is no `...`.
- A variant has data or a value, and not both, but in an [enum of errors](#enums-of-errors),
  whose type is `error`.
- `goty fmt` leaves an enum on one line if it is on one line, with `,` between
  the variants, or `;` if some have data. Otherwise each variant has a line of its
  own, without separators.
- The [attributes](#attributes) of an enum are in the line before it, after its comment, and
  those of a variant in its line. Both are written as [those of a field](#syntax-9).

### Enums without data

If no variant has data, the enum is an integer type, and its variants are
constants of it:

- The type is the one after the name of the enum, which must be an integer type:
  `enum Opcode uint8 { ... }`. Without one, `enum Level { ... }`, it is `int`, and
  [`goty fmt` writes it](#types-that-goty-fmt-writes).
- The values are 0, 1, 2... in the order of the declaration. Or all the variants
  have a value, a constant that fits in the type; two cannot have the same one.
  The value can use other variants, as in `Int = Opcode.Ret + 1`, and `iota`, which
  is the place of the variant: `enum Perm { Read = 1 << iota; Write = 1 << iota }`.
- `Level.Warn` is a constant of type `Level`. It can be anywhere a constant can:
  the length of an array, the key of a composite literal, a `case`.
- The type has a method `String() string` that gives the name of the variant, or
  `Level(7)` for a value that has none, unless the package declares that method.
- As with any integer type of Go, a conversion such as `Level(7)` gives values
  that no variant has.

### Attributes

An enum without data can have three, in any order: `flag`, `json` and `sql`.

```go
// Role is what somebody does.
@[json]
enum Role {
	Admin  @[json: "admin"]
	Editor @[json: "editor"]
	Guest
}

@[flag, json]
enum Perm uint8 { Read, Write, Exec }

json.Marshal(Role.Admin)    // "admin"
p := Perm.Read | Perm.Write // Read|Write
p.Has(Perm.Read)            // true
```

With `@[flag]`, a value can have several variants, because each one is a bit:

- A variant without a value is the bit after the highest one of those before it: 1, 2, 4...
- Some variants can have a value, in contrast to the other enums: one bit, zero, or the bits of
  other variants, as in `All = Perm.Read | Perm.Write`.
- The type has the method `Has(flags Perm) bool`, which tells if a value has all the bits of
  `flags`. The operators are those of Go: `p | q`, `p & q`, `p &^ q`.
- `String` gives the name of the variant that is the whole value, if there is one, or else those
  of its bits: `Read|Write`. The bits of no variant are as in `Read|Perm(64)`, and zero is
  `Perm(0)` if it has no name.
- [`match`](#match) and [`is`](#is) compare the whole value, as `==`: `p is Perm.Read` is false if
  `p` has another flag too, and `p.Has(Perm.Read)` is true. So a `match` needs an arm for any other
  value: `_`.

With `@[json]`, the values are their names in JSON, and not numbers:

- The name is that of the variant, or the one in its attribute, which is the literal of a string:
  `Admin @[json: "admin"]`. A new name for a variant without the attribute is a new name in JSON.
- The type has the methods `MarshalText() ([]byte, error)` and `UnmarshalText(text []byte) error`,
  the latter with a pointer as receiver. `encoding/json` uses them for values and for the keys of
  maps, and so do other packages, such as `encoding/xml` and `flag`.
- A value that no variant has is an error when it is written, as is a name that no variant has when
  it is read, and then the value stays as it was: `unknown Role "boss"`. So is a number.
- With `@[flag]` too, the names of several flags have a `|` between them: `"Read|Write"`. Zero is
  `""`, unless a variant has that value.

With `@[sql]`, the values are their names in a database, and not numbers:

```go
@[json, sql]
enum Extra {
	Gift @[json: "gift"]
	Fast @[json: "fast", sql: "in a hurry"]
}

db.Exec("insert into orders values (?, ?)", id, Extra.Fast) // in a hurry
var extra Extra
db.QueryRow("select extra from orders where id = ?", id).Scan(&extra)
```

- The name is the one in the attribute `sql` of the variant, which is the literal of a string. Without
  it, it is the one in its attribute `json`, and without that one, the name of the variant.
- The type has the methods `Value() (driver.Value, error)` and `Scan(src any) error`, the latter with a
  pointer as receiver. They are the interfaces `driver.Valuer` and `sql.Scanner`, which `database/sql`
  and others, such as pgx, look for. The file does not need to import the package `database/sql/driver`.
- A value that no variant has is an error when it is written, as is a name that no variant has when it
  is read, and then the value stays as it was: `unknown Extra "big"`. `Scan` reads a `string` or a
  `[]byte`, and any other type is an error.
- A null is an error too. For a column that can have it, there are `sql.Null[Extra]` and `*Extra`.
- An enum with `@[flag]` cannot have it: a number is better for several flags, and it needs no attribute.
- `@[json]` does not say anything to a database. Without `@[sql]`, the value goes as the number that it is,
  or as the text that `String` gives if the driver prefers it, which is what pgx does for a column of text.

A package cannot declare the methods that the attributes give, but `String`.

Any enum, also one with data, can have a fourth one after them, which gives it nothing:
[`implements`](#interfaces-that-a-type-has-to-implement).

### Enums with data

If some variant has data, the enum is an interface that only its variants
implement:

- `Shape.Circle(2)` is a value of type `Shape`, with its data in the order of the
  declaration, or [with their names](#names-of-arguments): `Shape.Rect(h: 2, w: 1)`. All of
  them are necessary. A variant without data has no parentheses: `Shape.Empty`.
- The zero value of the type is `nil`, which is none of its variants.
- The package of the enum can declare methods for it, in `.gty` files that are
  not tests. Their receiver is not a pointer. They are called on any value of the
  enum, but for `nil`, as with any interface.
- Two values are equal if they are the same variant and their data are equal. As
  with any interface, the comparison panics if the data cannot be compared.
- A variant is not a type of goty: `Shape.Circle` cannot be the type of a variable.
  To read the data there are [`match`](#match) and [`is`](#is).

An enum with data can have type parameters. After its name, the type arguments can
be missing if the data give them, or the type that the place of the value wants:
`Option.Some(3)` is an `Option[int]`, and `Option.None` can be returned from a
function with a result `Option[int]`. Otherwise, they go after the name:
`Option[int].None`. It is better if they are always there, and
[`goty fmt` writes them](#types-that-goty-fmt-writes).

### Enums of errors

If the type of an enum is `error`, its values are errors, and the value of each variant is its
message:

```go
// StoreError is what goes wrong in the store.
enum StoreError error {
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Conflict(id, saved, sent int) = $"order {id}: the version is {saved}, not {sent}"
	Query(sql string, err error)  = $"{sql:q}: {err:w}"
	Closed                        = "the store is closed"
}

func (s *Store) Get(id int) (Item, error) {
	if s.closed {
		return Item{}, StoreError.Closed
	}
	item := s.items[id] ?? StoreError.NotFound("item", id)?
	return item, nil
}
```

It is an enum with data, also if none of its variants has some: in Go it is an interface, its zero
value is `nil`, it can have type parameters and methods, and its only attribute is
[`implements`](#interfaces-that-a-type-has-to-implement). Besides:

- Every variant has a message, any expression whose type is `string`. The data of the variant are
  variables in it, and hide whatever has their name outside. It is evaluated each time that
  something calls `Error`, and not when the value is made.
- The messages give the enum its method `Error() string`.
- The format `w`, as in `{err:w}`, says that the error of the variant has that one inside, as in
  [`errors.New`](#strings-with-values-inside): its text is that of `{err}`, and `errors.Is` and
  `errors.As` look in it, because the variant has the method `Unwrap() error`. With several,
  that is `Unwrap() []error`, which leaves out those that are `nil`. The string has to be the
  whole message.
- The package cannot declare `Error` nor `Unwrap` for the enum. It can declare `Is` and `As`, and
  any other method.
- A [`?`](#-return-the-error) after a variant always returns it from the function, and can be where a value is
  expected, as above. After a variable of the type of the enum, `e?`, it returns the error if there
  is one, since the variable can be nil.
- It can be the last result of a function, `func parse(text string) (Line, ParseError)`, which then only returns
  those errors: a [`?`](#type-and-value-1) in it is for them, and for the others with a function that says which one.
- In a [`match`](#an-error-as-the-value) on an error, and with `is`, the patterns can be variants.
  In a match on a value of the enum itself, the arms are those of any enum: one for each variant,
  and no `_`.

An enum with data that declares its method `Error` by hand is an error too, and its variants can
be in the same patterns, and have a `?`. Its type is not `error`, and it has no messages.

### Translation

```go
enum Level { Debug, Info }
```
```go
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
)

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "Debug"
	case LevelInfo:
		return "Info"
	}
	return "Level(" + strconv.Itoa(int(l)) + ")"
}
```

```go
@[flag, json]
enum Perm { Read, Write @[json: "write"] }
```
```go
type Perm int

const (
	PermRead Perm = 1 << iota
	PermWrite
)

func (p Perm) String() string {
	var names []string
	if p&PermRead != 0 {
		names = append(names, "Read")
	}
	if p&PermWrite != 0 {
		names = append(names, "Write")
	}
	if rest := p &^ (PermRead | PermWrite); rest != 0 || p == 0 {
		names = append(names, "Perm("+strconv.Itoa(int(rest))+")")
	}
	return strings.Join(names, "|")
}

func (p Perm) Has(flags Perm) bool { return p&flags == flags }

func (p Perm) MarshalText() ([]byte, error) { ... }

func (p *Perm) UnmarshalText(text []byte) error {
	var flags Perm
	if len(text) > 0 {
		for _, name := range strings.Split(string(text), "|") {
			switch name {
			case "Read":
				flags |= PermRead
			case "write":
				flags |= PermWrite
			default:
				return fmt.Errorf("unknown Perm %q", name)
			}
		}
	}
	*p = flags
	return nil
}
```

```go
enum Shape { Circle(r float64); Empty }

func (s Shape) Area() float64 { ... }
```
```go
type Shape interface {
	isShape()
	Area() float64
}

type (
	ShapeCircle struct{ R float64 }
	ShapeEmpty  struct{}
)

func (ShapeCircle) isShape() {}
func (ShapeEmpty) isShape()  {}

func shapeArea(s Shape) float64 { ... }

func (s ShapeCircle) Area() float64 { return shapeArea(s) }
func (s ShapeEmpty) Area() float64  { return shapeArea(s) }
```

```go
enum StoreError error {
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Query(sql string, err error)  = $"{sql:q}: {err:w}"
	Closed                        = "the store is closed"
}
```
```go
type StoreError interface {
	isStoreError()
	error
}

type (
	StoreErrorNotFound struct {
		Kind string
		Id   int
	}
	StoreErrorQuery struct {
		Sql string
		Err error
	}
	StoreErrorClosed struct{}
)

func (StoreErrorNotFound) isStoreError() {}
func (StoreErrorQuery) isStoreError()    {}
func (StoreErrorClosed) isStoreError()   {}

func (e StoreErrorNotFound) Error() string { return fmt.Sprintf("%v %v does not exist", e.Kind, e.Id) }

func (e StoreErrorQuery) Error() string { return fmt.Sprintf("%q: %v", e.Sql, e.Err) }

func (e StoreErrorQuery) Unwrap() error { return e.Err }

func (StoreErrorClosed) Error() string { return "the store is closed" }
```

That is what `.go` files of the same package, and packages in Go, see and can use:
the constants `LevelDebug`..., the types `ShapeCircle`... in composite literals,
type assertions and type switches, and the data as fields that begin with an upper
case letter. `shapeArea` and `isShape` are only for the translation.

- `Level.Warn` is `LevelWarn`. `Shape.Circle(2)` is `ShapeCircle{R: 2}`, or
  `Shape(ShapeCircle{R: 2})` where the type of the place does not make it a
  `Shape`, as in `s := Shape.Circle(2)`.
- The enum, its methods and the variants need the types of the package, so goty
  type-checks the packages that declare an enum and those that use it.

In a `.gty` file, none of these names exist. `LevelDebug` is an error there, unless the
package declares something else with that name:

```go
enum Level { Debug, Info }

type LevelDebug struct{ since time.Time } // has nothing to do with Level.Debug
```

- If something else in the package has one of these names, in any file, the translation
  adds a `_` to its own: here, the constant is `LevelDebug_`, also for `.go` files. The
  tests and the files for other platforms count too, so that the name is the same in all
  of them. What the package declares never has another name because of goty.
- The same goes for the fields: in `Pair(a int, A int)` they are `A_` and `A`. And for
  `isShape`, if a type of the package has a method or a field with that name.
- The files that count are those of the directory, also for `goty run main.gty`.
- A local variable, a parameter or a type of a function can have any of these names too. There,
  the translation writes the value, `Level(0)`, or [another name for the type](#translation).
- A value whose type is `ShapeCircle`, which only a function in a `.go` file can give, has in
  goty what it has in Go: its fields and its methods.
- A file that imports with a `.` a package that declares `Level` cannot declare
  `LevelDebug`: go does not let the package have both.
- The editor does not rename something to a name that a variant has in Go at that moment, such as
  `LevelInfo`. Written by hand, it can have it. And some messages of `go vet`, such as those
  about copies of a mutex, name the types of the translation.

### Errors

Besides those of Go for what is in the declaration:

| Error | When |
|---|---|
| `enums can only be declared outside functions` | |
| `an enum must have variants` | |
| `the data of a variant must have names`, `a variant without data cannot have ()` | |
| `a variant with data cannot have a value`, `a variant of an enum with data cannot have a value` | |
| `a variant with data has a message only in an enum of errors: enum E error {` | `enum E { A(n int) = $"{n}" }` |
| `variant V needs its message, as others of E, an enum of errors: V(x, y) = $"{x} {y}"` | |
| `cannot use n (variable of type int) as string value in the message of E.V` | |
| `E cannot have a method Error: the messages of its variants give it to them` | Or `Unwrap`. |
| `the type of an enum of errors must be the predeclared error, but the package declares another error` | |
| `the name of a variant must begin with an upper case letter: ...`, `the name of the data of a variant must begin with a letter that has upper case: ...` | |
| `variant V must have a value, as others of E do` | Only some variants have a value. |
| `variants V and W have the same value, ...` | |
| `the type of an enum must be an integer type, not T` | |
| `an enum with data cannot have a type` | Also if a variant gets data after `goty fmt` wrote the type `int`: the type goes away then. |
| `an enum without data cannot have type parameters` | |
| `a method of E, an enum with data, cannot have a pointer as receiver`, `... must be in a .gty file`, `a method M of E cannot be in a test file: ...` | |
| `enum E has no variant V` | |
| `undefined: EV (in goty, it is E.V)` | The name that a variant has in Go. |
| `T does not implement E (it is not one of its variants)`, `... (its type arguments are others)` | For an enum with data. |
| `E.V needs its data: E.V(x, y)`, `E.V has no data: write it without ()`, `wrong number of data for E.V: ...` | |
| `E.V is not a type` | |
| `cannot infer T: write the type of the enum, as in E[int].V` | |
| `cannot name the type of this variant, T: ...; declare a type alias for it, or rename what hides it` | The translation needs a type with names that the file cannot write. |
| `unknown attribute x: an enum can have flag, json, sql, implements`, `unknown attribute x: a variant can have json, sql` | |
| `an enum with data cannot have the attribute flag: in Go, it is an interface` | Or `json` or `sql`, and one for its variants. |
| `an enum with the attribute flag cannot have the attribute sql: in a database, its values are better as numbers, which need no attribute` | |
| `the attribute flag has no value`, `the attribute json of an enum has no value: its variants can have one` | In `@[flag: 1]`. |
| `the value of a variant must come before its attributes` | |
| `the attribute json of a variant needs another one before the enum: @[json]` | Or `sql`. |
| `the attribute json of a variant needs its name: @[json: "v"]`, `the name of a variant in JSON must be a literal of a string, not x` | For `sql`, it says `in the database`, also in the next ones. |
| `variants V and W have the same name in JSON, "v"` | In a database, also if one of the names is that of the attribute `json`. |
| `the name of a variant in JSON must be valid UTF-8: ...`, `the name of a flag in JSON cannot have \|, which is between the names of several: ...`, `the name of a flag in JSON cannot be empty, unless its value is zero` | |
| `method E.Has already declared: the attribute flag of the enum gives it one` | Or those of `json` and `sql`. |
| `the value of V has a bit that no flag is, ...`, `the value of V, a flag, cannot be negative` | |
| `the flag V does not fit in T: it is the bit n` | |
| `the declaration of an enum needs the predeclared int, but the package declares another int` | Or another name that its methods use, such as `string`, `append` or `error`. |
| `the declaration of an enum of errors needs the predeclared string, so a type parameter cannot have that name` | Or `bool` or `nil`, if a message has several values with the format `w`. |

### Coverage

The declaration of an enum has no statements. Its methods are measured as any
function. So is each message of an enum of errors, which is the only statement of the method
`Error` of its variant: `goty tool cover -func` has it with that name.

### Debugger and editor

In the debugger, the value of an enum is the one of its translation:
`main.ShapeCircle {R: 2}`. In the message of an error, the data are the fields of the receiver,
`e.Kind`, and a breakpoint in one with `{err:w}` stops in `Unwrap` too.

In the editor, a variant is one thing in all the files: its declaration, the
patterns, `Level.Warn` in `.gty` files and `LevelWarn` in `.go` files. So
references finds them all, and a new name for a variant, for the data of one or
for the enum changes each place in its way. Hover shows the declaration in goty.
After `Level.`, completion offers the variants, after `@[` the attributes that can
be there, and in the message of an error the data of its variant. The names in Go
are only among the completions of `.go` files, and the symbols of the workspace are
`Level.Warn` and `Shape.Circle`. The definition of a method that only the
translation has, such as `Has`, is the enum, and it cannot have another name.

## Interfaces that a type has to implement

```go
// A cache is a Store in memory.
@[implements: Store[K, V], fmt.Stringer]
type cache[K comparable, V any] struct{ values map[K]V }

// A handler can fail.
@[implements: http.Handler]
type handler func(w http.ResponseWriter, r *http.Request) error

// A recorder knows the status of a response.
@[implements: http.ResponseWriter, http.Flusher]
type recorder struct {
	http.ResponseWriter
	status int
}
```

The attribute `implements` says which interfaces a type has to implement, and it is an error if it
does not: here, `*recorder does not implement http.Flusher (missing method Flush)`, because the
`Flush` of the value inside is not a method of `http.ResponseWriter`. In Go nothing says it, and
who looks for that method when the program runs does not find it.

### Syntax

```ebnf
TypeDecl  = /* those of Go */ | Attributes "type" TypeSpec .
TypeSpec  = /* those of Go */ .
TypeGroup = "type" "(" { [ Attributes ] TypeSpec ";" } ")" .
Attribute = identifier [ ":" ( Expression | Type { "," Type } ) ] .
```

- The attributes are before the type, after its comment, in a line of their own or in that of the
  type. In a group, they are before each type, inside the parentheses. They are for types declared
  outside functions, and for [enums](#enums), of any kind.
- `implements` is the only attribute of a type that is not an enum. Its value is a list of types,
  that ends at the `]`: so in an enum with other attributes it is the last one,
  `@[json, implements: fmt.Stringer]`.
- `goty fmt` writes the list in one line, unless there are comments in it, and in its own line
  before the type.

### Type and value

- Each type of the list is an interface: one with a name, of any package, an instance of a generic
  one, `error`, or one written there, `interface{ Len() int }`. It cannot be a constraint, such as
  `comparable`, nor be there twice.
- The type implements the interface, or a pointer to it does. It does not matter which one: a type
  whose methods have pointers as receivers is what most of them are.
- A type that is an interface has to have the methods of those of the list, and so does an [enum
  with data](#enums-with-data), whose variants have all of its methods.
- If the type is generic, the interfaces can use its type parameters, and it has to implement them
  for all the type arguments that it can have.
- Methods of an embedded field count, as do those that goty gives to an enum: `String`, and those
  of its attributes.
- It only checks. The type is the same without it, and can implement others.

### Translation

A variable without a name for each interface, after the declaration of the type, or after the
group where it is. For `cache`, `handler` and `recorder`, with one more method for the last one:

```go
type cache[K comparable, V any] struct{ values map[K]V }

func _[K comparable, V any]() {
	var (
		_ Store[K, V]  = (*cache[K, V])(nil)
		_ fmt.Stringer = (*cache[K, V])(nil)
	)
}

type handler func(w http.ResponseWriter, r *http.Request) error

var _ http.Handler = handler(nil)

type recorder struct {
	http.ResponseWriter
	status int
}

var (
	_ http.ResponseWriter = (*recorder)(nil)
	_ http.Flusher        = (*recorder)(nil)
)
```

- The value is `T(nil)` if `T` can be `nil` and implements the interface, as a function, a map, a
  slice or an interface can. Otherwise it is `(*T)(nil)`, since a pointer to a type has its methods
  too.
- Only a generic function can use type parameters, so the variables of a generic type are in one
  without a name, that nothing calls.
- [`goty export`](#goty-export) writes the same, with the comments of the list next to each
  variable: those between the commas around an interface, and those that end its line.

### Errors

| Error | When |
|---|---|
| `*T does not implement I (missing method M)` | And the other reasons that Go gives, at the interface in the list. It is about `T` if it is an interface, an enum with data among them. |
| `T cannot implement X: it is not an interface` | Or `it is a type parameter, not an interface`. |
| `the interface I is there twice` | |
| `cannot use type I outside a type constraint: interface is (or embeds) comparable` | Or `interface contains type constraints`, for the list and for the type itself: `T cannot have the attribute implements, because it is a constraint`. |
| `the attribute implements needs interfaces: @[implements: io.Reader]` | In `@[implements]`. |
| `the attribute implements is for the declaration of a type, and T is an alias` | |
| `T cannot have the attribute implements, because its type parameter T hides it` | In `type T[T any] ...`: nothing can name the type there. |
| `_ cannot have the attribute implements, because nothing can name it` | In `type _ ...`. |
| `unknown attribute x: a type can have implements` | |
| `undefined: json: the attribute implements must be the last one, because all that is after it are interfaces` | Or `flag`. With `json: "x"` after it, `the attribute implements must be the last one, because its types end at the ]`. |
| `the attributes of a type in a group must come before it, inside the parentheses` | Before `type (`. |
| `all the attributes of a type must be in one list: @[a, b]` | |
| `attributes must come before a type or an enum outside functions, or after a field or a variant, on its line` | Before a type in a function, or after a type or the word `type`. |

### Coverage, debugger and editor

It has no statements, and nothing of it is in the program.

In the editor, the interfaces of the list are as in any other place: hover, definition, references
and rename. A new name for a method of one of them is also for the method of the type, as with a
variable of the interface in Go. After `@[implements: ` and after each comma, completion offers
interfaces and packages, also if the type is not there yet, and after `@[`, the name of the
attribute. If a file does not import a package yet, its other types are among them, since gopls does
not say which ones are interfaces.

## `match`

```go
name := match level {
	Level.Debug, Level.Info => "ok",
	Level.Warn              => "careful",
	Level.Error             => "bad",
}

kind := match code {
	200, 201      => "success",
	404           => "not found",
	c if c >= 500 => fmt.Sprint("server error ", c),
	_             => "other",
}

area := match shape {
	Shape.Circle(r) => 3.14 * r * r,
	Shape.Rect(w, h) => {
		if w < 0 || h < 0 {
			return 0
		}
		return w * h
	},
	Shape.Empty => 0,
}

match event {
	Event.Click(x, y) if x < 0 || y < 0 => {},
	Event.Click(x, y)                   => draw(x, y),
	Event.Key(k) => {
		if k == "q" {
			return nil
		}
		log.Println(k)
	},
}

text := match reply {
	Reply.Ok(Option.Some(user)) => user.Name,
	Reply.Ok(Option.None)       => "nobody",
	Reply.Failed(404, _)        => "not found",
	Reply.Failed(_, err)        => err.Error(),
}

next := match (state, event) {
	(State.Idle, Event.Start)   => State.Running,
	(State.Running, Event.Stop) => State.Idle,
	(s State, _)                => s,
}

port := match strconv.Atoi(text) {
	(n, nil) if n > 0 => n,
	(_, nil)          => 80,
	(_, err)          => fail(err),
}

text := match args {
	["add", name, ...tags] => $"{name} with {len(tags)} tags",
	["list"], []           => "all",
	[other, ...]           => $"what is {other}?",
}

text := match path {
	"/"                       => "home",
	$"/users/{id int}"        => $"user {id}",
	$"/files/{dir}/{name}.gz" => $"{name} in {dir}",
	_                         => "404",
}

message := match err {
	nil               => "done",
	io.EOF            => "the end",
	(e *fs.PathError) => "cannot open " + e.Path,
	_                 => err.Error(),
}
```

A match expression compares a value with the patterns of its arms, from the first
to the last, and evaluates the arm of the first one that has the value. It can
also look at the [elements of a slice and the fields of a struct](#slices-arrays-and-structs),
take [a text](#texts) apart, compare [several values](#several-values), or [the results of a
call](#the-results-of-a-call), at the same time, look for
[errors in an error](#an-error-as-the-value), and ask which type
[a value of an interface](#a-value-of-an-interface) has.

### Syntax

```ebnf
Operand   = /* those of Go */ | MatchExpr .
MatchExpr = "match" ( Expression | Values ) "{" Arm { Separator Arm } [ Separator ] "}" .
Values    = "(" Expression "," Expression { "," Expression } [ "," ] ")" .
Arm       = Pattern { "," Pattern } [ "if" Expression ] "=>" ( Expression | Block | Statement ) .
Pattern   = "_" | Name | "(" Name Type ")" | Variant [ "(" Data { "," Data } [ "," ] ")" ] | List | Struct | Text | Patterns | Type | Expression .
Patterns  = "(" Data "," Data { "," Data } [ "," ] ")" .
Variant   = TypeName [ TypeArgs ] "." identifier .
List      = "[" [ Element { "," Element } [ "," ] ] "]" .
Element   = Data | "..." [ Name [ Type ] ] .
Struct    = [ "*" ] TypeName [ TypeArgs ] "{" [ Field { "," Field } [ "," ] ] "}" .
Field     = identifier ":" Data .
Text      = "$" ( `"` { text | "{" Name [ Type ] "}" } `"` | "`" { text | "{" Name [ Type ] "}" } "`" ) .
Data      = Pattern | Name Type .
Name      = identifier | "_" .
```

- `match` is a [keyword](#keywords), so the value can begin with anything: `match x {`,
  `match *p {`, `match -n {`, `match <-ch {`. In the header of an `if`, `for` or `switch`, a
  match expression does not need parentheses around it, but they make it easier to read, and
  `goty fmt` keeps them: `if (match *p { 0 => true, _ => false }) { ... }`.
- A composite literal such as `Point{}` or `Pair[int]{}` [needs no
  parentheses](#composite-literals-in-the-header-of-a-statement) in the value, and `goty fmt` keeps those
  that it has. (In the header of an `if` or a `switch`, it removes those of `Pair[int]{}`, as gofmt does.)
- `goty fmt` removes the parentheses of the whole value, `match (*p) {`, and those of a whole
  guard, `_ if (n > 2) =>`, as it does with the condition of an `if`.
- It is an operand, like an if expression. As a statement it can be alone.
- The `Statement` of an arm is one that begins with an expression: `n++`, `total += x`, `last = x`,
  `m[k] ??= v`, `ch <- x`. Any other one needs braces, such as `return`, `n := 1`, or `a, b = b, a`, whose
  comma would end the arm.
- `goty fmt` leaves a match on one line if it is on one line and its arms fit in it,
  with `,` between the arms. Otherwise each arm begins a line and ends in `,`, and the `=>` of
  consecutive lines are aligned, as the values of a composite literal.

### Patterns

| Pattern | It has |
|---|---|
| `_` | any value |
| `x`, a name that begins with a lower case letter and that is neither a constant nor `nil` | any value, which is the variable `x` in the arm |
| `Level.Warn`, `shapes.Shape.Empty` | that variant of the enum that the value is |
| `(x T)` | the same, with the type of the variable. It can have any name here. |
| `Shape.Circle(r)`, `Shape.Rect(1, _)`, `Option.Some(Shape.Circle(r))` | that variant, if each one of its data has its pattern. All of them are there, in order. |
| `Shape.Circle(r float64)`, `Shape.Rect(w, h float64)` | the same, with the types of the variables, as the parameters of a function have them |
| `Shape.Circle`, for a variant with data | that variant, whatever its data are |
| `[]`, `["add", name]`, `[first, ...rest]` | a [slice or an array](#slices-arrays-and-structs) with those elements |
| `Order{Paid: true, Items: [_, ...]}`, `Point{X: x}` | a [struct](#slices-arrays-and-structs) whose fields have those patterns. The others can have any value. |
| `$"/users/{id int}"` | a [text](#texts) with that shape. Each value in braces is a variable that takes a part of it. |
| `404`, `"a"`, `math.MaxInt`, `true` | that constant, as in a `case` |
| `Level.Warn`, if the type of the value is an interface that is not an enum, such as `any` | that variant, which cannot have data |
| `StoreError.Closed`, `StoreError.NotFound(kind, id)`, if the value is an [error](#an-error-as-the-value) and the enum too | an error that has that variant in it |
| `nil` | `nil`, if the value can be it |
| `io.EOF`, `ErrNotFound`, `(errClosed)`, if the value is an [error](#an-error-as-the-value) | an error that has that one in it, as `errors.Is` says |
| `(e *fs.PathError)`, `(_ interface{ Timeout() bool })`, if the value is an error and the type is another one | an error that has one of that type in it, as `errors.As` says, which is the variable `e` |
| `User{Age: 30}`, if the value is of [another interface](#a-value-of-an-interface) | a `User`, and not a `*User`, whose fields have those patterns |
| `*User{Age: 30}`, if the value is of another interface | a `*User` that is not `nil` and points to a `User` whose fields have them |
| `LimitError{Max: max}`, `*fs.PathError{Path: path}`, if the value is an [error](#an-error-as-the-value) | an error whose first one of that type, as `errors.As` finds it, has fields with those patterns |
| `(n int)`, `(s fmt.Stringer)`, if the value is of [another interface](#a-value-of-an-interface) and the type is another one | a value of that type, as in a type switch, which is the variable `n` |
| `int`, `*User`, `[]string`, `fmt.Stringer`, `*fs.PathError`: a type alone | the same as `(_ int)`, without a name for the value |

- A variant always goes after its enum, as in any other place, also in the data of another:
  `Warn` alone is an error, also if a constant has that name, which needs parentheses to be
  there: `(Warn)`. The variants of an enum that another package does not export have no name
  here, so they need an arm with `_`.
- The name of the enum means what it means in any other place. Where a variable has it, as
  `level` in `func name(level level) string`, that of the variants has no way to be there, so
  one of the two needs another name. The same goes for the name of a package.
- The data of a variant are patterns like any other, so a name in them follows the same
  rules: `Event.Key(quit)` compares with `quit` if it is a constant, and has a variable if
  there is nothing with that name or it is not a constant.
- The variables are there after the pattern, and not in it. The second `e` of
  `(e *fs.PathError, (e))` is the one that is outside, for which `errors.Is` looks.
- A type alone has no parentheses, also in the data of a variant, in an element and in a field:
  `Option.Some(int)`, `[string, *User]`. A name that begins with a lower case letter is that of a type
  only if it is one of the language, such as `int` or `error`, and nothing else has that name in
  scope. Another one, `user`, is a variable: the pattern for the type with that name is `(_ user)`.
  After [`is`](#is), where a name alone cannot be a variable, `user` is the type.
- An arm with several patterns has the values of all of them. If they have variables, all of them have the
  same ones, with the same types: `Shape.Circle(r), Shape.Square(r) => 2 * r`. Those are the data of the first
  pattern that has the value, from left to right, also if the guard is then false: the guard is one, for the
  arm, and it is evaluated once. In each pattern the variables can be in another place, as in
  `Expr.Add(Expr.Num(0), a), Expr.Add(a, Expr.Num(0)) => a`.
- The types of the variables are optional. They are there for who reads the code, and
  they change nothing: the type must be the one that the variable has without it, and
  not another one to which the value could be assigned. (For a value of an interface,
  another type asks whether the value has it: see [errors](#an-error-as-the-value) and
  [other interfaces](#a-value-of-an-interface).) A type is for the variables
  just before it that have none, as in parameters: in `Shape.Rect(w, h float64)` it is that
  of both, and in `Figure.Line(1, w, h float64)`, that of `w` and `h`. `goty fmt`
  [writes them](#types-that-goty-fmt-writes).
- `(a * b)` and `Option.Some(a * b)`, when they are the only pattern of the arm, have a
  variable `a` whose type is a pointer, `*b`. To compare with the product of two
  constants, write it without parentheses, `a * b`, or with others, `Option.Some((a * b))`.
  In the brackets of a pattern for a slice too: `[a * b, _]` has a variable, and `[(a * b), _]`
  has none.
  `_ *T` is always `_` with its type, since `_` cannot be in a product. Where it is a product and `b` is a
  type, the error says how to write the variable: in an arm with several patterns, without its type,
  `Result.Left(p), Result.Right(p)`.
- A variant in a pattern cannot be in parentheses, unless it is one of an enum without data
  in a `match`, which is as any other constant. Nor can a pattern with the type of a variable
  in the data of another.
- After an `if`, the guard is a condition on the values of the pattern: if it is
  false, the next arms have their chance.
- The variables of a pattern must be used, as any variable of Go.
- A pattern is an error if one before it without a guard, or in the same arm, has all its values: the same
  constant or variant again, `Option.Some(Shape.Circle)` after `Option.Some(_)`, or anything
  after an arm that has all the values. That several patterns together have them is not an
  error, because an enum can have [other values](#enums-without-data) when the program runs.

A match must have an arm for every value: for each variant if it is an enum, for
`true` and `false` if it is a boolean, and one for any other value (`_` or a
variable) in the rest. The same goes for the data of each variant: after
`Option.Some(Shape.Circle(_))`, what is missing is each one of the other variants in `Option.Some`, and
after `Event.Key("a")`, `Event.Key(_)`. An arm with a guard does not count. So a new variant is an
error in each match that does not expect it, also where it is the data of another
enum.

goty looks at the combinations of the data of the variants, of the elements and the fields. If they are too many (it
gives up after 100,000 steps, which no match that somebody writes by hand takes), the
match needs an arm with `_`.

If the value is not one of the variants, as `Level(7)` or a `nil` `Shape` can be,
the match panics:

```
panic: goty: match does not cover Level(7)
panic: goty: match does not cover Shape(<nil>)
```

So it does if what is not a variant is in the data of one, and the patterns look at it.
Then the message has the whole value: `Option[Shape](p.OptionSome[p.Shape]{Value:p.Shape(nil)})`.

### Type and value

- The value is evaluated once, before the patterns. Then, only the guards that are
  reached and the arm of the value are.
- Used as a value, each arm has one expression, or a [block](#blocks-with-a-value)
  that returns its value. The type follows the rules of the
  [if expression](#type-and-value), with arms in the place of branches, and with the
  values of all the `return` statements of a block as the values of its arm. An arm
  can be a call of `panic`, which has no value, or a [variant of an enum of errors with a
  `?`](#type-and-value-1), which returns it from the function around the match. One of the arms has to have a value,
  unless the match is a branch of another expression.
- As a statement, an arm is an expression that can be a statement, such as a call; a statement
  without braces, such as `n++` or `total += x`; or a block in braces, which can have any statement.
  `return`, `continue` and
  labels work as in a `switch`; a `break` without a label is for the statement around
  the match if it is a loop, and not for the match, which cannot have a label for one.

### Blocks with a value

In a match used as a value, the block of an arm is like the body of a function that
has one result:

- `return v` gives the arm its value. It does not leave the function around the
  match: `E.A => e` and `E.A => { return e }` are the same.
- It must end in a `return` statement, or in another one after which nothing runs,
  such as a call of `panic`, a variant with a `?` or an `if` whose branches both end so. The rule is that of
  Go for functions with results.
- A `break`, `continue` or `goto` in the block cannot leave it, and its labels are its
  own.
- A deferred call runs at the end of the block, and `recover` is as in a function of
  its own.

Only `?` leaves the block: it returns the error from the function around, as in any
other arm, after the deferred calls of the block.

In a match that is a statement, a block has no value, and `return` is for the
function around. In a lambda, `x => match x { E.A => { return 1 }, _ => 2 }` uses the
match as its value if the lambda has a result.

### Several values

```go
light := match (color, blinking) {
	(Color.Red, _)         => "stop",
	(Color.Yellow, true)   => "careful",
	(Color.Green, false)   => "go",
	(c Color, b bool) if b => $"broken {c}",
	(c Color, _)           => $"unknown {c}",
}
```

- After `match`, two or more values in parentheses, separated by commas, are compared at the
  same time. A comma tells them from a value in parentheses: `match (x) {` has one.
- The pattern of an arm for them is as many patterns in parentheses, one for each value, in
  order: any of the patterns of a match, with the types of their variables as the data of a
  variant have them, so that `(w, h float64)` is for both. `_` alone is for any values. A
  name alone is an error: there is no value with all of them.
- The values are evaluated once, before the patterns, in the [order](#order) of Go: as in
  `a, b := x, f()`, a variable can be read after a call that changes it.
- goty looks at the combinations of the values to know whether the match is exhaustive, as it
  does with the data of a variant: after `(Color.Red, _)` and `(Color.Yellow, true)`, what is
  missing is `(Color.Yellow, false)` and `(Color.Green, _)`. A combination that no arm has when
  the program runs panics with all the values: `goty: match does not cover (Color(7), true)`.
- [`is`](#is) has one value, so it cannot have them.

### The results of a call

```go
func load(store Store, id string) (int, string) {
	match store.Find(id) {
		(Item{Hidden: true}, nil)     => { return 404, "not here" },
		(item, nil)                   => { return 200, item.Name },
		(_, StoreError.NotFound(key)) => { return 404, $"no {key}" },
		(_, err)                      => { return 500, err.Error() },
	}
}

line := match strings.Cut(text, "=") {
	("", _, _)          => Line.Blank,
	(name, value, true) => Line.Set(name, value),
	(name, _, false)    => Line.Flag(name),
}
```

- If the value is a call with several results, they are several values: the pattern of an arm is
  one for each result, in parentheses, or `_`, and the rest is [as above](#several-values). The call is
  evaluated once.
- It can be a call of a function, of a method or of a function that is a value, and what gives several
  values as one does: a call with a [`?`](#-return-the-error), whose patterns are for the results before the
  error, `match load(id)? $"loading {id}" { (name, tags) => ... }`; and [`go (...)`](#go--several-calls-at-the-same-time),
  with the results of all its calls, with a `?` or without it.
- So can a [`go for`](#go-for-all-the-elements-of-a-list-at-the-same-time) with values and an error:
  `match go for _, url := range urls { fetch(url) } { (pages, nil) => ... }`.
- A call with one result, also if it is of a `?` that takes the error away, has one value: `match strconv.Atoi(text)? { 0 => ... }`.
- The second value of `m[k]`, `<-ch` and `v.(T)` is not one of a call: they are one value. Declare both before,
  `v, ok := m[k]`, and use `match (v, ok) {`.
- In the parentheses of several values, each one is still one: `match (f(), x) {` is an error if `f` has two results.

### Slices, arrays and structs

```go
func route(method, path string) string {
	return match (method, strings.Split(strings.Trim(path, "/"), "/")) {
		("GET", [""])                      => "home",
		("GET", ["orders", id])            => $"order {id}",
		("GET", ["files", dir, ..., file]) => $"{file} of {dir}",
		(_, ["orders", ...])               => "405",
		_                                  => "404",
	}
}

func describe(o Order) string {
	return match o {
		Order{Items: []} => "empty",
		Order{Status: Status.Shipped(_, tracking), Items: [only]} => $"{only} on its way: {tracking}",
		Order{Customer: Customer{VIP: true, Name: name}, Items: [first, ...rest]} if len(rest) > 1 =>
			$"{name}: {first} and {len(rest)} more",
		Order{ID: id} => $"order {id}",
	}
}
```

- `[a, b]` is a slice of that length, whose elements have those patterns, in order. `[]` is a
  slice without elements, also a `nil` one: to tell them apart, use `nil`, which is a pattern
  for a slice too.
- `...` is any number of elements, also none. It can be once, in any place: `["files", ...]`,
  `[..., last]`, `[first, ..., last]`. With a name, `...rest`, it is a variable with them, a
  slice of the same array, as `s[i:j]`: to change an element of `rest` changes the one of `s`,
  and `append(rest, x)` can too.
- The elements of a slice can change while an arm runs: a variable has the value that the
  element had when its arm began.
- An array has the same patterns, and one of another length is an error. The `...` of an array
  has no name: for a slice with those elements, use the array as one, `match a[:] {`.
- `Order{ID: id}` has the type of the value, whose type arguments can be missing, and some of
  its fields, each one once and in any order. `Order{}` takes any `Order`. There is no way to
  write one without the names of the fields, as `Order{id, _}`, nor for a struct whose type has
  no name.
- A field can be one of a struct that is embedded in it, as in a selector: `Order{Note: "x"}`
  for the `Note` of its `Meta`. If a pointer to a struct is what is embedded, it can be `nil`,
  so its fields cannot be there.
- With a [field that can be absent](#fields-that-can-be-absent), the pattern takes only the structs that
  have it: `Patch{Email: nil}` is one whose email is there and is nil. So the match needs an arm for
  those without it too.
- A pointer to a struct has the patterns of the struct, without a `*`: `User{Age: 30}` for a
  `*User` is one that is not `nil` and points to a `User` with that age, and `User{}`, any that is
  not `nil`. So does a field: `User{Boss: User{Name: name}}`. A match on a pointer needs an arm for
  `nil` too. A pointer to an array, to a slice or to another pointer has none, so `*p` is the value.
- To know whether a match is exhaustive, goty looks at the lengths and at what each element and
  each field can be. `[]`, `[x]` and `[x, y, ...]` are together all the slices, and after
  `Order{Items: []}` and `Order{Paid: true}`, `Order{Paid: false, Items: [_, ...]}` is
  missing. So a match that has them all needs no arm with `_`.
- The length is tested before the elements are read, so an index out of range is not possible,
  unless a guard changes the elements that the next arms ask for: after
  `[[a, ...], ...] if clear(list)`, the inner slice can be another one.
- In the data of a variant, in the patterns for several values and in those of other elements and
  fields, the patterns are the same: `Tree.Node([left, right])`.
- For a value of an interface, the pattern of a struct [asks for its type](#a-value-of-an-interface)
  too, and with a `*`, `*User{Age: 30}`, for a pointer to it. That of a slice does not say which one it is. Ask for it first, with a variable
  and a match on it: `(list []any) => match list { ... }`.
- `(x T)` in brackets is not needed, as in the data of a variant: `[first, ...rest []string]`.
  A type is for the variables just before it that have none, but not for those that are before
  a `...`.

### Texts

```go
enum Line {
	Request(at time.Time, method, path string, status int)
	Log(at time.Time, level Level, service, text string)
	Other(text string)
	Comment
}

func parse(line string) Line {
	return match strings.TrimSpace(line) {
		"", $"#{_}" => Line.Comment,
		$"{at time.Time} {method} {path} {status int}" if status >= 100 =>
			Line.Request(at, method, path, status),
		$"{at time.Time} [{level Level}] {service}: {text}" => Line.Log(at, level, service, text),
		other => Line.Other(other),
	}
}
```

A [string with values inside](#strings-with-values-inside) is a pattern for a text, which it takes
apart: what is out of the braces has to be there, and each value is a variable that takes what
is in its place.

- The value of the match is a string, of any type whose underlying type is `string`. The pattern
  can be wherever one for a string can: in an arm, in the data of a variant, `Event.Key($"ctrl+{key}")`,
  as an element or a field, `["get", $"{id int}"]`, as one of several values, and after [`is`](#is).
  If the value is of an [interface](#a-value-of-an-interface), such as `any`, the pattern asks whether
  it is a `string` too.
- The pattern is for the whole text. `{name}` is a variable of type `string`, and `{id int}` one of
  another type. `{_}` and `{_ int}` take the text without a name for it. The name is always that
  of a new variable, also if there is a constant with it.
- Each variable takes the text up to the first place where what comes after it in the pattern is.
  The last one takes all the rest, less what there is after it, which is at the end of the text.
  No other place is tried: `$"{path} {status int}"` does not have the text `/a b 200`, since `path`
  is `/a`, and `b 200` is not an integer.
- A variable can take an empty text: `$"/users/{id}"` has `/users/`. For something else there is a
  guard, `if id != ""`.
- If a part cannot be read as the type of its variable, the text does not have the pattern, and the
  next arm has its chance. It is not an error.
- The type of a variable is one that a text can be read as:

  | Type | How it is read |
  |---|---|
  | one whose pointer has the method `UnmarshalText([]byte) error`, such as `time.Time`, `netip.Addr` or an enum with `@[json]` | with that method |
  | `time.Duration` | `time.ParseDuration`: `1m30s` |
  | the integers | `strconv.Atoi`, `ParseInt` and `ParseUint`, in base 10, if they fit in the type |
  | `float64` and `float32` | `strconv.ParseFloat` |
  | the booleans | `strconv.ParseBool`: `true`, `false`, `1`, `0`, `T`... |
  | the strings | they are the text |

  A type whose underlying type is one of those is read in the same way. The method cannot be the one
  of a pointer or of an interface that the type has embedded: in a new value it is nil.
- The parts are found before any of them is read, and they are read from left to right, up to the
  first one that cannot be. So `UnmarshalText` can be called for a text that does not have the
  pattern in the end: it should only change its value.
- Between two values there must be some text, or nothing would say where the first one ends. A
  value has no format, `{x:d}`. `{{` and `}}` are braces, as in any other string with values, and the
  pattern can be between back quotes or [`"""`](#texts-of-several-lines-), also in several lines.
- `$"{x}"` has any text, as `x` does, so no arm can be after it; and `$"abc"`, without values, is the
  constant `"abc"`.
- A match on a text needs an arm for any other, `_` or a variable. A pattern is an error if one
  before it without a guard has all its texts, as far as goty can tell: `$"/users/{_}/posts"` after
  `$"/users/{_}"`, `"12"` after `$"{_ int}"`, or the same one again with other names.

### An error as the value

```go
match err {
	nil, io.EOF                           => {},
	fs.ErrNotExist, (errMissing)          => create(name),
	*fs.PathError{Op: "open", Path: path} => log.Println("cannot open", path),
	(e *fs.PathError)                     => log.Println(e.Op, e.Path),
	interface{ Timeout() bool }           => retry(),
	_                                     => log.Fatal(err),
}
```

If the type of the value is an interface with the method `Error() string`, such as `error`,
the patterns look for errors in it, as `errors.Is` and `errors.As` do: in the error, and in
those that it has, which its methods `Unwrap() error` or `Unwrap() []error` return.

- A variable or a constant, as `io.EOF` or `(errMissing)`, is looked for with `errors.Is`. It
  must be assignable to `error`. A name alone that begins with a lower case letter is still a
  variable of the pattern, which has any value: for a variable of the package, such as
  `errMissing`, the parentheses say that it is not a new one.
- `(e T)`, with a type that is not that of the value, is looked for with `errors.As`, and `e`
  is the error of type `T` that it finds. `T` must be an interface, or implement `error`; a
  type parameter must implement `error`, since it could be another type than an interface.
  With the type of the value, `(e error)`, it is a variable for any value, as `e`. Without a
  name for the error, `T` can be alone: `*fs.PathError`.
- A variant of an [enum whose values are errors](#enums-of-errors) is looked for too, of any
  enum: `StoreError.NotFound(kind, id)` has the data of the first error with that variant that
  `errors.As` finds, and the others are not looked at. So `StoreError.NotFound("user", _)` does
  not have an error with `StoreError.NotFound("order", 1)` that has one of a user in it. One
  without data is looked for with `errors.Is`.
- A struct with its fields is looked for with `errors.As` too, if it implements `error`:
  `LimitError{Max: max}` has the fields of the first `LimitError` that it finds. If the pointer is
  what implements it, the pattern is that of the pointer: `*fs.PathError{Op: "open", Path: path}`. Only
  that first error is looked at, as with a variable: `(e *fs.PathError) if e.Op == "open"`.
- An error does not say what type arguments the enum of a variant has, so they are necessary:
  `Failed[int].Bad(v)`.
- `nil` is still compared with `==`.
- An error can always be another one, so a match on an error needs an arm for any other value:
  `_`, or a variable.
- A pattern is an error if one before it without a guard is the same variable or constant, or
  `errors.As` looks for the same type in it, or it has the same variant with the same data.
- The arms are tried in order, but the calls of `errors.Is` and `errors.As` that try them
  are not always in that order, nor one for each pattern: with variants or several values,
  a call for an arm can be made before the arms before it are tried, or once for several
  arms. Each call can call the methods `Is`, `As` and `Unwrap` of the errors, so these
  should only say whether one error is another, and not change anything.
- The value is read once, in a variable, unless it is a variable of the function that only
  the function can change: no pointer to it and no function literal uses it.
- In the data of a variant, and in a match on several values, the patterns of an error are
  the same, without the parentheses of a variable with its type: `Result.Failed(e *fs.PathError)`,
  `(e *fs.PathError, _)`. As in the parameters of a function, `(x, y *fs.PathError)` gives
  the type to both variables, but `errors.As` only looks for it in the value of `y`, so `x`
  needs a type of its own: `(x error, y *fs.PathError)`.

### A value of an interface

```go
text := match v {
	nil                            => "nothing",
	(n int) if n < 0               => "a negative number",
	(n int)                        => $"the number {n}",
	(s string)                     => $"the text {s}",
	[]any, map[string]any          => "a collection",
	(s fmt.Stringer)               => s.String(),
	_                              => fmt.Sprintf("a %T", v),
}
```

If the type of the value is an interface that is neither an enum nor an error, such as `any`
or `fmt.Stringer`, `(x T)` with a type that is not that of the value asks whether the value has
type `T`, as a type switch does, and `x` is the value with that type. `T` alone asks the same.

- `T` is any type that the value can have: a type that implements the interface, or another
  interface. If it cannot have it, as `int` for a `fmt.Stringer`, that is an error. A type
  parameter is asked for as any other type.
- With the type of the value, `(x any)` for an `any`, it is a variable for any value, as `x`.
- A pattern that says its type asks for it, and then looks at what the value has:
  `User{Age: 30, Name: name}` is a `User` with that age, `Shape.Circle(r)` that variant, and
  `$"/users/{id int}"` a `string` with that text:

  ```go
  func title(v any) string {
  	return match v {
  		User{Age: 30, Name: name} => name,
  		Shape.Circle(r)           => $"a circle of {r}",
  		$"/users/{id int}"        => $"user {id}",
  		_                         => "something else",
  	}
  }
  ```

  The value has to have that very type, as in Go: a `*User` in an `any` is not a `User{...}`. The type
  arguments are necessary: `Option[int].Some(n)`, `Page[User]{Next: ""}`.
- With a `*` before the struct, the pattern asks for a pointer, and looks at what it points to:

  ```go
  func name(v any) string {
  	return match v {
  		*User{Boss: User{Name: boss}} => "somebody of " + boss,
  		*User{Name: name}             => name,
  		User{Name: name}              => name + ", a copy",
  		*User                         => "a nil *User",
  		_                             => "",
  	}
  }
  ```

  A pointer that is `nil` has no fields, so `*User{}` is any `*User` but that one, and `*User`, the type
  alone, has it too. The `*` is only for a value of an interface, where the type of the pattern is the one
  that the value has: for a `*User`, such as the field `Boss`, the pattern is [`User{Name: name}`](#slices-arrays-and-structs).
- A constant and `nil` are compared with `==`, as in a `case` of a `switch` on the value: `1`
  is the `int` 1, and not an `int64` 1. So is a variant of an enum without data.
- A value of an interface can always have another type, so a match on one needs an arm for
  any other value: `_`, or a variable.
- A pattern is an error if one before it without a guard asks for the same type, or for the
  type of a constant: `1` after `int`, `Level.Info` after `Level`, `User{Age: 30}` after `User`. An interface before
  a type that has its methods, as `(s fmt.Stringer)` before `(c celsius)`, is not one, as in a
  type switch, but no value gets to the second.
- In the data of a variant, and in a match on several values, the patterns are the same,
  without the parentheses: `Option.Some(n int)`, `(n int, _)`. As with errors, `(x, y int)`
  gives the type to both variables, but only the value of `y` is asked whether it has it, so
  `x` needs a type of its own: `(x any, y int)`.
- [`is`](#is) asks it too: `v is (n int) && n > 0`, or `v is int`, without a name for the value.

### Translation

```go
size := match s {
	Shape.Circle(r) if r > 10 => "big",
	Shape.Circle(_)           => "small",
	Shape.Empty               => "empty",
}
```
```go
var size string
switch tmp1 := s.(type) {
case ShapeCircle:
	if r := tmp1.R; r > 10 {
		size = "big"
	} else {
		size = "small"
	}
case ShapeEmpty:
	size = "empty"
default:
	panic(fmt.Sprintf("goty: match does not cover Shape(%T)", s))
}
```

- If what a pattern has is all that uses a package, and its code can do without it, as that
  of `shapes.Level.Info, _ => 1`, the import is there for what the package does when it starts:
  `import _ "example.com/shapes"`.
- A match on an enum without data, or on another value, is a `switch` on the value;
  with guards, a `switch` without a value that has a condition in each `case`. On an
  enum with data, it is a type switch.
- A pattern with others in its data is a `switch` in a `case` of another one:

```go
area := match option {
	Option.Some(Shape.Circle(r))  => 3 * r * r,
	Option.Some(Shape.Rect(w, h)) => w * h,
	Option.Some(Shape.Empty)      => 0,
	Option.None                   => -1,
}
```
```go
var area float64
switch tmp1 := option.(type) {
case OptionSome[Shape]:
	switch tmp2 := tmp1.Value.(type) {
	case ShapeCircle:
		r := tmp2.R
		area = 3 * r * r
	case ShapeRect:
		w, h := tmp2.W, tmp2.H
		area = w * h
	case ShapeEmpty:
		area = 0
	default:
		panic(fmt.Sprintf("goty: match does not cover Option[Shape](%#v)", option))
	}
case OptionNone[Shape]:
	area = -1
default:
	panic(fmt.Sprintf("goty: match does not cover Option[Shape](%#v)", option))
}
```

- If the data do not fit in a `switch`, because an arm can leave the value for the next
  ones, as `Option.Some(Shape.Circle(1))` does before `Option.Some(x)`, the arms of that `case`
  are `if` statements, one after the other, in the order of the source. And if an arm has
  patterns for several cases, as `Option.Some(Shape.Empty), Option.None` does, so is the whole
  match.
- If a guard does not fit in the cases, because it has statements of its own or
  because a later arm has several variants, the arms become `if` statements, one
  after the other, in a `switch` that a `break` leaves.
- As with an if expression, a match whose value is all that a statement needs
  (`return match ...`, `x = match ...`) goes around it, and in any other place its
  value is in a variable.
- The statements of a block with a value go where the arm is, and its `return`
  statements store the value; those that are not the last thing in the block have a
  `break` after that:

```go
area := match s {
	Shape.Rect(w, h) => {
		if w < 0 {
			return 0
		}
		return w * h
	},
	_ => 1,
}
```
```go
var area float64
switch tmp1 := s.(type) {
case ShapeRect:
	w, h := tmp1.W, tmp1.H
	if w < 0 {
		area = 0
		break
	}
	area = w * h
default:
	area = 1
}
```

- If that is not enough, the block is the body of a function literal, called there:
  if it has labels, `goto`, `defer` or `recover`, or a `return` in a loop or in another
  statement that a `break` would leave. If there is a `?` in it, the function literal
  has an error as its second result, which the function around returns.

- In a match whose arms are `if` statements, if all of them leave the function, as in
  `return match ...`, nothing is around them.

The variables that the patterns of an arm share are before a type switch that gives them their values, or, if
the patterns are more than variants, before an `if` statement for each one:

```go
func size(s Shape) float64 {
	return match s {
		Shape.Circle(r), Shape.Square(r) => 2 * r,
		Shape.Empty                      => 0,
	}
}

func user(path string) string {
	return match path {
		$"/users/{name}", $"/people/{name}" => name,
		_                                   => "",
	}
}
```
```go
func size(s Shape) float64 {
	switch s.(type) {
	case ShapeCircle, ShapeSquare:
		var r float64
		switch tmp1 := s.(type) {
		case ShapeCircle:
			r = tmp1.R
		case ShapeSquare:
			r = tmp1.Side
		}
		return 2 * r
	case ShapeEmpty:
		return 0
	default:
		panic(fmt.Sprintf("goty: match does not cover Shape(%T)", s))
	}
}

func user(path string) string {
	{
		var name string
		tmp1 := false
		if tmp2, ok := strings.CutPrefix(path, "/users/"); ok {
			name, tmp1 = tmp2, true
		}
		if !tmp1 {
			if tmp3, ok := strings.CutPrefix(path, "/people/"); ok {
				name, tmp1 = tmp3, true
			}
		}
		if tmp1 {
			return name
		}
	}
	return ""
}
```

A pattern for a slice asks for its length before anything else, and one for a struct is a
condition on each one of its fields:

```go
func size(o Order) int {
	n := match o.Items {
		[]                 => 0,
		[one]              => len(one),
		[first, ..., last] => len(first) + len(last),
	}
	return n
}
```
```go
func size(o Order) int {
	var n int
	switch tmp1 := o.Items; {
	case len(tmp1) == 0:
		n = 0
	case len(tmp1) == 1:
		one := tmp1[0]
		n = len(one)
	default:
		first, last := tmp1[0], tmp1[len(tmp1)-1]
		n = len(first) + len(last)
	}
	return n
}
```

`describe` [has a variant](#slices-arrays-and-structs) in a field, so its arms are `if`
statements:

```go
func describe(o Order) string {
	if len(o.Items) == 0 {
		return "empty"
	}
	if tmp1, ok := o.Status.(StatusShipped); ok && len(o.Items) == 1 {
		tracking, only := tmp1.Tracking, o.Items[0]
		return fmt.Sprintf("%v on its way: %v", only, tracking)
	}
	if o.Customer.VIP && len(o.Items) >= 1 {
		if name, first, rest := o.Customer.Name, o.Items[0], o.Items[1:]; len(rest) > 1 {
			return fmt.Sprintf("%v: %v and %v more", name, first, len(rest))
		}
	}
	id := o.ID
	return fmt.Sprintf("order %v", id)
}
```

The value is not copied either if it is `*p`, for which the fields are `p.ID` and the elements
`(*p)[0]`, but when a guard could change it.

Several values are in variables in the header of the `switch`, but for those that are names
of variables, when nothing can change them before the arms read them. Each pattern is a
condition on each one of them, and those of its data are as above:

```go
next := match (state, event) {
	(State.Idle, Event.Start)   => State.Running,
	(State.Running, Event.Stop) => State.Idle,
	(s State, _)                => s,
}
```
```go
var next State
switch {
case state == StateIdle && event == EventStart:
	next = StateRunning
case state == StateRunning && event == EventStop:
	next = StateIdle
default:
	s := state
	next = s
}
```

If a pattern is a variant with data, or a guard needs statements before it, each arm is an
`if` statement, one after the other, as for patterns in others. A value that no arm reads is assigned to `_`, so that it is evaluated.

The results of a call are in variables too, in one assignment. If all the arms that take a result as it is
give it the same name, that is the name of its variable, unless an arm needs something else with that name or a guard
can change it. One that nothing reads is `_`:

```go
port := match strconv.Atoi(text) {
	(n, nil) if n > 0 => n,
	(_, nil)          => 80,
	(_, err)          => fail(err),
}
```
```go
var port int
switch n, err := strconv.Atoi(text); {
case err == nil && n > 0:
	port = n
case err == nil:
	port = 80
default:
	port = fail(err)
}
```

Those of a call with a `?`, of a `go (...)` and of a `go for` are in the variables that their own translation has. The error
of a `go for`, which is in none, is in the header if an arm reads it: `switch err := cmp.Or(errs...); {`.

A pattern that takes a [text](#texts) apart is an `if` statement for each step that gives something:
`strings.CutPrefix` for the text before the first value, `strings.Cut` for the one between two of
them, `strings.CutSuffix` for the one at the end, and then what reads the parts. Each one declares the
variables of the pattern, if nothing after it needs something else with that name:

```go
return match path {
	"/"                       => "home",
	$"/users/{id int}"        => $"user {id}",
	$"/files/{dir}/{name}.gz" => $"{name} in {dir}",
	_                         => "404",
}
```
```go
if path == "/" {
	return "home"
}
if tmp1, ok := strings.CutPrefix(path, "/users/"); ok {
	if id, err := strconv.Atoi(tmp1); err == nil {
		return fmt.Sprintf("user %v", id)
	}
}
if tmp2, ok := strings.CutPrefix(path, "/files/"); ok {
	if dir, tmp3, ok := strings.Cut(tmp2, "/"); ok {
		if name, ok := strings.CutSuffix(tmp3, ".gz"); ok {
			return fmt.Sprintf("%v in %v", name, dir)
		}
	}
}
return "404"
```

A step that gives nothing that somebody uses is a condition: `$"#{_}"` is
`strings.HasPrefix(line, "#")`, `$"{_}.go"` is `strings.HasSuffix`, and `$"{_}: {_}"`, `strings.Contains`. A type
with `UnmarshalText` has its variable before the `if`: `var at time.Time`, and
`if at.UnmarshalText([]byte(tmp1)) == nil {`. If it reads the whole text, the variable is in the header:
`if at := *new(time.Time); at.UnmarshalText([]byte(s)) == nil {`.

In a match on an error, the patterns are calls of `errors.Is` and `errors.As`. The variable
of each one that `errors.As` looks for is in the header of the `switch`:

```go
message := match err {
	nil               => "done",
	io.EOF            => "the end",
	(e *fs.PathError) => "cannot open " + e.Path,
	_                 => err.Error(),
}
```
```go
var message string
switch e := (*fs.PathError)(nil); {
case err == nil:
	message = "done"
case errors.Is(err, io.EOF):
	message = "the end"
case errors.As(err, &e):
	message = "cannot open " + e.Path
default:
	message = err.Error()
}
```

So is that of a variant of an [enum of errors](#enums-of-errors), if the pattern looks at its
data. One without data is looked for with `errors.Is`:

```go
match err {
	StoreError.NotFound(kind, id) => http.Error(w, $"no {kind} {id}", 404),
	StoreError.Closed             => http.Error(w, "try later", 503),
	StoreError.Query              => log.Println(err),
	_                             => http.Error(w, "internal error", 500),
}
```
```go
switch tmp1 := (StoreErrorNotFound{}); {
case errors.As(err, &tmp1):
	kind, id := tmp1.Kind, tmp1.Id
	http.Error(w, fmt.Sprintf("no %v %v", kind, id), 404)
case errors.Is(err, StoreErrorClosed{}):
	http.Error(w, "try later", 503)
case errors.As(err, new(StoreErrorQuery)):
	log.Println(err)
default:
	http.Error(w, "internal error", 500)
}
```

If another arm or the value has its name, as `e` in two arms, each arm is an `if` statement,
with the variable in its header: `if e := (*fs.PathError)(nil); errors.As(err, &e) {`. Where
the value has its name, as in `match err { (err *fs.PathError) => ... }`, the variable has
another one there, and the arm declares its own: `err := tmp1`.

In a match on a value of another interface, a type switch asks for the types, if the patterns
are only types, `nil`, `_` and variables, and no arm has a guard. The variable of the switch has
the name of those of the arms, if they all have the same one, the other arms do not use it, and
nothing around the match has it but the value, since the code that the translation writes in
the arms can need it, as `fmt` for `$"{x}"`:

```go
size := match v {
	(n int)    => n,
	(n string) => len(n),
	_          => -1,
}
```
```go
var size int
switch n := v.(type) {
case int:
	size = n
case string:
	size = len(n)
default:
	size = -1
}
```

Otherwise each arm declares its own: `c := tmp1`. With guards or constants, or in the data of a
variant, each pattern of a type is an `if` statement with a type assertion, and the arms are
one after the other, as for patterns in others: `if n, tmp1 := v.(int); tmp1 {`. An arm with
several types, as `string, []byte`, is a small type switch that says whether the value
has one of them.

A pattern that says its type is that assertion, and then what the pattern asks. That of what a
pointer points to asks whether it is `nil` first:

```go
if v is User{Age: 30, Name: name} {
	fmt.Println(name)
}
if v is *User{Age: 30} {
	fmt.Println("a pointer")
}
if p is User{Boss: User{Name: name}} {
	fmt.Println(name)
}
```
```go
if tmp1, ok := v.(User); ok && tmp1.Age == 30 {
	name := tmp1.Name
	fmt.Println(name)
}
if tmp1, ok := v.(*User); ok && tmp1 != nil && tmp1.Age == 30 {
	fmt.Println("a pointer")
}
if p != nil && p.Boss != nil {
	name := p.Boss.Name
	fmt.Println(name)
}
```

### Errors

Besides those of Go for what is in it:

| Error | When |
|---|---|
| `match is not exhaustive: missing Level.Warn, Option.Some(Shape.Rect), Shape.Circle (without a guard)` | |
| `match is not exhaustive: missing _, since a value of Perm can have several flags` | In an enum with `@[flag]`. |
| `match has too many combinations of patterns to know whether it is exhaustive: add an arm for any other value, _` | |
| `expected '=>', found ...` | |
| `a statement in an arm of match must be in {}` | `1 => return x`, `1 => n := 2`. Those that begin with an expression need no braces: `1 => n++`. |
| `a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }` | `x := match n { 1 => n++, _ => 2 }` |
| `the match expression has no value: none of its arms has one` | All of them are calls of `panic`, variants with a `?`, or blocks that return nothing. A match that is a branch of another expression can have none. |
| `a return statement in an arm of match has one value, that of the arm, and not 2` | The match has a value. |
| `missing return` | The block of an arm whose match has a value can get to its end. |
| `cannot use return outside a function` | In a match without a value that is in the variable of a package: `var x = if match y { _ => { return } }; c { 1 } else { 2 }`. |
| `V needs its enum: E.V`, `E needs its package: p.E` | |
| `V needs its enum: E.V; for the constant V, write (V)` | There is a constant with the name of the variant. |
| `V needs its enum: E.V, but another E hides it here: rename that one`, `another E hides the one of the enum here: rename that one` | A variable, for example, has the name of the enum, or that of its package. |
| `V has no name here: package p does not export e` | The arm with `_` is for it. |
| `enum E has no variant V`, `F.V is not a variant of E, the type of x` | |
| `E.V has 2 data, not 1: E.V(w, h)`, `E.V has no data: write it without ()` | |
| `a type in a pattern has no parentheses: int` | `(int) =>` |
| `int is a type, and a pattern for its values needs a variable or _ before it: _ int` | In a text: `$"{int}"`. |
| `declared and not used: user; for the type user, write (_ user)` | `user =>`, a variable, where a type has that name |
| `r is not in Shape.Empty: all the patterns of an arm have the same variables` | `Shape.Circle(r), Shape.Empty => 1` |
| `x has type string in this pattern, and int in another one of its arm` | `(x int), (x string) => println(x)` |
| `no value gets to this pattern: x, before it, has them all` | `x, 1 =>` |
| `cannot name the type of p, lex.pos: pos is not exported by package lex; write an arm for each pattern` | The variables that several patterns share are declared with their type. |
| `x has type T, not U` | The type of a variable in a pattern is not its type. |
| `the match has 2 values, so a pattern for them is 2 in parentheses, or _` | |
| `(a, b, c) has 3 patterns, but the match has 2 values` | |
| `the match has one value, so a pattern for it cannot be several in parentheses` | For `m[k]`, `<-ch` and `v.(T)` it says what to do: `(for its ok, declare both before: v, ok := m[k])`. |
| `Shape.Empty is not a variant of Level, the type of the 2nd value` | In the errors, the results of a call have no name. |
| `multiple-value f() (value of type (int, error)) in single-value context` | `match (f(), x) {` |
| `a match on several values needs two at least: without the comma, it is one` | `match (x,) {` |
| `a pattern for several values has two at least: without the comma, it is one` | `(x,) =>` |
| `a variant in a pattern cannot be in parentheses` | `(Option.Some(x))` |
| `a pattern in another cannot be in parentheses` | `Option.Some((x int))`, `(_, (e *fs.PathError))` |
| `in an arm with several patterns, p *User is a product, and not a variable with its type: write p alone, or an arm for each pattern` | `Result.Left(p *User), Result.Right(p *User)` |
| `in an arm with several patterns, (e *fs.PathError) is a product, and not a variable with its type: write an arm for each pattern` | `nil, (e *fs.PathError)` |
| `a variable with its type is in parentheses: (e *fs.PathError)` | `e *fs.PathError =>` |
| `F is not a variant of an enum, so it cannot have variables` | `f(x int)` |
| `a pattern in brackets is for a slice or an array, but x has type T` | |
| `a pattern for a slice can have ... only once` | |
| `string is a type, and what ... takes needs none: write ... alone, or with a name` | `["add", ...string]` |
| `the pattern has 2 elements, but a has 3: its type is [3]int` | |
| `the rest of an array has no name in a pattern: for a slice with it, use the array as one, as in a[:]` | `[first, ...rest]`. If the array is a result of a call, declare it before. |
| `this is a pattern for T, but x has type U` | `T{A: 1}` |
| `T is not a struct, so it has no pattern with fields` | |
| `the pattern for a struct needs the name of each field, as in Order{ID: iD}` | `Order{id, _}` |
| `unknown field N in struct literal of type T`, `duplicate field N in a pattern` | |
| `N is a method of T, and not a field` | |
| `N is in Meta, which is a pointer and can be nil` | `Meta` is embedded in the struct. |
| `the field Note is in Meta, which has a pattern too` | `Order{Meta: m, Note: n}` |
| `p is a pointer, which can be nil, and this is a pattern for what it points to: use *p` | `[a, b]` for a pointer to an array or a slice. If it is a result of a call: `declare it before the match, and use * and its name`. |
| `a pattern with fields has no *, also for a pointer: User{Name: name}` | `p is *User{Name: name}`, where `p` is a `*User` |
| `a pattern with fields has one * at most: *User{Name: name}` | `v is **User{Name: name}`, where `v` is an `any` |
| `s cannot have type User, which does not implement fmt.Stringer, but *User does: *User{Name: name}` | `s is User{Name: name}`, where `s` is a `fmt.Stringer` |
| `Page needs its type arguments, which v does not say` | `Page{Next: ""}` for an `any` |
| `this is a pattern for a string, but x has type T` | `$"a{x}"` for a value of another type. |
| `this is a pattern for a string, but err has type error: its text is that of err.Error()` | |
| `there is no text between two values of the pattern, so nothing says where the first one ends: $"{a}{b}"` | |
| `f() is not a variable, and a value in a pattern is one that takes a part of the text, as in {id} or {id int}` | `$"/users/{f()}"` |
| `a value in a pattern has no format: its type says how it is read, as in {n int}` | `$"{n:d}"` |
| `[]int cannot be read from a text: it is not a string, a number or a boolean, and *[]int has no method UnmarshalText([]byte) error` | `$"{list []int}"` |
| `Level cannot be read from a text: the enum needs the attribute json, @[json] enum Level` | |
| `*T cannot be read from a text, but T can` | |
| `T cannot be read from a text: the method UnmarshalText of *T is that of something embedded that is nil in a new T` | `type T struct{ *time.Time }` |
| `a pattern of a struct needs no ...: the fields that are not in it can have any value` | `Order{ID: id, ...}` |
| `in a pattern, ... is only for the elements of a slice, in brackets` | `Option.Some(...)` |
| `x is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == x` | |
| `f() is not nil, a constant or the name of a variable, which errors.Is can look for in err: to compare with it, use a guard, as in e if errors.Is(e, f())` | The value is an error. |
| `x is not an error, so errors.Is cannot look for it in err` | |
| `E.V is not an error, so errors.As cannot look for it in err: the enum needs a method Error, or the type error` | |
| `E.V needs its type arguments, which an error does not say: E[int].V` | |
| `T is not an interface and does not implement error, so errors.As cannot look for it in err` | As `fs.PathError`, whose method has a pointer receiver. |
| `fs.PathError is not an error, so errors.As cannot look for it in err, but *fs.PathError is: *fs.PathError{Op: "open"}` | `err is fs.PathError{Op: "open"}` |
| `T does not implement error, so errors.As cannot look for it in err: it could be another type than an interface` | `T` is a type parameter. |
| `x cannot have the type of y: errors.As looks for *fs.PathError only in y; say a type for x` | `(x, y *fs.PathError)`, in a match on several errors. |
| `s cannot have type int, which does not implement fmt.Stringer (missing method String)` | The value is of an interface that a value of that type cannot be. |
| `x cannot have the type of y: only the value of y is asked whether it has type int; say a type for x` | `(x, y int)`, in a match on several values of interfaces. |
| `non-boolean guard in match expression` | |
| `duplicate pattern Option.Some(Shape.Circle) in match expression` | A pattern before it has all its values. |
| `no value gets to this arm of match` | It is after one that has all the values. |

### Coverage

With `-cover`, each arm with an expression is a block with one statement, from the
`=>` to its end. The body of an arm with a block is measured as any block, and so is
one with a value, also if it is a function literal in the translation.

### Debugger and editor

A step goes from the value to the arm that runs, through the guards that it tries.
The variables of the pattern are among the local variables. A block with a value that
is a function literal in the translation is a function for the debugger too.

In the editor, completion offers in the patterns the variants that have no arm, with their
enum, also in the data of another one, in an element or a field, and in the place of each one of
several values or results of a call; `Order{}`, where a struct or a pointer to one is; in its braces, the fields that are not there; and for a
value of an interface, the types that it can have. The code action "Write (_ user)" is for the name of
a type that is that of a variable.
If a variant is alone, the code action "Write the enum before its variants" fixes all those of the
file. The code action "Add the missing cases" adds an arm for each value that is missing, such
as `Option.Some(Shape.Rect(_, _))`, `(Color.Green, _)` or `[_, ...]`: an empty block in a statement, or a
call of `panic("unimplemented")`.

## `is`

```go
if shape is Shape.Circle(r) && r > 10 {
	fmt.Println("a big circle of", r)
} else if shape is Shape.Empty {
	fmt.Println("nothing")
}

for list is List.Node(value, next) {
	sum += value
	list = *next
}

ready := state is State.Done || state is State.Failed
found := find(id)? is Option.Some(user) && user.Active

if v is string || v is []byte {
	return "text"
}
if err is *fs.PathError {
	return "cannot open the file"
}
if v is User{Age: 30, Name: name} { // v is an any
	return name
}
```

`x is Shape.Circle` is true if `x`, whose type is an enum, is that variant, and
`x is Shape.Circle(1)` if its data have those patterns too. The variables of the pattern are in
the code that only runs if it is true.

If `x` is an [error](#an-error-as-the-value), `x is io.EOF` is `errors.Is(x, io.EOF)`,
`x is (e *fs.PathError)` is true if `errors.As` finds an error of that type in `x`, which is
the variable `e`, and `x is StoreError.NotFound(_, id)`, if it finds that variant. If it is a value of [another interface](#a-value-of-an-interface), such as
`any`, `x is (n int)` is true if it has type `int`, which `n` is, and `x is User{Age: 30}`,
`x is Shape.Circle(r)` and `x is $"/users/{id}"`, if it has the type of the pattern and what it asks.
`x is *User{Age: 30}` asks for a pointer to one, also in an error: `err is *fs.PathError{Op: "open"}`.

A type alone only asks: `x is int` is `x is (_ int)`, and `err is *fs.PathError` is
`err is (_ *fs.PathError)`. `x` still has its type after it.

If `x` is a
[slice, an array or a struct](#slices-arrays-and-structs), `x is ["add", name]` and
`x is Order{ID: 1, Items: [_, ...]}` look at its elements and its fields. So does the last one if `x` is
a `*Order`, and it is false if it is `nil`. If it is a string,
`x is $"{name}: {value}"` takes the [text](#texts) apart.

### Syntax

```ebnf
IsExpr = Expression "is" ( Variant [ "(" Data { "," Data } [ "," ] ")" ] | List | Struct | Text | "(" Name Type ")" | Type | Expression ) .
```

- `Variant`, `Data`, `List`, `Struct` and `Text` are those of the [patterns of `match`](#patterns), with the same
  rules: `x is Level.Warn`, `x is Option.Some(Shape.Rect(_, h))`, `x is Shape.Circle(r float64)`.
- For an error, after `is` there is a variable or a constant, `err is io.EOF`, or a type,
  `err is *fs.PathError`, or a variable with its type in parentheses, `err is (e *fs.PathError)`,
  or a variant of an [enum of errors](#enums-of-errors), `err is StoreError.NotFound(_, id)`.
  There, `(e *T)` is always that, and not a product. For a value of another interface, there is
  a type, `v is int`, a variable with its type, `v is (n int)`, or a pattern that says its type,
  `v is User{Age: 30}` or `v is *User{Age: 30}`; to compare with a constant, use `==`.
- `Type` is any type of Go, without parentheses: `v is []any`, `v is map[string]int`,
  `v is func(int) error`, `v is Option[int]`, `v is interface{ Close() error }`. What a name is,
  such as `io.EOF` or `fs.File`, says whether it is a variable or a type.
- After `[]` or `[n]`, a type on the same line makes it that of a slice or an array, `v is []int`.
  Otherwise it is a [pattern for the elements](#slices-arrays-and-structs): `s is [] || c`,
  `s is [n] && n > 1`.
- In the header of an `if`, a `for` or a `switch`, the braces of a type are part of it, and those
  after it begin the block: `if v is struct{ X int } {`, `if v is func() {`.
- `is` has the precedence of a comparison: `a + b is Option.Some(1) && c` is
  `((a + b) is Option.Some(1)) && c`, and `!x is Shape.Circle` is `(!x) is Shape.Circle`, so
  what somebody wants to write is `!(x is Shape.Circle)`.
  In the same way, `p ?? x is Option.None` is `(p ?? x) is Option.None`, because
  [`??`](#syntax-6) goes before a comparison.
- `is` is a [keyword](#keywords), so it cannot be a constraint either: `type T[P is int] struct{}`
  is an error, `is is a keyword of goty, so it cannot be a name`.
- A line can end in `is`, as in `==`: the variant, or the type, is in the next one then.
- After the `?` of a call, `is` is the operator, and not the [context](#syntax-1) of the `?`:
  `find(id)? is Option.Some(user)`.
- In the header of an `if`, a `for`, a `switch` or a `match`, a struct after `is` needs no
  parentheses: `if o is Order{Paid: true} && n > 1 {`. Its braces are those of the block only if
  nothing that goes on with the header comes after them, such as another `{`, an operator, or the
  `;` of `for i := 0; list[i] is Order{Paid: true}; i++ {`. It is so for [composite
  literals](#composite-literals-in-the-header-of-a-statement) too.
- `goty fmt` removes the parentheses of a whole condition, as in `if (x is Shape.Circle) {`, as
  it does in Go.

### Type and value

- The left operand is of an enum, which has data or not, an error, a value of another interface,
  a slice, an array, a struct, a pointer to one or a string. It is evaluated once, before everything that is after the `is`.
- The right one is a variant, what `errors.Is` or `errors.As` looks for in an error, another
  type, alone or with a variable, or a pattern for some elements or fields, or for a text, that not
  all the values have. To compare with anything else, such as `nil`, a constant or a variable, there is `==`.
- A type has the same rules alone as with a variable: the value must be one that can have it, and
  a type for an error, an interface or one that implements `error`. A type that all the values
  have, `v is any` for an `any`, is an error. For a value of an enum, a variant has to come after
  `is`, and not a type.
- The result is an untyped boolean, as that of a comparison. It is not a constant.
- A value that is not one of the variants, as `Level(7)` or a `nil` `Shape` can be, is none
  of them: the result is false, and nothing panics.

The variables of a pattern are where the condition holds:

| Code | Where the variables are |
|---|---|
| `x is Shape.Circle(r) && a` | in `a`, and where the whole condition holds |
| `if c { ... }`, `if c { v } else { w }` | in the first block or value |
| `for c { ... }`, `for init; c; post { ... }` | in the body |
| `P if c => ...` | in the arm |

- They are nowhere else, because the condition does not have to hold there: not in the
  `else`, in the last statement of the header of a `for`, in a `case` of a `switch` without a
  value, nor outside of a `!`, an `||`, a `==` or a call. In `!(x is Shape.Circle(r) && r > 1)`, `r`
  is only in the parentheses.
- Each `is` can hide the variables of the ones before it, as a block inside of another:
  `o is Option.Some(v) && v is Option.Some(v)`. The block of the statement can declare them again.
- They must be used, as any variable of Go: `x is Shape.Circle`, or `x is Shape.Circle(_)`, if not.

### Translation

A variant without data is a comparison, and the others are a type assertion, in the
header of an `if` statement if there is one:

```go
if shape is Shape.Circle(r) && debug {
	fmt.Println(r)
} else if shape is Shape.Empty {
	fmt.Println("nothing")
}
```
```go
if tmp1, ok := shape.(ShapeCircle); ok && debug {
	r := tmp1.R
	fmt.Println(r)
} else if shape == (ShapeEmpty{}) {
	fmt.Println("nothing")
}
```

- The conditions that use the variables, a pattern in another one and the `is` after the
  first one are in `if` statements inside. If there is an `else` then, what says that all
  of them were true is a variable, unless the block leaves the function or the loop:

```go
if shape is Shape.Rect(w, h) && w > h {
	fmt.Println("wide")
} else {
	fmt.Println("no")
}
```
```go
tmp1 := false
if tmp2, ok := shape.(ShapeRect); ok {
	w, h := tmp2.W, tmp2.H
	if w > h {
		tmp1 = true
		fmt.Println("wide")
	}
}
if !tmp1 {
	fmt.Println("no")
}
```

- So is the body of a `for` whose condition has variables:

```go
for list is List.Node(value, next) && value > 0 {
	list = *next
}
```
```go
for {
	if tmp1, ok := list.(ListNode); ok {
		value, next := tmp1.Value, tmp1.Next
		if value > 0 {
			list = *next
			continue
		}
	}
	break
}
```

- In any other place, the value is in a variable: `_, tmp1 := shape.(ShapeCircle)`, or one
  that such `if` statements store it in. It moves out of its statement as
  [any other expression of goty](#order) does.
- A type alone is as one with `_`.
- For an error, `err is io.EOF` is `errors.Is(err, io.EOF)`, and `err is *fs.PathError`
  is `errors.As(err, new(*fs.PathError))`. With a variable, the variable is in the header of
  the `if` statement: `if e := (*fs.PathError)(nil); errors.As(err, &e) {`. So it is for the
  variants of an enum of errors: `errors.Is(err, StoreErrorClosed{})`,
  `errors.As(err, new(StoreErrorNotFound))` and `if tmp1 := (StoreErrorNotFound{}); errors.As(err, &tmp1) {`.
- For a value of another interface, `v is int` is a type assertion: `_, tmp1 := v.(int)`,
  or `if _, ok := v.(int); ok {`. With a variable, `v is (n int)`, it is
  `if n, ok := v.(int); ok {`.
  So it is for a pattern that says its type: `if tmp1, ok := v.(User); ok && tmp1.Age == 30 {`.
- For a slice, an array or a struct, it is a condition on its elements and its fields, and the
  variables are declared where it holds. For a pointer, `p != nil` goes before it:

```go
if args is ["add", name, ...tags] && len(tags) < 3 {
	return name
}
```
```go
if len(args) >= 2 && args[0] == "add" {
	name, tags := args[1], args[2:]
	if len(tags) < 3 {
		return name
	}
}
```

- For a text, it is the calls that take it apart, as in a match. What comes after the pattern is in
  the last `if` statement, if its variables are all in the headers:

```go
if header is $"{name}: {value}" && strings.EqualFold(name, "host") {
	return value
}
```
```go
if name, value, ok := strings.Cut(header, ": "); ok && strings.EqualFold(name, "host") {
	return value
}
```

- The `else` does not have the variables of the pattern. If it uses something else with the name of one,
  that one is not in the header, which the `else` is part of.

### Errors

Besides those of Go for what is in it, and those of the
[patterns of `match`](#errors-13):

| Error | When |
|---|---|
| `expected variant of an enum or type after is, found ...` | |
| `x (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type` | A pointer to an enum is not one either: `*p is Shape.Circle`. |
| `x is a slice or an array: after is, it needs a pattern in brackets, as in [x, ...]` | |
| `x is a struct: after is, it needs a pattern with some of its fields, as in Order{ID: iD}`, `p is a pointer to a struct: ...` | |
| `[...] takes any value, so there is nothing to ask` | Also `Order{}`, `Order{ID: id}` and `$"{x}"`. |
| `$"abc" has no variables: to compare with it, use ==` | |
| `a variant of E must come after is: to compare with nil, use ==` | |
| `a variant of E must come after is, and int is a type` | |
| `a type after is has no parentheses: v is int` | `v is (int)` |
| `v has type any, so there is nothing to ask` | `v is any` |
| `an error, or the type that errors.As looks for, must come after is: to compare with nil, use ==` | |
| `e is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (e), or the type that errors.As looks for, as in *T or (e *T)` | |
| `an error, or the type that errors.As looks for, must come after is: any value is _` | `err is _` |
| `(e error) takes any value: after is, an error needs a variable or a constant that errors.Is looks for, or another type, which errors.As looks for, as in *T or (e *T)` | The type is that of the value. |
| `a variant of E must come after is: (x E) takes any value` | |
| `another type than any must come after is, as in T or (x T): to compare with nil, use ==` | |
| `another type than any must come after is, as in T or (v T): v is a name for any value` | |
| `another type than any must come after is: (x any) takes any value` | The type is that of the value. |
| `f() is not nil, a constant or the name of a variable, which errors.Is can look for in err: to compare with it, call errors.Is(err, f())` | |
| `V needs its enum: E.V`, `E needs its package: p.E` | |
| `enum E has no variant V`, `F.V is not a variant of E, the type of x` | |
| `declared and not used: r`, `undefined: r` | The variable is used where the condition may not hold, or nowhere. |

### Coverage

With `-cover`, `is` is not a block, as the operands of `&&` are not in Go. The blocks of the
statement that it is in are those of the source, also if the translation has more.

### Debugger and editor

A step goes from the condition to the block that runs, as in Go. The variables of the pattern
are among the local variables there.

In the editor, completion offers the variants of the enum after `is`, and those of the data
in their place, with variables for what they have. For a value of an interface, it offers types.

## `in`

```go
if role in []string{"admin", "owner"} && !(name in banned) {
	fmt.Println("welcome")
}

known := name in ages
kind := match ext {
	e if e in []string{"png", "jpg"} => "image"
	_ => "other"
}
```

`x in y` is true if `x` is one of the values of `y`: the keys of a map, or the elements of a
slice or an array. `y` is a value of Go, as any other: a variable, a call or a literal.

### Syntax

```ebnf
InExpr = Expression "in" Expression .
```

- `in` has the precedence of a comparison: `a + b in xs && c` is `((a + b) in xs) && c`, and
  `!x in xs` is `(!x) in xs`, so what somebody wants to write is `!(x in xs)`. In the same way,
  `p ?? x in xs` is `(p ?? x) in xs`, because [`??`](#syntax-6) goes before a comparison.
- A list in brackets, as `x in [1, 2]` in other languages, is not a value of Go, and it is an
  error: the slice is `x in []int{1, 2}`.
- `in` is a [keyword](#keywords), so it cannot be a constraint either: `type T[P in []int] struct{}`
  is an error, `in is a keyword of goty, so it cannot be a name`.
- A line can end in `in`, as in `==`.
- After the `?` of a call, `in` is the operator, and not the [context](#syntax-1) of the `?`:
  `find(id)? in users`, `find(id)? in (users)`.

### Type and value

- With a map, `x` has to be assignable to the type of the keys. `in` only asks whether there is
  a key, whatever its value is: for that, there is `m[x]`. No key is in a `nil` map.
- With a slice, an array or a pointer to an array, `x` has to be assignable to the type of the
  elements, which have to be comparable. An untyped `x` has the type that it would have in an
  assignment to an element: in `7 in []any{id, v}`, it is an `int`.
- The right operand can be of a type parameter, if all the types that it can be have the same
  map, slice or array under them. It cannot be a string: package `strings` says what is in one, and it
  would not be clear whether a byte, a rune or a string is looked for. It cannot be a channel,
  an iterator or a type either.
- `x` is evaluated once, before the right operand.
- The result is an untyped boolean, as that of a comparison. It is not a constant, not even in
  `1 in []int{1, 2}`.
- The values are equal as with `==`: a NaN is in no slice, and an interface that has a slice
  panics.

### Translation

A map is an index, in the header of an `if` statement if there is one, and a slice or an array
is a call to `slices.Contains`, whose import goty adds to the file if it is not there:

```go
if role in []string{"admin", "owner"} || id in ids {
	fmt.Println("yes")
}
if name in ages && ages[name] > 17 {
	fmt.Println(name)
}
known := name in ages
```
```go
if slices.Contains([]string{"admin", "owner"}, role) || slices.Contains(ids, id) {
	fmt.Println("yes")
}
if _, ok := ages[name]; ok && ages[name] > 17 {
	fmt.Println(name)
}
_, known := ages[name]
```

- In any other place, whether a key is in a map is in a variable: `_, tmp1 := ages[name]`. It
  moves out of its statement as [any other expression of goty](#order) does.
- If `x` has a call, and the right operand has one too or reads what that of `x` can change,
  `x` is in a variable before, since it is the second argument of `slices.Contains`.
- An array is sliced, `slices.Contains(days[:], day)`, in a variable before if it does not have
  an address. An element of another type is converted, as Go would do in an assignment:
  `slices.Contains(values, any(id))`.
- Package `slices` is in the standard library from Go 1.21 on. If the `go` line of the module
  asks for an older version, `in` with a slice or an array is an error.

### Errors

Besides those of Go for what is in it:

| Error | When |
|---|---|
| `expected map, slice or array after in, found ...` | |
| `a list after in is not Go: write a slice, as in x in []int{1, 2}` | `x in [1, 2]`, or `x in []`. |
| `expected range clause (to loop over values, use for i, x := range)` | `for i, x in xs {`, as in other languages. |
| `undefined: x (to loop over values, use for _, x := range)` | `for x in xs {`, where no `x` is declared. If there is one, it is a condition. |
| `cannot use x (variable of type int) as string value in the left operand of in` | The type of the keys or the elements is another one. |
| `cannot use in with s (variable of type string): to look for something in a string, use package strings` | |
| `cannot use in with n (variable of type int): it is not a map, a slice or an array` | |
| `cannot use in with xs (...): the types that it can be do not have the same map, slice or array under them` | The type of `xs` is a type parameter. |
| `cannot name the type of what is in the right operand of this in, ...; use a loop` | `x` has to be converted to a type of another package that is not exported. |
| `in with a slice or an array requires go1.21 or later` | |

### Coverage

With `-cover`, `in` is not a block, as the operands of `||` are not in Go. The blocks of the
statement that it is in are those of the source, also if the translation has more.

### Debugger and editor

A step goes to each line of the elements of a literal after `in`, and then back to the line
where the value before `in` begins, as with the arguments of a call in Go.

In the editor, completion in the literal after `in` is that of Go: it knows which type its
elements have.

## Lambdas

```go
slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
names := Map(users, u => u.Name)

http.HandleFunc("/health", (w, r) => {
	w.WriteHeader(http.StatusOK)
})

double := (x int) => x * 2
```

A lambda is a function literal without `func`, `return` and the types that its place
already says. Those of its parameters and of its results are optional, but it is
better if they are there for who reads the code, so
[`goty fmt` writes them](#types-that-goty-fmt-writes):

```go
slices.SortFunc(users, (a, b User) int => cmp.Compare(a.Age, b.Age))
names := Map(users, (u User) string => u.Name)

http.HandleFunc("/health", (w http.ResponseWriter, r *http.Request) => {
	w.WriteHeader(http.StatusOK)
})

double := (x int) int => x * 2
```

### Syntax

```ebnf
Operand = /* those of Go */ | Lambda .
Lambda  = ( identifier | "(" [ Names ] ")" | Parameters [ Result ] ) "=>" ( Expression | Block ) .
Names   = identifier { "," identifier } [ "," ] .
```

- The parameters have all a type, as those of a function, or none has it. With
  only one, without a type, the parentheses are optional; with none, it is `() =>`.
  `_` is a parameter that is not necessary.
- The results go between the parameters and the `=>`, as those of a function, with or
  without names: `(s string) (int, error) => strconv.Atoi(s)`. They can be there only
  if the parameters have their types, or if there are none: `() error => f()`. A
  lambda that gives nothing back says nothing there.
- The body is an expression, whose value is the result, or a block, in which
  `return` gives the results as in any function. In a lambda that gives nothing back,
  the expression is one that can be a statement, such as a call:
  `() => fmt.Println("done")`.
- The expression goes as far as it can: `x => x + 1` is `x => (x + 1)`, and
  `x => y => x + y` is a lambda that returns another one. To call a lambda in its
  place, it needs parentheses, `(() => 1)()`, unless its body is a block, as a
  function literal: `defer () => { wg.Done() }()`.
- After a `{` in the place of the body comes a block: a composite literal
  has its type before, as always.
- The `=>` goes on the line of the parameters. The expression can be on the next one.
- A lambda cannot be a guard of `match`, nor a part of one, without parentheses:
  there, the `=>` is the one of the arm.

`goty fmt` writes a space on each side of the `=>`, formats the block as the body of
a function literal, and leaves the parentheses around a single parameter as they are.

### Type and value

A lambda is a function literal: its value is a function that can use the variables
around it. Its type comes from its place:

1. **Where a value is assigned to a type that is known**, as in an assignment, an
   argument, a `return`, an element of a composite literal, a send or a conversion,
   that is a function type, or one with that underlying type. It gives the parameters
   their types, and the results theirs. There must be as many parameters as it has:
   for `func(http.ResponseWriter, *http.Request)`, `w => ...` is an error, and
   `(w, _) => ...` is not.
2. **In a call of a generic function**, the other arguments, also if they go after
   it, say the types of its parameters, and then what it returns gives other type
   arguments, from left to right:

   ```go
   func Map[T, R any](xs []T, f func(T) R) []R
   func Reduce[T, A any](xs []T, a A, f func(A, T) A) A

   Map(users, u => u.Name)                     // T is User, and so R is string
   Reduce(users, 0, (n, u) => n + u.Age)       // A is int, as in Go for an untyped 0
   Map(Map(users, u => u.Age), n => n > 18)    // a []bool
   ```
3. **In an if or match expression**, it follows the rules of those: each lambda
   takes the type from the place of the expression, or if there is none there, from the
   first branch that has one: `if c { strings.ToUpper } else { s => s }`.
4. **Anywhere else**, its parameters need types. The type of the result is the one of
   what it returns, with the same rule as the branches of an
   [if expression](#type-and-value) if there are several `return`:
   `(x int) => x * 2` is a `func(x int) int`. This includes a place whose type is
   an interface, such as `any`.

A lambda that says the types of its parameters has them, and its place only gives it
the type of the results. One that says those of its results too has the type that it
says, like a function literal, wherever it is.

A [`?`](#-return-the-error) in a lambda returns from it, so its place or the lambda
has to say that it returns an error: `g.Go(() => { upload(f)?; return nil })`,
`load := () error => { upload(f)?; return nil }`. A lambda with
a single expression returns all the values of a call, as `return f(x)` does:
`MapErr(words, w => strconv.Atoi(w))`.

A call of `panic` can be the whole body in any case: `err => panic(err)`. So can a [variant with a
`?`](#type-and-value-1) if the lambda returns an error: `id => StoreError.NotFound("item", id)?`.

### Translation

It becomes a function literal in its place, with the types:

```go
slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
http.HandleFunc("/health", (w, r) => {
	w.WriteHeader(http.StatusOK)
})
```
```go
slices.SortFunc(users, func(a, b User) int { return cmp.Compare(a.Age, b.Age) })
http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
})
```

What it has of goty's syntax is translated in its body, without moving out of it:

```go
max := Reduce(xs, 0, (a, b) => if a > b { a } else { b })
```
```go
max := Reduce(xs, 0, func(a, b int) int {
	if a > b {
		return a
	} else {
		return b
	}
})
```

The types are written as the variables of an [if expression](#translation-1)
have them: with the import or the alias that they need.

### Errors

Besides those of Go for a function:

| Error | When |
|---|---|
| `cannot infer the type of x: write it, as in (x int) => ...` | Nothing says the types of the parameters. |
| `the lambda has 1 parameter, but T has 2 (use _ for one that is not necessary)` | |
| `cannot use x => ..., a function, as T value` | `T` is not a function type. |
| `a parameter of a lambda must have a name` | `(a, []int) => 1` |
| `the parameters of a lambda must have types if its results have` | `(a) int => 1` |
| `a lambda without results cannot have ()` | `(a int) () => {}` |
| `a statement in a lambda must be in {}` | `() => return` |
| `cannot infer the type that the lambda returns from nil` | Only `nil` says the type of the result. |
| `cannot infer the type that the lambda returns, because it never does` | The generic function needs to know it, and the lambda only has a `panic` or a loop. |
| `the lambda returns values of different types: T and U` | |
| `the return statements of the lambda have a different number of values: 1 and 2` | |
| `cannot use ? in a lambda that nothing gives a type: assign it to a variable declared with one` | The lambda can also say that its last result is an `error`, or an enum of errors. |
| `cannot use ? in a lambda the type of whose last result, H[T], is not known: write those of its results before the =>` | It is for a generic function that takes `T` from what the lambda returns, and the last result is an enum of errors that depends on it. |
| `cannot name the type of the parameter x, T: ...; in Go, a function literal needs it` | Its type has names that the file cannot write, such as a type that another package does not export. |

### Coverage

With `-cover`, the expression of a lambda is a block with one statement, which counts
the calls. A block is measured as the body of a function literal.

### Debugger and editor

A lambda is a function in the debugger, with its parameters: a breakpoint on the
line of its expression stops in each call, and a step at its end goes to the
function that calls it.

In the editor, hover shows the types of the parameters, and completion works in the
body while it is being written: after `Map(users, u => u.`, the fields of a
`User`. The code action "Convert error check to ?" works in the blocks of lambdas
too.

## Strings with values inside

```go
fmt.Println($"hello {name}, you are {age:3d} years old")
return $"{if n == 1 { "one file" } else { $"{n} files" }} in {dir:q}"
data := os.ReadFile(path)? $"reading {path}"

page := $`<h1>{title}</h1>
<p>{strings.Join(lines, "<br>")}</p>
`
```

### Syntax

```ebnf
Operand    = /* those of Go */ | StringExpr .
StringExpr = `$"` { text | Value } `"` | "$`" { text | Value } "`" | `$"""` { text | Value } `"""` .
Value      = "{" Expression [ ":" Format ] "}" .
Format     = { "+" | "-" | "#" | " " | "0" } [ decimals ] [ "." [ decimals ] ] [ letter ] .
```

There are two formats more in the [queries of SQL](#values-in-queries-of-sql), `{id:?}` and
`{id:$}`.

- The text is that of a string literal of Go, with its escapes, or that of one between
  back quotes, which can have several lines. In both, a brace is written `{{` or `}}`.
  There is nothing between the `$` and the quote. Between `"""` it has
  [several lines without their indentation](#texts-of-several-lines-).
- A value is any expression, with strings in it too: `$"{m["a"]}"`. It cannot have
  comments, and it ends in its line, unless the string is between back quotes or `"""`: there it
  can have line breaks where any expression of Go can, and also around it.
- The format is what would follow the `%` in package `fmt`: `{x:.2f}`, `{name:-10s}`,
  `{v:+v}`. Without a letter it is `v`, as in `{x:8.3}`; and without a format, `%v`.
  It begins in the first `:` of the value that is not in parentheses, brackets or
  braces, nor part of a `:=`.
- A string without values is valid: `$"a"`.

`goty fmt` does not change the text of a string, nor the spaces in its braces. It only
writes [the types](#types-that-goty-fmt-writes) of what is in its values.

### Type and value

- It is a `string`, always: to have another type, convert it, as any other value of type
  `string`. It is never a constant, even if it has no values. In a pattern of a `match`, or after
  `is`, it is something else: it [takes a text apart](#texts).
- Each value is like an argument of a function with a parameter of type `any`: an
  untyped constant gets its default type, a call has exactly one result, and each
  branch of an `if` and each arm of a `match` has its own type.
- The values are evaluated from left to right, in the [order](#order) of the statement,
  before the string is made.
- The formats mean the same as in package `fmt`, with the methods `String`, `Error` and
  `Format` of the values. In particular, one that is not for its value is not an error of
  compilation: it gives `%!d(string=hi)`. `go vet`, which `go test` runs, and the editor
  do say it. The position in the message of `go vet` can be another one in the string,
  or have the line where a string of several begins.
- The format `w` is for errors that the error of `errors.New` or `fmt.Errorf` wraps, as
  `%w` in `fmt.Errorf`: `errors.New($"read {path}: {err:w}")`, which `errors.Is` and
  `errors.As` look into. The string has to be the whole argument of the call, which cannot
  be that of a `go` or `defer` statement, and the value has to be assignable to `error`.
  The format is `w` alone, without flags, width or precision. The call is then one of
  `fmt.Errorf` with the format, as the translation below says.
  It is also for the message of an [enum of errors](#enums-of-errors), which has no call.

A string with values that is the format of a function of `fmt`, `log` or `testing`, with
nothing after it, is its text: `t.Errorf($"got {x}")` writes what `t.Error($"got {x}")`
does, and a `%` in `x` is not a verb.

### Translation

It becomes a call of `fmt.Sprintf`, with the import of `fmt` if it is missing:

```go
s := $"{name} has {100 * x:.1f}% of {total}"
```
```go
s := fmt.Sprintf("%v has %.1f%% of %v", name, 100*x, total)
```

As the context of a `?`, it is part of the error:

```go
data := os.ReadFile(path)? $"reading {path}"
```
```go
data, err := os.ReadFile(path)
if err != nil {
	return nil, fmt.Errorf("reading %v: %w", path, err)
}
```

When it is the last argument of a function that prints a string, or makes one, and the
only one for its text, the call is one of the function that takes a format, which does the
same:

```go
fmt.Println($"{name} has {n} files")
return errors.New($"read {path}: {err:w}")
```
```go
fmt.Printf("%v has %v files\n", name, n)
return fmt.Errorf("read %v: %w", path, err)
```

| The call | becomes |
|---|---|
| `fmt.Print`, `fmt.Println` | `fmt.Printf`, with a line break at the end of the format for the second |
| `fmt.Sprint`, `fmt.Sprintln` | `fmt.Sprintf` |
| `fmt.Fprint(w, …)`, `fmt.Fprintln(w, …)` | `fmt.Fprintf(w, …)` |
| `fmt.Append(b, …)`, `fmt.Appendln(b, …)` | `fmt.Appendf(b, …)` |
| `errors.New` | `fmt.Errorf`, which gives the same error if it wraps none |
| `log.Print`, `log.Println`, and also `Fatal`, `Fatalln`, `Panic` and `Panicln`, of package `log` or of a `*log.Logger` | `log.Printf`, `log.Fatalf`, `log.Panicf` |

A function that takes a format gets that of the string, and its values:

```go
t.Errorf($"got {x}, want {want}")
return fmt.Errorf($"read {path}: {err:w}")
```
```go
t.Errorf("got %v, want %v", x, want)
return fmt.Errorf("read %v: %w", path, err)
```

Those are `fmt.Printf`, `Sprintf`, `Fprintf`, `Appendf` and `Errorf`; `log.Printf`, `Fatalf`
and `Panicf`, also of a `*log.Logger`; and `Errorf`, `Fatalf`, `Logf` and `Skipf` of package
`testing`.

It is not so in a `go` or `defer` statement, which puts the values in the string when it
runs, and prints it later: `defer fmt.Println($"{n}")` is
`defer fmt.Println(fmt.Sprintf("%v", n))`, and `defer t.Logf($"{n}")` is
`defer t.Logf("%s", fmt.Sprintf("%v", n))`; `errdefer` too. A call with
[named arguments](#names-of-arguments) in another order, which run in that order, has that
`"%s"` as well: `fmt.Fprintf(format: $"{n}", w: w)` is
`fmt.Fprintf(w, "%s", fmt.Sprintf("%v", n))`. Nor is it so with a method of a type
that has a `*log.Logger` inside and its own method with the other name, nor with `Error`,
`Log` and the like of package `testing`, which add a line break. With a dot import of
`fmt`, `Println($"{n}")` is `Printf("%v\n", n)`, but `fmt.Printf("%v\n", n)` where `Printf`
is something else, such as a variable, and the file imports `fmt` with its name too. A
file of `goty export` that no longer needs package `errors`, or a dot import, does not
import it.

What is printed is the same. A log whose output is `io.Discard` does not format what it
gets, so the methods `String`, `Error` and `Format` of the values are not called then.

### Errors

Besides those of Go for the values:

| Error | When |
|---|---|
| `expected a value in the braces of a string: a brace is written {{` | `$"{}"` |
| `this { in a string has no }` | |
| `a } in a string with values is written }}` | |
| `a value in a string cannot have comments` | |
| `the format of a value in a string is as those of package fmt, without the %, such as .2f or 5d` | `$"{x:%d}"`, `$"{x:dd}"` |
| `the format of a value in a string cannot have braces` | The width cannot be a value. |
| `the format w has no flags, width or precision: it is {err:w}` | `$"{err:+w}"` |
| `the format w is only for a string that is the whole argument of errors.New or fmt.Errorf, or the message of an enum of errors, as in errors.New($"read: {err:w}")` | `fmt.Println($"{err:w}")` |
| `the format w is not for errors.New or fmt.Errorf in a go or defer statement, which gets the string when it runs` | `defer errors.New($"{err:w}")` |
| `cannot use x (variable of type int) as error value in a string, with the format w: …` | |

### Coverage

With `-cover`, a string is part of its statement. What its values have is measured as
anywhere else: the branches of an `if`, the arms of a `match`, the bodies of functions.

### Debugger and editor

A step over a string does the calls in it. One of several lines has the values in their
own lines, where a breakpoint can be.

In the editor, the text has the color of a string, and the values those of the code that
they are. Completion, hover, rename and the rest work in them, also while they are being
written.

The code action `Convert fmt.Sprintf to $"..."` changes a call of `fmt.Sprintf` to a string
with the values inside, if its format is a literal. The functions that do something with what
they format have the same action, which calls the one that does it with a string:

| With a format | With the values inside |
|---|---|
| `fmt.Printf("%s has %d", name, n)` | `fmt.Print($"{name} has {n}")` |
| `fmt.Printf("%s has %d\n", name, n)` | `fmt.Println($"{name} has {n}")` |
| `fmt.Fprintf(w, "%d\n", n)`, and `Appendf` | `fmt.Fprintln(w, $"{n}")` |
| `fmt.Errorf("no user %s", name)` | `errors.New($"no user {name}")` |
| `fmt.Errorf("read %s: %w", path, err)` | `errors.New($"read {path}: {err:w}")` |
| `log.Printf("took %v", d)`, also `Fatalf`, `Panicf` and those of a `log.Logger` | `log.Print($"took {d}")` |
| `t.Errorf("got %v, want %v", got, want)`, also `Fatalf`, `Logf` and `Skipf` | `t.Error($"got {got}, want {want}")` |
| `fmt.Printf($"{name} has {n}\n")`, and the others with a string with values as the format | `fmt.Println($"{name} has {n}")` |
| `fmt.Errorf($"read {path}: {err:w}")` | `errors.New($"read {path}: {err:w}")` |

They write the same, with one exception: in a test, if the last value ends in a line break,
there is an empty line after it. `%w` becomes `{err:w}` only in a call of `fmt.Errorf`, and
without flags. There is no action in a `defer` or `go` statement, where the values would get
their format before the call. Nor for a `fmt.Sprintf` that is the format of another call, as
in `fmt.Printf(fmt.Sprintf("%s\n", s))`, where a `%` in `s` is of a verb: it would not be one
in `fmt.Printf($"{s}\n")`. It changes the imports if they have to.

The editor can do it with all the calls of a `.gty` file when it saves it, as VS Code does:
goty-lsp has an action of the kind `source.convertToString` for that. It converts the calls
in another one too, also those in a string, and then that one:
`fmt.Printf("%s: %v\n", fmt.Sprintf("%d", n), errors.New($"no {x}"))` is
`fmt.Println($"{$"{n}"}: {errors.New($"no {x}")}")`. `goty fmt` does not change any of them.

## Texts of several lines: `"""`

```go
const usage = """
	usage: tool [flags]

	  `-v`   say more
	  -n     how many
	"""

func search(ctx context.Context, db *sql.DB, f Filter) (*sql.Rows, error) {
	return db.QueryContext(ctx, $"""
		select id, total
		from orders
		where customer_id = {f.Customer:?}
		  and total > {f.Min:?}
		order by {if f.Newest { "created_at desc" } else { "total" }:s}
		""")
}
```

A text between `"""` has several lines, each one with the indentation that the code has there,
which is not in the text. `usage` begins with `usage: tool`, and its last line is `  -n     how many`,
with two spaces before it.

### Syntax

```ebnf
Operand = /* those of Go */ | Block | StringExpr .
Block   = `"""` newline { line newline } [ line ] `"""` .
```

`$"""` is a [string with values inside](#strings-with-values-inside), as `$"` is.

- The text begins on the line after the first `"""`. Nothing else can be on that line after them.
- The text is as it is written, without escapes, as between back quotes: `\n` is two characters. It
  can have back quotes, and `"`, but not three of these in a row. The last three quotes in a row end
  it, so in `say "hi""""` the first one is of the text.
- The indentation that all the lines have is not in the text: the spaces and tabs at the
  beginning of the line that has the least. What a line has beyond it is. The line of the last
  `"""` counts if there is nothing else on it. A line with only spaces and tabs does not count, and
  is empty in the text.
- With the last `"""` on a line of their own, the text ends in a line break. Right after the last word,
  it does not:

  ```go
	a := """
		one
		two
		""" // "one\ntwo\n"
	b := """
		one
		two""" // "one\ntwo"
	c := """
		one
		  two
	""" // "\tone\n\t  two\n"
  ```

- In what goes away, a line cannot have a space where another one has a tab: that is an
  error, and not a text with an indentation that nobody expected.
- The line breaks are `\n`, also if the file has `\r\n`, as between back quotes.
- In `$"""`, the values are as in the other strings: `{x}`, `{x:.2f}`, and `{{` for a brace. They can have
  line breaks, as between back quotes, and those lines are code: their indentation does not count.
- It can be wherever a string can, except as the path of an `import` and the tag of a field, which
  the tools of Go read too.

`goty fmt` moves the lines together, for the text to have one tab more than the line where it begins,
and so do the lines of code in its values. The text does not change.

### Type and value

- `"""` is an untyped constant, as any other string literal: it can be a `const`, a `case`, or the
  pattern of a `match`. `$"""` is a `string`, and never a constant.
- `$"""` in a pattern [takes a text apart](#texts), and as a query it has
  [arguments](#values-in-queries-of-sql), with `{x:?}` and `{x:$}`.

### Translation

It is between back quotes in the files of `goty export`, whose lines do not have the indentation,
and a back quote is in another literal:

```go
const usage = `usage: tool [flags]

  ` + "`-v`" + `   say more
  -n     how many
`

func search(ctx context.Context, db *sql.DB, f Filter) (*sql.Rows, error) {
	var tmp1 any
	if f.Newest {
		tmp1 = "created_at desc"
	} else {
		tmp1 = "total"
	}
	return db.QueryContext(ctx, fmt.Sprintf(`select id, total
from orders
where customer_id = ?
  and total > ?
order by %s
`, tmp1), f.Customer, f.Min)
}
```

A text of one line is as one would write it, `"` or back quotes, and one with characters that cannot be
between back quotes is between `"`. The commands that compile use a literal in one line, for what comes
after it to have its line of the source.

### Errors

| Error | When |
|---|---|
| `the text of a """ begins on the line after it` | `"""a"""`, and also `""""""`. |
| `the indentation of this line has a space where that of the lines before it has a tab` | Or the other way around. |
| `string literal between """ not terminated` | It is at the first `"""`. The lines after it that have more indentation are of the text, and the others are read as code. If there are more `"""` after it, they are its last ones unless that gives more errors. |
| `the path of an import cannot be between """` | |
| `the tag of a field cannot be between """` | |

### Coverage, debugger and editor

As those of [a string with values](#strings-with-values-inside). `go vet` says that a format is not for its
value at the line where the text begins.

The code action `Convert to """` changes a string between back quotes that has several lines, with
values or without them, if its text can stay as it is. In VS Code, a line break after the first
`"""` indents the next line.

## Values in queries of SQL

```go
rows := db.QueryContext(ctx, $"""
	select {columns} from orders
	where customer = {f.Customer:?}
	  and ({f.Status:?} = '' or status = {f.Status:?})
	order by {order:s}
	limit {f.Size:?}
	""")?

tx.ExecContext(ctx, $"update accounts set balance = balance + {amount:$} where id = {to:$}")?
```

In a string with values that is a query of SQL, the format `?` makes the value an argument of
the call, for which the text has a `?`, and `$` does it with `$1`, `$2`…, as Postgres has them.
A value that is written in the text is an SQL injection if somebody else chooses it; an
argument never is.

### Syntax

```ebnf
Value = "{" Expression [ ":" ( Format | "?" | "$" ) ] "}" .
```

The two formats have no flags, width nor letter: `{x:?d}` is an error of syntax.

### What a query is

It is a string with values that is the whole argument, in parentheses or not, of a parameter

- called `query` or `sql`, of type `string`,
- that comes right before the last one, which is `...any`.

So are those of `Query`, `QueryRow`, `Exec` and their `Context` versions in `database/sql`, of
`*sql.DB`, `*sql.Tx`, `*sql.Conn`; those of [pgx](https://github.com/jackc/pgx), and `Queue` of its
`Batch`; and those of any function, method, interface or variable of a function type whose
parameters are so. The name is that of the declaration, also of one in a `.go` file or in
another module. A parameter without a name is not one.

It is not a query, and `{id:?}` is an error there, when the string is in a variable, is a part of
another expression, as in `"select " + $"…"`, or is the argument of a function without the last
parameter: `db.Prepare(query)`, whose arguments come later.

### The values

- Each `{x:?}` and `{x:$}` is an argument of the call, in the order of the text, with the type
  that the value has: as in a call of Go, an untyped constant gets its default type, `nil` is a
  null, and there is no other conversion. One that is twice in the text is evaluated twice,
  and is two arguments: `{s:$} = '' or status = {s:$}` is `$1 = '' or status = $2`. Postgres can
  need its type then, in `{s:$}::text is null`.
- A value without a format has to be a constant, such as the names of some columns, since those
  are in the source: `{columns}`. **Any other is an error**, whose message says what to write.
- With a format of package `fmt` it goes into the text, as in any string. `{order:s}` says that
  it is on purpose: for what cannot be an argument, such as the name of a table or an
  `order by`. It should be one of some that the program knows.
- All the arguments of a query have the same format, and then the call has none after the
  query. A query without `{x:?}` or `{x:$}` can have them, with their `?` in its text:
  `db.Query($"select * from {table:s} where id = ?", id)`. So has one with the options that pgx
  takes as its first arguments.

In a query with arguments, goty looks at the quotes and at the comments of SQL, in the text and in
the constants without a format:

- A value in them would not be an argument: the database would take the `?` as text. With
  SQLite, `where name like '%?%'` runs, says nothing and finds nothing. So it is an error, and
  what to write is `'%' || {name:?} || '%'`, or `concat('%', {name:?}, '%')` in MySQL.
- A `?`, or a `$1`, that is in the text out of them, and not in the braces, is an error too: it
  would take one of the arguments. In a query with `{x:$}` a `?` is what it is for Postgres, an
  operator of `jsonb`. In one with `{x:?}`, a `$1` is not looked at.

- A digit right after a value is an error, since `{page:$}0` would be `$10`. So is a letter or a
  digit right before a `{x:$}`, which would be a part of the same word.

What is in quotes or in a comment is not the same in all the databases. For a query with `{x:$}`
goty follows Postgres. For one with `{x:?}` it does not know which one it is, and says something
only if it is an error in all of them:

| | SQLite | MySQL | Postgres |
|---|---|---|---|
| Texts | `'…'` | `'…'`, `"…"` | `'…'`, `e'…'`, `$tag$…$tag$` |
| A backslash in them | is one | changes the next character | is one, but in `e'…'` |
| Names | `"…"`, `` `…` ``, `[…]` | `` `…` `` | `"…"` |
| Comments | `--`, `/* */` | `-- `, `#`, `/* */` | `--`, `/* /* */ */` |

It does not know what the values with a format of `fmt` have.

### Translation

The query is a literal if all its values are arguments, and a call of `fmt.Sprintf` if it has
others, as any string with values. The arguments come after it:

```go
db.Exec($"insert into users values ({id:$}, {name:$}, 100 % 7)")?
rows := db.QueryContext(ctx, $`
	select {columns} from orders
	where customer = {f.Customer:?}
	order by {order:s}`)?
```
```go
if _, err := db.Exec("insert into users values ($1, $2, 100 % 7)", id, name); err != nil {
	return nil, err
}
rows, err := db.QueryContext(ctx, fmt.Sprintf(`
	select %v from orders
	where customer = ?
	order by %s`, columns, order), f.Customer)
if err != nil {
	return nil, err
}
```

The values are evaluated in the [order](#order) of the text. When that is not the one of the
translation, because a call in an argument comes before one in the text, they go to variables
before the statement:

```go
db.Exec($"{next():?} {name():s}")
```
```go
tmp1 := next()
db.Exec(fmt.Sprintf("? %s", name()), tmp1)
```

The text is made after all the values are evaluated, as that of any string. That matters if one
of those in it has a method that makes its text, as `String`, or points to something that a call
in an argument changes: then that call goes to a variable too.

In a `go`, `defer` or `errdefer` statement the arguments and the text are those of the moment of
the statement, as the arguments of any call there. With
[names of arguments](#names-of-arguments), the query can be anywhere: the arguments
still go last.

### Errors

| Error | When |
|---|---|
| `a value in a query needs a format: {id:?}, or {id:$} for Postgres, makes it an argument, and {id:s} writes it in the text` | `{id}`, if `id` is not a constant. |
| `the format ? is only for a query of SQL: a string that is the whole argument of a parameter called query or sql, before a last one ...any` | `fmt.Println($"{id:?}")` |
| `the arguments of a query have the same format: {name:?}, as the ones before` | `$"{id:?} {name:$}"` |
| `a query with {id:?} cannot have other arguments after it: write them in the query too` | `db.Query($"{id:?} ?", name)` |
| `name is in a text of the query, where the database takes ? as such, and not as an argument: write it outside, as in '%' \|\| {name:?} \|\| '%'` | `$"like '%{name:?}%'"`. Also `a name in quotes`, `a comment`. |
| `the text of the query has a $1 too: write the value that it stands for there, as in {id:$}` | `$"a = {id:$} and b = $1"` |
| `the 0 after {id:$} would be a part of its $1: write a space between them` | `$"limit {id:$}0"` |
| `the $1 of {id:$} would be a part of the word before it: write a space between them` | `$"limit{id:$}"` |

### What it does not see

- A query that is in a variable before the call, or that is made in pieces: nothing says there
  that it is SQL. `db.Query("… '" + name + "'")` compiles, as in Go.
- A list for `in (…)`: the number of `?` is not known. Postgres has `= any({ids:$})`.
- Whether the text is right, or which database gets it: `{x:$}` in one that has `?` is an error
  of the database when it runs.

### Coverage, debugger and editor

As those of [a string with values](#strings-with-values-inside). A plain `{id}` in a query has
two quick fixes, `Send the value as an argument: {id:?}` and the same with `{id:$}`, or only the
one that the query has already. The conversion of a `fmt.Sprintf` that is a query keeps the
formats of its values, as in `{name:s}`, so that it does the same as before.

## `assert`: what has to be true in a test

```go
func TestParse(t *testing.T) {
	shape, err := Parse("circle 2")
	assert err == nil
	assert shape is Shape.Circle(r) && r == 2, "the radius"
}
```

`assert Condition` makes the test fail, and end, if the condition is false. The message has the
condition and the values in it:

```
--- FAIL: TestParse (0.00s)
    shape_test.gty:8: the radius: assert shape is Shape.Circle(r) && r == 2
        r = 3
```

### Syntax

```ebnf
Statement  = /* those of Go */ | AssertStmt .
AssertStmt = "assert" Expression [ "," Expression ] .
```

- The first expression is the condition, and the second one the message that goes before it.
- `assert` is a [keyword](#keywords). A `.gty` file imports testify's `assert` with another
  name: `import check "github.com/stretchr/testify/assert"`, and then `check.Equal(t, a, b)`.
- The condition can begin with a parenthesis: `assert (a || b) && c`, `assert(a == b)`,
  `assert (x).IsZero()`. `goty fmt` writes a blank after the keyword, and keeps the
  parentheses, as Go keeps those of `return (x)`.
- The condition can begin with anything, also with `<-`: `assert <-ch == 1`.
- The condition begins on the line of `assert`.

### Type and value

- It is only for files with tests, as `x_test.gty`.
- What makes the test fail is a parameter of the function around, or its receiver: the first
  one whose type has the methods `Helper()` and `Fatalf(format string, args ...any)`, as
  `*testing.T`, `*testing.B`, `*testing.F` and `testing.TB` do. In a function literal or a
  lambda without one, it is that of the function around it. It does not need to be
  called `t`, and another variable can have its name where the `assert` is. It cannot be
  `_`. `Fatalf` must not return, as those of package testing: the code after the `assert` is
  for when the condition is true.
- The condition can be of any boolean type. The variables of its [`is`](#is) are for the
  rest of the condition, and not for the message nor for what comes after.
- The message is a string, which is evaluated only if the condition is false.
- The operands of the condition are evaluated as those of any other, from left to right and once.
- A test ends with `runtime.Goexit`, as with `t.Fatalf`: the deferred functions run, and it has
  to be in the goroutine of the test, as `go vet` says. In a function for tests that calls
  `t.Helper()`, the line of the message is that of its call.

### What the message has

The condition is in one line, as it is in the source and without its comments. After it
there is a line for each operand whose value is not in the code already:

- The two sides of a comparison, what is on the left of an `is`, and the arguments of a call that
  returns a boolean, with the value of its method if a text says something of it.
  The argument of `len` and `cap` has a line too.
- Only those of the conditions that were false. With `&&`, that is one, and the operands of
  those after it are not evaluated. With `||` all of them are false. If one of these has an `&&`
  inside, as in `a == 1 || b == 2 && c`, it has the operands of its first condition.
- The values are those that the condition had: what a call or the message changes after that is
  shown as it was. If an operand is there twice, and something between them can change it, it
  has two lines.
- Not literals, constants, functions nor channels, nor what has a `sync.Mutex` or
  something else that cannot be copied.

A string goes in quotes, a struct with the names of its fields, and what is in an interface,
with its type: `v = 5 (string)`. Types with a method `String` or `Error` have what it returns. A
number that the condition compares with a rune is written as one, an error that had to be `nil` has
its type too, and two pointers that had to be equal, their addresses.

### Translation

Each condition of an `&&` is an `if` with the opposite comparison. The example at the beginning
becomes:

```go
func TestParse(t *testing.T) {
	shape, err := Parse("circle 2")
	if err != nil {
		t.Fatalf("assert err == nil\nerr = %v (%T)", err, err)
	}
	if tmp1, ok := shape.(ShapeCircle); ok {
		r := tmp1.R
		if r != 2 {
			t.Fatalf("the radius: assert shape is Shape.Circle(r) && r == 2\nr = %v", r)
		}
	} else {
		t.Fatalf("the radius: assert shape is Shape.Circle(r) && r == 2\nshape = %#v", shape)
	}
}
```

- An operand that calls something goes into a variable, and so does one that the rest of the
  condition could change before the message has it. Functions such as `slices.Contains` and
  `strings.HasPrefix` change nothing:

```go
assert Add(2, 3) == want, $"small numbers, {want}"
assert ok || p.n == 1
assert !slices.Contains(list, want)
```
```go
tmp1 := Add(2, 3)
if tmp1 != want {
	t.Fatalf("small numbers, %v: assert Add(2, 3) == want\nAdd(2, 3) = %v\nwant = %v", want, tmp1, want)
}
if !ok && p.n != 1 {
	t.Fatalf("assert ok || p.n == 1\np.n = %v", p.n)
}
if slices.Contains(list, want) {
	t.Fatalf("assert !slices.Contains(list, want)\nlist = %v\nwant = %v", list, want)
}
```

- The opposite of `a < b` is `a >= b`, but for numbers with decimals and type parameters it is
  `!(a < b)`, since one of them can be a NaN.
- Where another variable hides the parameter, the function begins with one more name for it:
  `tmp1 := t`. If it can have another value later, that is its address: `tmp1 := &t`.

### Errors

Besides those of the condition, and of the message as an argument:

| Error | When |
|---|---|
| `assert is only for tests, in files such as x_test.gty` | |
| `cannot use assert here: no function around has a parameter such as t *testing.T` | |
| `non-boolean condition in assert statement` | |
| `cannot use assert here: another variable hides t; rename it` | In a lambda without braces, whose value is an expression that has the `assert` inside. |
| `cannot name the type of this operand of assert, T: ...; assign the condition to a variable before` | As with [`errdefer`](#errdefer-undo-after-an-error). |
| `expected ')', found ','` | What is in the parentheses is not a condition, as in `assert(a, b)`. |

### Coverage

The files with tests are not part of the coverage of a package, and neither are their
conditions.

### Debugger and editor

A step goes through the lines of the condition, and then to the next statement. In the editor,
`assert` has a color of its own, and everything works in the condition and in the message as in
any other expression.

## Types that `goty fmt` writes

The types that goty infers are optional. `goty fmt` writes them where the syntax has a
place for them, and so does the editor when it formats a `.gty` file:

| | Written | Formatted |
|---|---|---|
| Parameters of a lambda | `(w, _) => { ... }` | `(w http.ResponseWriter, _ *http.Request) => { ... }` |
| and its results | `u => u.Name` | `(u User) string => u.Name` |
| | `(a, b User) => a.Age - b.Age` | `(a, b User) int => a.Age - b.Age` |
| Variables of a pattern | `Shape.Circle(r) => r * r` | `Shape.Circle(r float64) => r * r` |
| | `Shape.Rect(w, h) => w * h` | `Shape.Rect(w, h float64) => w * h` |
| | `Option.Some(Shape.Rect(w, _)) => w` | `Option.Some(Shape.Rect(w float64, _)) => w` |
| | `n if n > 2 => n` | `(n int) if n > 2 => n` |
| | `if s is Shape.Circle(r) && r > 2 {` | `if s is Shape.Circle(r float64) && r > 2 {` |
| | `[first, ...rest] => rest` | `[first string, ...rest []string] => rest` |
| | `Order{ID: id, Items: [a, b]} => a` | `Order{ID: id int, Items: [a, b string]} => a` |
| Variable with the value of an `if` or a `match` | `x := if c { 1 } else { 2 }` | `var x int = if c { 1 } else { 2 }` |
| | `var s = match l { ... }` | `var s string = match l { ... }` |
| Type arguments of an enum | `Option.Some(1)` | `Option[int].Some(1)` |
| | `return Option.None` | `return Option[User].None` |
| Type of an enum without data | `enum Level { Low, High }` | `enum Level int { Low, High }` |

The lambda that is all the [context of a `?`](#syntax-1), as in
`f()? err => &ConfigError{path, err}`, stays as it is: its types are always those of
`func(error) error`, with the last result of the function around if it is an enum of errors, so they would say nothing. The lambdas in it have theirs written, and
so does one in a branch of an `if` or a `match` after the `?`, which can have the type of
another branch.

There is no place for the type of a variable in the header of a statement, as in
`if x := match y { ... }; x > 0 {`, or for that of one among several, so they stay as
they are. So does what Go would infer: the `data` of `data := os.ReadFile(path)?` has
the type of a result of the call, as any variable of Go.

Formatting does not change what the code does, nor the rest of the file. A type is not
written if:

- The file has no name for it: it is of a package that the file does not import, its
  package does not export it, or a declaration hides its name there. Formatting does
  not add imports.
- It would take several lines: a `struct` with some fields, or an `interface` with
  some methods, that has no name. Writing all of it again does not help to read.
- It has a field or a parameter whose name is a [keyword](#keywords) of goty, such as
  `func(in []byte)`.
- With it, the code would be another. In an `any`, a lambda in a branch of an `if` can
  have the type `Op` of the other one, declared as `func(int) int`, and with its types
  it would be a `func(int) int`. goty checks the package again with the types and
  compares the translations.
- goty does not know it. The standard input (`goty fmt -`) has no package, files that
  the build constraints exclude are in none, and the package may have errors. The
  rest of the types are written, also in a file with type errors. With syntax errors,
  a file is not formatted. Only the type of an enum is always written: it is `int`,
  unless the file declares something else with that name.

The types are the ones for the system that `goty fmt` runs in, or that `GOOS` and
`GOARCH` say. They matter only if the type of something is another one in each system,
as that of a field of `syscall.Stat_t`.

To know the types, `goty fmt` loads the packages of the files that lack some, without
downloading anything. The others are formatted on their own.

## `goty export`

`goty export` writes next to each `NAME.gty` its translation as `NAME.go`, for those
who do not have goty: the modules that import a library, or go itself. For example,
for `shape.gty`:

```go
// Package shapes has shapes.
package shapes

// Area returns the area of s.
func Area(s Shape) (float64, error) {
	return match s {
		Shape.Circle(r) => square(r)? "circle"
		Shape.Empty     => 0
	}, nil
}
```

`shape.go` is:

```go
// Code generated by goty export from shape.gty. DO NOT EDIT.

// Package shapes has shapes.
package shapes

import "fmt"

// Area returns the area of s.
func Area(s Shape) (float64, error) {
	switch tmp1 := s.(type) {
	case ShapeCircle:
		r := tmp1.R
		tmp2, err := square(r)
		if err != nil {
			return 0, fmt.Errorf("circle: %w", err)
		}
		return tmp2, nil
	case ShapeEmpty:
		return 0, nil
	default:
		panic(fmt.Sprintf("goty: match does not cover Shape(%T)", s))
	}
}
```

It is the same translation as that of the other commands, but for what only they need:

- It has no `//line` directives, so errors and stack traces name the `.go` file. Those
  that the file has stay as they are.
- What the translation imports is with the other imports of the file.
- It has the format of gofmt, also where the `.gty` file does not.
- The first line says where it comes from, in
  [the form](https://go.dev/s/generatedcode) that tools look for in generated files. A
  `//go:build` line, or the comment of the package, comes after it.

A file without goty's syntax is exported too, as it is but for its format and the first
line: go does not read it otherwise.

### What it exports

`goty export [packages or files]` takes the packages as go does, with `.` by default,
and writes all their `.gty` files: those for tests and those that their build
constraints leave out of this platform too. For a package with errors it writes none,
and it exits with 1 after it exports the others. goty looks for errors of types only in
the packages that it has to type-check; `goty vet` looks for all.

The translation of some files depends on their types, such as the one above, which has
to write the zero value of the result. For the files that are not for this platform,
they are those of the first platform, among the ones that go knows, that their build
constraints let in, with the tags that they need. In a file for several platforms, some
code can notice it:

- Code that has another type in each platform, such as
  `x := if c { stat.Nlink } else { 0 }`: the variable gets the type of the platform where
  `goty export` runs.
- Calls and literals of structs that get a default value that is another one in each
  platform: they have the one of that platform. `goty export` says which values come from a
  file that is not for all the platforms of the code; the solution is to write the argument,
  or the field. It says nothing of those that depend on the size of a word, such as
  `unsafe.Sizeof(uintptr(0))`, if their names are not exported.
- Enums with `@[flag]` that have a variant whose value is another one in each platform: the
  flags after it, and what the methods take for a flag, are those of that platform.
  `goty export` says it in the same way; the solution is an enum for each platform, in its file.

The same goes for tags: the translation is for those that `goty export` gets, and it says
nothing of the values that others change.

`GOOS=windows goty export -check` tells whether the translation for another one is the
same.

### A copy for go: `-o`

`goty export -o DIR` does not write in the project: it makes in `DIR` a copy of it that
does not need goty. It has the files of the main module, at the same place:

- For each `.gty` file that goty can use, its translation, in its place: also for those of
  packages that `./...` leaves out, such as the ones for other platforms, or in an `ignore`
  directory of `go.mod`. The `.gty` file is there too only if a package embeds it. Those that
  goty does not use, such as the ones in `testdata`, in a directory whose name begins with
  `_` or in a link to a directory, are copied as they are.
- All the other files, but for those whose names, or the ones of their directories, begin
  with `.`; those of other modules in its directory; the `go.work` file of the module; and
  those that git ignores. In `testdata`, only git says. Outside of a repository, there is
  nothing ignored. In one, it is an error if git does not work. If git ignores the whole
  directory of a module, it is copied whole.
- What the packages use, whatever git or the names say, on any platform: their source files,
  and what they embed. They are those with a file in the copy, and the ones that they import,
  also in their tests. A source file that git ignores is out if its constraints say `ignore`,
  and so is what another file includes from a directory without a package, such as a `.h` for
  cgo.
- What a link leads to, in the place of the link, be it a file or a directory, unless git
  ignores it. A link to a directory that has the link is left out, and so are those that take
  more than two others to get to. goty says which ones are not there. go does not embed what
  is in links, and it does in the copy, because they are not links there.
- `go.mod` and `go.sum`, or the files of `-modfile` with those names.
- The modules in other directories that a `replace` of `go.mod` names. Those inside the
  directory of the module are at the same place, and the others in
  `_modules/MODULE/PATH`, with the path changed in `go.mod`. If go uses a `vendor`
  directory, it is copied and they are not. If it does not, as that of a module in a
  workspace or with `-mod=mod`, it is the other way round.

In a workspace, it is a copy of the directory of `go.work`: all its modules, `go.work` and
`go.work.sum`. Those outside that directory, and the ones that a `replace` names, go to
`_modules` too. As for go, it is an error if the module of the current directory is not one
of those of `go.work`. `GOWORK=off` makes a copy of that module alone; if it is in the
directory of the workspace, go needs `GOWORK=off` in the copy too.

The translations are the same as those of `goty export`, with the same first line. If there
are errors in a `.gty` file, nothing is written, and it exits with 1.

`DIR/.goty-export` has the names of the files that goty wrote. The next time, goty writes
the ones that are not the same, or that do not have the permission to run of the original,
removes those that are not necessary anymore, with the directories that are left empty, and
prints their names. What somebody changed in them is lost. It never touches other files, not
even through a link: if there is one with the name of a file to write, and other contents,
or if `DIR` has files and no `.goty-export`, it is an error. `DIR` cannot be the directory of
a module of the copy, or have it inside, by whatever name. It can be in one: for go and
goty, what is in `DIR` is another module. But then go does not let a package embed the
directory that has it, as `//go:embed *` does; and in the copy, that pattern in the directory
of the module embeds `.goty-export` too.

With `-check`, it writes nothing, prints what would change, and exits with 1 if there is
something. There can be no packages in the command line.

### The other commands

goty always uses `NAME.gty`, and puts its translation in the place of `NAME.go` if that
is what `goty export` wrote from it, whatever it has. So it does not have to be up to
date while the code changes, and `goty export` is only necessary before publishing.
These say when it is not:

- `goty export -check` writes nothing, prints what is missing or not up to date, and
  exits with 1 if there is something. It is for CI.
- `goty vet` says the same of the packages that have some exported file.

If `NAME.gty` does not exist anymore, `NAME.go` is for goty one more file of go. Both
commands, and `goty export`, say that it is there.

goty knows its files by their first line, which has to have their name. It never
writes over another file: if there is one, it is the error of every command, `both
NAME.gty and NAME.go exist; remove one of them`. If `NAME.gty` is called `NAME.goty` now,
or the other way around, goty still knows the file, which is not up to date.

In the editor, gopls works with the `.gty` files too, and not with what `goty export`
wrote from them. Those files can be open, but the editor only shows their text.

### Libraries with enums and default values

A module that imports the library compiles the `.go` files, be it of go or of goty.
For go, an enum is the types and constants of its translation: `shapes.ShapeCircle`
and `shapes.LevelHigh`. For goty, it is still an enum, because the `.gty` files are in
the module too: `shapes.Shape.Circle(2)`, a `match` with its variants and the rest of
this document are the same as with an enum of the module itself, in commands and in
the editor. In the same way, for go a function with [default values of
parameters](#default-values-of-parameters) needs all its arguments, and for goty it does
not; and a literal of a struct with [required fields or default
values](#required-fields-and-default-values-of-fields) has for go only the fields that it
says, and can leave out any. A [field that can be absent](#fields-that-can-be-absent) is for go a
struct with `Set` and `Value`.

This needs both files in the module, the `.gty` file and the `.go` file that
`goty export` wrote from it, which is what `git tag` publishes if both are in the
repository. A `.gty` file without its `.go` file does not exist for other modules, and
of one whose `.go` file has another origin, goty uses the latter. If a `.gty` file has
a syntax error, as one for a later version of goty can have for this one, goty goes by
its `.go` file.

In the editor, "Go to Definition" on an enum of another module goes to its `.go` file,
which is the one that gopls knows.
