# The goty specification

goty is Go plus syntax of its own. This document defines that syntax, how it is
translated to Go and what errors it gives. It grows with each feature of the
[plan](PLAN.md).

## Relation to Go

Every valid Go program is a valid goty program and means the same. A `.goty`
file that contains only Go compiles as if it were called `.go`. goty's own
syntax only takes constructs that are syntax errors in Go, so it never changes
the meaning of Go code.

## Translation

Each `NAME.goty` is translated to a virtual `NAME.go` in the same directory;
goty passes it to go with `-overlay` and never writes it to disk (except for
`goty export`). A package cannot have both `NAME.goty` and `NAME.go`.

The translation of a file without goty's syntax is the file itself. In the
others, goty replaces the statements and declarations that have some of it, and
copies the rest byte for byte, with its comments. What it writes is ordinary Go
without a runtime package. Every piece of the translation is recorded in a
position map (`internal/srcmap`) between the `.goty` and the `.go` file:

- A position in copied text corresponds exactly to the same one in the other
  file.
- A position inside generated text corresponds to the construct of goty that
  produced it.

There are two translations of the same file:

- **Build**, the one go compiles. It starts with `//line PATH.goty:1:1`, so that
  compiler errors, panics, stack traces and test logs name the `.goty` file. The
  relative `//line` and `/*line*/` directives of the file become absolute,
  relative to the directory of the `.goty` file, because go compiles the
  translation from a temporary directory. Code that does not stay in its place
  gets `//line` directives with its line and column, so that all the positions
  the compiler and the debugger know are those of the `.goty` file.
- **Editor**, the one goty-lsp gives gopls. It has neither the header nor the
  directives: gopls reports positions in it, and the map takes them to the
  `.goty` file. It exists for files with errors too.

The examples below show the translation without directives and laid out by gofmt.

### Order

A statement with goty's syntax often becomes several, but it does the same
things in the same order as if Go had that syntax. Go fixes the order of function
calls, method calls, receive operations and the operands of `&&` and `||`; in
goty, the expressions of its own are in that order too, from left to right, and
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
- As in an `if` statement, a composite literal such as `Point{}` needs
  parentheses in the condition: `if p == (Point{}) { a } else { b }`. In the
  branches it does not.

`goty fmt` leaves an if expression on one line if it is on one line, and
otherwise gives each branch lines of its own.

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
  needs, the file gets an alias at its end (`type tmpType1 = *Square`).
- `tmp1`, `tmp2`... skip the names that the file uses.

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
error of the call.

### Syntax

```ebnf
PrimaryExpr = /* those of Go */ | PrimaryExpr "?" [ Context ] .
Context     = Expression .
```

- What is before the `?` is a function or method call, in parentheses or not. A
  conversion is not a call, nor is a `?` without one: `err?` is an error.
- The context begins with a name, a literal, `func` or `if`, and takes all the
  expression that follows, up to a comma, a closing parenthesis, bracket or
  brace, or the end of the statement: in `f()? "a" + b, c`, the context is
  `"a" + b`. Anything else after the `?` goes on with the expression that the call
  is in, as after the call itself: `open()?.Name()`, `count()? + 1`, `list()?[0]`.
  To go on after a context, put the call in parentheses:
  `(open()? "opening").Name()`.
- A line break after a `?` ends the statement, as after a `)`.

`goty fmt` writes the `?` next to the call and one space before the context.

### Type and value

- The last result of the call must be of type `error`, and so must be that of the
  function, or function literal, that the `?` is in; it returns from that one. A
  type that implements `error`, such as `*MyError`, is not enough.
- The value of `f()?` has the other results of `f`: none, one or several. It can be
  anywhere a call with those results can: alone as a statement (even if it has
  results, which nothing uses, as with `f()`), in an expression, on the right
  side of `x, y := f()?`, or as all the arguments of a function, `g(f()?)`.
- When there is an error, the rest of the results of the function are the zero
  values of their types, even if they have names and other values. Deferred
  functions run as with any `return`, and see those values.
- The context is a `string`. It is evaluated only if there is an error, before
  returning it. It can have calls with a `?` of its own.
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

How many results the call has, and the zero values of those of the function,
take types, so goty type-checks every package with a `?`. If the file uses the
name `err` in the declaration in another way, the variables are called `err1`,
`err2`... goty adds the import of `fmt` if it is missing. The `%` of a literal
context are escaped.

### Errors

Besides those of Go for the call and the context:

| Error | When |
|---|---|
| `? must come after a function call` | |
| `cannot use ? outside a function` | In the variable of a package. |
| `cannot use ? in a function whose last result is not error` | |
| `cannot use ? on a call whose last result is not error: ...` | |
| `cannot use ? on a conversion: ...` | |
| `cannot use ... as string value in the context of ?` | |
| `f()? (no value) used as value` | `f` returns nothing but the error. |
| `cannot use ? here: cannot name the type of a result of the function, T: ...; declare it with another name` | The zero value needs a type with names that the file cannot write, because a local declaration hides them. |

### Coverage

With `-cover`, what a `?` does when there is an error is a block with one
statement, from the `?` to the end of the context, as the body of the `if` in Go:
the profile shows which errors the tests have caused.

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

into ``data := os.ReadFile(path)? "reading"``. It is there only when the function
would do the same: the other results are zero values, the error is returned as it
is or with a context in front of it, and nothing uses `err` later.
