---
name: goty
description: >-
  How to write idiomatic goty, the superset of Go in `.gty` and `.goty` files: `?` for errors, enums and `match`,
  `is`, `in`, `?.` and `??`, `use`, `errdefer`, `go for`, lambdas, `$"…"` strings, values in SQL, default and named
  arguments, fields that can be absent, `assert`. Use it whenever a task writes, edits, reviews or explains a `.gty` or
  `.goty` file, converts Go code to goty, or works in a project built with the `goty` command, also if the user only
  says "Go" there.
---

# Writing goty

goty is Go with more syntax, compiled to plain Go. All Go is valid goty and means the same, but for seven words that are
keywords, so the usual mistake is not code that fails to compile: it is Go written in a `.gty` file. Write each thing
the goty way when it has one, and plain Go when it does not.

The whole language is in [the specification](https://github.com/MARCROCK22/goty/blob/main/docs/spec.md), with every rule
and error, and there are [programs for each feature](https://github.com/MARCROCK22/goty/blob/main/examples/README.md).
In a clone of goty, they are `docs/spec.md` and `examples/`. Look there before you guess.

## How to work

1. New syntax goes only in `.gty` files (`.goty` is the same). A `.go` file is Go, and goty's syntax is an error in it.
   Both can be in one package and use each other. `x.gty` and a handwritten `x.go` cannot be in the same directory.
2. Use `goty` wherever you would use `go`: `goty run .`, `goty build ./...`, `goty test ./...`, `goty vet ./...`,
   `goty mod tidy`, `goty get`. It needs Go 1.27; to install it,
   `go install github.com/MARCROCK22/goty/cmd/goty@latest`. `go`, `gofmt` and the linters of Go do not see the `.gty`
   files: if they say that something is undefined, it may be in one.
3. After each change run the tests and `goty vet ./...`, which type-checks the tests too and finds wrong formats.
   `goty vet` can say only the first type error of a package: `goty build ./...` says more, and `goty test ./...` those
   of the tests too.
4. Finish with `goty fmt ./...`. It also writes the types that goty infers, so leave them out while you write:

   | You write | `goty fmt` leaves |
   |---|---|
   | `u => u.Name` | `(u User) string => u.Name` |
   | `Shape.Circle(r) => r * r` | `Shape.Circle(r float64) => r * r` |
   | `x := if c { 1 } else { 2 }`, `x := match …` | `var x int = if c { 1 } else { 2 }`, `var x T = match …` |
   | `Option.Some(1)`, `enum Level { … }` | `Option[int].Some(1)`, `enum Level int { … }` |

   Do not remove the types that it wrote. It neither adds nor removes imports. The snippets below are as somebody writes
   them, before `goty fmt`, which also opens the blocks of an `if` in one line.
5. Seven words are keywords in `.gty` files, and nothing can have them as a name, not even a field, a parameter or a
   package: `assert`, `enum`, `errdefer`, `in`, `is`, `match`, `use`. Import testify's assert with another name:
   `import check "github.com/stretchr/testify/assert"`. The usual one is `in`, for a scanner, a parameter or a field in
   the table of a test: call it `input`, also in the code that you convert.

## From Go to goty

| In Go | In goty |
|---|---|
| `if err != nil { return nil, err }` | `x := f()?` |
| `return fmt.Errorf("reading %s: %w", path, err)` | `x := f()? $"reading {path}"` |
| `return &ConfigError{path, err}` | `f()? err => &ConfigError{path, err}` |
| `defer f.Close()` after opening | `use f := os.Open(path)?` |
| a deferred function that looks at the named result `err` | `errdefer os.Remove(path)` |
| `errgroup`, or a `WaitGroup` with a slice of results | `go (a(), b())?` or `go(8) for _, x := range xs { … }?` |
| `var x T; if c { x = a } else { x = b }` | `x := if c { a } else { b }`, or `var x T = if …` if they have other types |
| a `switch` that assigns or returns in each case | `x := match v { … }`, `return match v { … }` |
| `switch v := v.(type)` | `match v { (n int) => …, _ => … }` |
| `if n, ok := v.(int); ok && n > 0` | `if v is (n int) && n > 0` |
| `errors.Is(err, io.EOF)`, `errors.As(err, &e)` | `err is io.EOF`, `err is (e *fs.PathError)`, or a `match err` |
| `v, err := f()` and then a `match err`, or an `if err != nil` whose two branches go on | `match f() { (v, nil) => …, (_, err) => … }` |
| `iota` constants with a `String` method | `enum Level { Debug, Info }` |
| an interface with a private method, and its structs | `enum Shape { Circle(r float64); Empty }` |
| a struct with a `Kind`, or with a value and an `Err`, of which only some are used | `enum Result { Done(size int64); Failed(err error) }` |
| `var ErrX = errors.New(…)` and error structs | `enum StoreError error { … }` |
| `if a != nil && a.B != nil { x = a.B.C }` | `x := a?.B?.C` |
| `v, ok := m[k]; if !ok { v = d }` | `v := m[k] ?? d` |
| `v, ok := m[k]; if !ok { return nil, &NotFoundError{k} }` | `v := m[k] ?? StoreError.NotFound(k)?` |
| `v, ok := m[k]; if !ok { panic("no " + k) }` | `v := m[k] ?? panic("no " + k)` |
| `if x == nil { x = v }` | `x ??= v` |
| `if _, ok := m[k]; ok`, `slices.Contains(xs, x)` | `if k in m`, `x in xs` |
| `*string` with `omitempty` to know whether a JSON has a field | `Name? string`, or `Name? *string` if it can be null |
| functional options, or a struct that fills in its zeros | default values of parameters or fields, and named arguments |
| `func(u User) string { return u.Name }` | `u => u.Name` |
| `fmt.Sprintf("%s has %d", name, n)` | `$"{name} has {n}"` |
| `strings.CutPrefix`, `Split` and `Atoi` to read a text | `match path { $"/users/{id int}" => …, _ => … }` |
| `db.Query("… id = ?", id)` | `db.Query($"… id = {id:?}")` |
| a raw string at the margin of the file | `"""`, with the indentation of the code |
| `if got != want { t.Fatalf(…) }` | `assert got == want` |
| `var _ http.Flusher = (*recorder)(nil)` | `@[implements: http.Flusher]` |

Keep Go for what it already says well: a plain `for`, an `if` or a `switch` over numbers or texts that only runs
statements (over an enum, an error or a type, a `match`), an `if err != nil` that does something other than return, a
goroutine that outlives the function, `errgroup.WithContext` if an error has to cancel the rest, `cmp.Or` for zero
values.

When you convert a package, what others use of it stays: its signatures, its exported errors and its `iota` constants.
Enums are for what is new or private. And `return n, err`, with an `n` that matters, is not a `?`, which returns zero
values.

## Errors

### `?` returns the error

```go
func load(path string) (*Config, error) {
	data := os.ReadFile(path)?                 // the error as it is
	cfg := parse(data)? $"parsing {path}"      // "parsing x: " before it, wrapped as with %w
	check(cfg)? err => &ConfigError{path, err} // the error that a function gives for it
	return cfg, nil
}
```

- The last result of the function has to be exactly `error`, or an [enum of errors](#enums-of-errors). The others get
  their zero values. It works in methods, function literals and lambdas, and returns from the innermost one. `main` has
  no error: call a `run() error` from it.
- `f()?` has the rest of the results: `x, y := f()?`, `g(f()?)`, `f()?.Name()`, `return f()? + 1, nil`. It can be a
  statement, which drops them: `f.Write(data)?`.
- After a value of type `error`, or of an enum of errors, too: `err?`, `rows.Err()? "reading rows"`, `(<-errs)?`. It has
  no value, so it is a statement, and goes neither after a `return` nor after a `??`. After a variant of an [enum of
  errors](#enums-of-errors) it always returns, so there it can be where a value goes.
- The last result of the call can have the type of an enum of errors too, `func parse(text string) (Line, ParseError)`.
  A pointer such as a `*MyError` is not enough: return it.
- The context can be any string or any `func(error) error`, runs only if there is an error, and takes all the rest of
  the expression: write `(open(path)? "opening").Name()`. If the function returns an enum of errors, it can only be a
  function that gives one of them.
- The context says what was being done: no "failed to" nor "error", and no colon or `%w`, which goty adds.
- `return f()` is still right when nothing is added. With a `?`, the `return` needs its `nil`: `return f()?, nil`, and
  for a lone error, `save(x)? "saving"` and then `return nil`. `if err := f(); err != nil { … }` is for handling the
  error.

### `use` closes, `errdefer` undoes

```go
func sizes(paths []string) (total int64, err error) {
	for _, path := range paths {
		use f := os.Open(path)? // closed at the end of each turn
		total += f.Stat()?.Size()
	}
	return total, nil
}

func Open(path string, header []byte) (*os.File, error) {
	f := os.Create(path)?
	errdefer f.Close() // only if Open returns an error
	f.Write(header)?
	return f, nil // open
}

func Save(path string, data []byte) error {
	part := path + ".part"
	errdefer os.Remove(part) // before the use: it runs after Close, and also if Close fails
	{
		use f := os.Create(part)?
		f.Write(data)?
	} // closed here, before the Rename
	return os.Rename(part, path)
}
```

- `use x := v` calls `x.Close()` at the end of its block, not of the function, and the error of `Close` is returned if
  there is no other. Use it for all that has a `Close` and ends with the block; for what the function returns or keeps,
  `errdefer x.Close()`. It declares one variable, which cannot change; for a parameter, with another name:
  `use c := conn`. The function has to return an `error` if `Close` does.
- In a block that is not the body of the function, no `defer`, `errdefer` or `recover` after a `use`.
- For what ends with another method (`mu.Unlock()`, `cancel()`, `tx.Rollback()`), `defer` or `errdefer`.
- `errdefer` is as a `defer`: its arguments are evaluated there, and it runs at the end of the function, the last one
  first. The last result of the function has to be exactly `error`, and not an enum of errors, as for a `use` whose
  `Close` returns an error. A panic is not one.

### Enums of errors

```go
// StoreError is what goes wrong in the store.
enum StoreError error {
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Query(sql string, err error)  = $"{sql:q}: {err:w}" // :w wraps it, for errors.Is and errors.As
	Closed                        = "the store is closed"
}

func status(err error) int {
	return match err {
		nil                      => 200,
		StoreError.NotFound      => 404, // whatever its data are
		context.DeadlineExceeded => 504, // errors.Is
		(e *fs.PathError)        => if e.Op == "open" { 403 } else { 500 }, // errors.As
		_                        => 500,
	}
}
```

- Prefer them to sentinel variables and to structs with an `Error` method when the callers tell the errors of a package
  apart.
- **Where a value goes, a variant with a `?` returns it from the function**, with the zero values, and with a context if
  it has one:

  ```go
  item := s.items[id] ?? StoreError.NotFound("item", id)?
  price := match kind {
  	"book" => 10,
  	"pen"  => 2,
  	_      => StoreError.NotFound(kind, id)? "pricing",
  }
  half := if n%2 == 0 { n / 2 } else { StoreError.Closed? }
  ```

- **The last result of a function can be the enum**, which says all the errors that it has: then a `match` on one needs
  no `_`. In that function, a `?` is for the errors of the enum, and any other needs a function that says which one it
  is. A context that is a string is an error there:

  ```go
  func (e Env) Int(name string) (int, EnvError) {
  	text := e.Text(name)? // its error is an EnvError
  	return strconv.Atoi(text)? err => EnvError.Bad(name, err), nil
  }

  port := env.Int("PORT") ?? 8080 // the left of a ?? can be a call of one
  ```

  Return `error` if the function gives those of others as they are, if it has a context to add, or if its type is the
  one of an interface or of a `func() error` that somebody asks for.
- Alone on its line, a `return` is clearer: `if s.closed { return Item{}, StoreError.Closed }`. The `?` is for the right
  of a `??`, for an arm or a branch, and to leave the function from the block of an arm that has a value.
- For an error that nobody looks for, `errors.New($"no file has {word:q}")`, and
  `errors.New($"reading {path}: {err:w}")` to wrap one. There is no need for `fmt.Errorf`.

## Values

### `if` is an expression

```go
name := if len(os.Args) > 1 { os.Args[1] } else { "world" }
port := if p, err := strconv.Atoi(text); err == nil { p } else { 8080 }
size := if n > 1e6 { "big" } else if n > 1e3 { "medium" } else { "small" }
fmt.Println(if done { "done" } else { $"{n} left" })
```

- `else` is mandatory, and each branch has one expression, with one value. There is no `c ? a : b`.
- At the beginning of a statement, `if` is the statement of Go: write `return if c { a } else { b }`, and not an `if`
  alone as the last line of a function.
- The branches have one type: that of the place where the value goes, or else the first that all of them can have.

### What can be missing: `?.`, `??`, `??=`

```go
city := user?.Address?.City         // "" if user or its address is nil
name := user?.Name ?? "nobody"      // if user is nil
port := config.Port ?? 8080         // Port is a *int, and port an int
count := stock["milk"] ?? -1        // no such key
number := strconv.Atoi(text) ?? 0   // the error is lost on purpose
home := os.LookupEnv("HOME") ?? "/" // if it is not set: an empty one stays
defer file?.Close()                 // nothing if file is nil

opts ??= &Options{}
opts.Log ??= slog.Default()
opts.Headers ??= map[string]string{}
opts.Headers["User-Agent"] ??= "goty"
opts.Retries ??= new(3)             // a *int: its type does not change
```

- After a nil, `?.` skips the rest of the operand: `user?.Address.City` is safe for a nil `user`, not for a nil
  `Address`. It is a value: nothing can be assigned to `user?.Name`.
- The left of a `??` is something that can be nil, an operand with `?.`, a key of a map, a call with a value and an
  `error`, an enum of errors or a `bool`, or a [field that can be absent](#fields-that-can-be-absent). A nil in a map, or from a call, is
  missing too. **A zero value is not**: for `""` or `0`, `cmp.Or(name, "nobody")`, and
  `cmp.Or(os.Getenv("APP_FILE"), "app.json")` for a variable that can be empty.
- `??` hides the error of a call. If it matters, use `?`. To return an error of yours for what is missing, a variant of
  an [enum of errors](#enums-of-errors) on the right: `users[id] ?? StoreError.NotFound("user", id)?`. For what is
  missing only if the program is wrong, a panic: `handlers[name] ?? panic($"no handler {name:q}")`. Both can be a branch
  of an `if` and an arm of a `match` too, if another one has a value.
- `??` goes before the comparisons and after `+`: `user?.Age ?? 0 >= 18` is right without parentheses, but
  `(stock["milk"] ?? 0) + 1` needs them, or the `+ 1` is only for the 0. The right side runs only if it is necessary,
  and can have a `?`: `c.users[id] ??= c.fetch(id)?`.

### `is` and `in`

```go
if shape is Shape.Circle(r) && r > 10 { fmt.Println("a big circle of", r) }
if !(state is State.Done || state is State.Failed) { wait() }
if v is string || v is []byte { fmt.Println("a text") } // v is an any
if v is (n int) && n > 0 { fmt.Println(n) }             // with a name for the value
if err is io.EOF { return nil }                         // errors.Is
if err is *fs.PathError{Path: path} { create(path)? }   // errors.As, and its fields
if args is ["add", name, ...] { add(name) }
if header is $"{key}: {value}" { headers[key] = value }
for list is List.Node(value, next) { sum += value; list = next }

if role in []string{"admin", "owner"} && !(name in banned) { enter() }
known := name in ages // the keys of a map
```

- `is` takes the [patterns of `match`](#match). The variables of the pattern are only where it is true: after the `&&`,
  and in the block. Never in the `else`, after an `||`, out of a `!`, nor in the lines after it. Those of an `assert`
  are not in its message nor after it. So there is no `if !(line is $"{k}={v}") { return err }` that goes on with `k`:
  the work goes in the block, and the error after it.
- Use `is` to ask about one case, and `match` for more. To compare with `nil`, a number or a variable, `==`. An error is
  compared with `is`, as `errors.Is` does: `err is io.EOF`, `err is (errClosed)` if the name is in lower case. It takes
  an error that wraps it too, and `==` does not: when you convert a loop that reads until `err == io.EOF`, leave its
  `==`.
- `in` is for maps, slices and arrays. For a string, `strings.Contains`. A list needs its type: `x in []int{1, 2}`.
- Both have the precedence of `==`, so a negation needs parentheses: `!(x in xs)`, `!(v is int)`.

## At the same time: `go (…)` and `go for`

```go
user, orders := go (api.User(ctx, id), api.Orders(ctx, id))? $"loading {id}"

users := go for _, id := range ids { api.User(ctx, id) }?

thumbs := go(8) for i, url := range urls { // 8 at the same time at most
	use body := http.Get(url)?.Body
	img, _ := image.Decode(body)? $"decoding {url}"
	return resize(img, $"{i:04d}.png")
}? $"{len(urls)} thumbnails"
```

- Both wait for all and have the values in the order of the source or of the list. The `?` after them returns the first
  error in that order. An error does not stop those that are running, nor cancels their `ctx`: if it has to, use
  `errgroup.WithContext`. With a limit, or over a channel or an iterator, no other element starts after it.
- `go (…)` takes two calls or more. `go for` takes a loop with `range`, and its body is an expression, or a block whose
  `return` gives the value of the element. Without a `return`, it is only for what it does:
  `go(8) for _, path := range paths { upload(path)? }?`. A `?` in the body ends only that element, so **a body that can
  fail needs the `?` after the `}` too**, or `values, err := go for …`.
- `defer`, `errdefer` and `use` in the body are for the element. There is no `break`.
- The body cannot assign to a variable from out of it, which would be a data race: return the value. `list[i] = v` is
  right. A map needs a mutex.
- Set a limit, `go(8) for` or `go(limit) for`, when the list can be long or each element uses a connection, a file or a
  lot of memory.
- To have all the errors, and not only the first one, each element returns a value that has its error inside, such as an
  enum `Result { Done(size int64); Failed(err error) }`.

## Functions

### Default values and names of arguments

```go
func Connect(host string, port int = 80, wait time.Duration = 5*time.Second) (*Conn, error) {
	return dial($"{host}:{port}", wait)
}

func open() {
	Connect("localhost")
	Connect("localhost", 8080)
	Connect("localhost", wait: time.Minute) // port 80
	strings.Replace("a b", old: "a", new: "b", n: 1)
	retry(times: 3, () => ping())
}
```

- A default value is a constant or `nil`, only in declared functions and methods, and for the last parameters.
- Names work in the calls of all functions and methods that have a declaration, also those of Go files and of the
  standard library. Not for a function in a variable, a method of an interface, `...` parameters or built-in functions.
- Name the arguments whose meaning is not clear in the call: booleans, numbers, several strings in a row.
- `.go` files give all the arguments, without names.

### Lambdas

```go
slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
names := Map(users, u => u.Name) // a function of yours: goty has no library
http.HandleFunc("/health", (w, _) => {
	w.WriteHeader(http.StatusOK)
})
double := (x int) => x * 2 // nothing else says the type
defer () => { log.Println("bye") }()
```

- One parameter needs no parentheses, none is `() =>`, and the body is an expression or a block with `return`.
- All the parameters of the function type have to be there: `_` for those that are not necessary.
- In a variable, the parameters need types, and so do the results if the body has a `?`:
  `load := (path string) (int, error) => { … }`. Several results need a block, `n => { return n, nil }`, unless one call
  gives them all: `w => strconv.Atoi(w)`.
- A `?` in a lambda returns from the lambda, whose type has to have an `error`, or an enum of errors:
  `g.Go(() => { upload(f)?; return nil })`.

## Structs

### Required fields and default values

```go
type Server struct {
	Host string        `json:"host"` @[required]
	Port int           = 8080
	Wait time.Duration = 30 * time.Second
}

var local = Server{Host: "localhost"} // port 8080, waits for 30 seconds
```

- The order is default value, tag, attributes. A field is required or has a default value, never both. The value is a
  constant, such as `Level.Info`, or `nil`: not a map nor a call.
- They are for composite literals in `.gty` files, also those of other packages. `var s Server`, `new(Server)`,
  `json.Unmarshal` and `.go` files give zero values: to read a JSON over the default values, begin with a literal.
- `Server{}` is an error, also next to an error: instead of `return Server{}, err`, write `err?`, or name the results.
- The fields of an embedded struct count too, and the literal can have them as its own: `User{ID: "a", Name: "Ann"}`.

### Fields that can be absent

```go
type UserPatch struct {
	Name?  string  `json:"name"`  // can be absent, but not null
	Email? *string `json:"email"` // can be absent, null, or a text
}

func (u *User) apply(p UserPatch) {
	if p is UserPatch{Name: name} { u.Name = name }
	if p is UserPatch{Email: email} { u.Email = email } // it is there, and can be nil
	u.Nick = p.Name ?? "nobody"
	p.Email = nil // it is there now
}
```

- Use them where "not there" is not the same as zero or null, such as the body of a `PATCH`. They need no `omitempty`.
- `p.Name` alone is an error: read it with a pattern, or with `??` and `??=` if its type cannot be nil.
  `UserPatch{Email: _}` only asks whether it is there, and `UserPatch{Email: nil}` whether it is null. A `match` needs a
  `_` for when it is absent.
- Only fields of structs can have the `?`: not parameters nor the data of an enum. They cannot be required nor have a
  default value. Nothing makes one absent again, nor copies it alone to another struct: copy the whole struct, or write
  a new one. For a value that comes and goes in the program, use a pointer.
- `encoding/json` knows them. Any other library that uses reflection, and `fmt`, sees a struct with `Set` and `Value`.

### Interfaces and literals

```go
@[implements: http.ResponseWriter, http.Flusher]
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) Flush() { http.NewResponseController(r.ResponseWriter).Flush() }

func isOrigin(p Point) bool {
	if p == Point{0, 0} { return true } // no parentheses around the literal
	return false
}
```

- Write `@[implements: …]` on a type that others use only through an interface. It can be on an enum too, as its last
  attribute: `@[json, implements: fmt.Stringer]`.

## Enums

```go
enum Level { Debug, Info, Warn, Error } // integers, with a String method

enum Opcode uint8 { Nop = 0x90; Ret = 0xc3 }

@[json, sql]
enum Status {
	Paid @[json: "paid"]
	Sent @[json: "sent", sql: "on its way"]
}

@[flag, json]
enum Perm uint8 { Read, Write, Exec } // 1, 2, 4: Perm.Read | Perm.Write, p.Has(Perm.Read)

// A Shape is a figure.
enum Shape {
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

func (s Shape) Area() float64 {
	return match s {
		Shape.Circle(r)  => math.Pi * r * r,
		Shape.Rect(w, h) => w * h,
		Shape.Empty      => 0,
	}
}

enum Option[T any] { Some(value T); None }
```

- A variant always goes with its enum: `Level.Warn`, `Shape.Circle(2)`, `Shape.Rect(w: 1, h: 2)`, `Shape.Empty` without
  parentheses, `Option.Some(3)`, `Option[int].None` where nothing else says the type.
- **Make a value that is one of several things an enum with data**, and not a struct with fields that only some of them
  use.
- Without data, an enum is an integer type and its variants are constants. Their values are 0, 1, 2…, or all of them
  have one written. Its `String` gives the name of the variant, `Paid`, also with `@[json: "paid"]`, unless you declare
  another one, and `MarshalText` gives `paid`.
- With data, it is an interface. A variant is not a type: read its data with `match` or `is`. The data can be of the
  enum itself, without a pointer: `enum Expr { Num(n int); Add(x, y Expr) }`. The receiver of its methods is not a
  pointer. It has no `String`, and prints only the data, `{2}`: write one with a `match` if somebody sees it.
- The zero value of an enum with data is `nil`, which is none of its variants: a `match` with only the variants panics
  with it. Make the fields of such a type `@[required]`.
- An enum without data can have a number that is none of its variants: `Level(7)`, from a conversion, or from a JSON or
  a database without `@[json]` or `@[sql]`; and 0, if no variant has that value, in a `var`, a field that nobody fills
  in or a JSON that lacks it, also with `@[json]`. A `match` with only the variants panics with it too: there, add a
  `_`.
- `json`, `sql` and `flag` are only for enums without data: `json` writes the names and not the numbers, `sql` does it
  in a database (not with `flag`), and `flag` makes each variant a bit. A name that does not exist is an error when it
  is read. For a column that can be null, `sql.Null[Status]` or `*Status`. To read the name in a text,
  `if text is $"{s Status}"` or `flag.TextVar`, with `json`.
- With `flag`, `p is Perm.Read` compares the whole value: ask with `p.Has(Perm.Read)`. A variant can have the bits of
  others: `All = Perm.Read | Perm.Write`.
- Enums are declared out of functions, their variants begin with an upper case letter, and all their data have names.
  There is no list of the variants of one.

### An enum with data in JSON

`json.Marshal` writes its data without the variant, `{"R":2}`, with no error, and nothing can read it. A struct with
fields that can be absent goes between the enum and the JSON:

```go
type eventJSON struct { // {"type": "push", "repo": "x"}
	Type? Kind   `json:"type"` // an enum with @[json]
	Repo? string `json:"repo"`
	Text? string `json:"text"`
}

func (e Event) MarshalJSON() ([]byte, error) {
	return json.Marshal(match e {
		Event.Push(repo)    => eventJSON{Type: Kind.Push, Repo: repo},
		Event.Comment(text) => eventJSON{Type: Kind.Comment, Text: text},
	})
}

func (j eventJSON) event() (Event, error) {
	match j {
		eventJSON{Type: Kind.Push, Repo: repo}    => { return Event.Push(repo), nil },
		eventJSON{Type: Kind.Comment, Text: text} => { return Event.Comment(text), nil },
		_                                         => { return nil, errors.New("an event of no known type") },
	}
}
```

- Without the `?` of `Type`, a JSON that lacks it would be the first variant.
- The enum cannot have an `UnmarshalJSON`, whose receiver is a pointer: decode an `eventJSON`, and call its `event`.

## `match`

```go
reply := match event {
	Event.Key("q", _), Event.Quit         => "bye",
	Event.Key(key, true) if key != "ctrl" => $"ctrl+{key}",
	Event.Click(Option.Some(shape)) => {
		n := count(shape)?      // the ? returns from the function
		if n == 0 { return "" } // and return gives the value of the arm
		return $"{n} here"
	},
	_ => "",
}

match event { // as a statement
	Event.Quit      => { return nil },
	Event.Key(_, _) => keys++,
	Event.Click(_)  => {},
}
```

- An arm is `patterns [if guard] => expression`, a block, or a statement such as `n++`. `return`, `:=` and the like go
  in a block. Between arms, a line break or a comma. Nothing falls through.
- It has to be exhaustive. For an enum, write all the variants and no `_`: then a new variant is an error in each
  `match` that lacks it. Add `_` only where all the others really are the same. Numbers, texts, errors, interfaces and
  enums with `@[flag]` need it.
- In a `match` with a value, `return` in a block gives the value of the arm, and nothing leaves the function or the loop
  around but a `?` or a panic. In one that is a statement, `return`, `break` and `continue` are those of the function
  and the loop.
- So when an arm fails, it is a variant of an enum of errors with a `?`, `_ => ParseError.Token(t)?`, or a call that
  returns a value and an error, `_ => read(t)?`. For an `errors.New`, write a statement whose arms return:
  `Token.Number(n) => { return n, nil }`, `_ => { return 0, errors.New("…") }`.
- A lower-case name in a pattern is a new variable for any value, unless it is a constant, which is compared. To compare
  with a variable, a guard: `n if n == max`.

| Pattern | Takes |
|---|---|
| `1`, `"a"`, `'x'`, `nil`, `http.MethodGet` | that constant |
| `_`, `x` | any value |
| `Shape.Circle(r)`, `Shape.Circle` whatever its data are, `Event.Click(Option.Some(Shape.Rect(w, _)))` | a variant, at any depth |
| `(State.Idle, _)` in `match (state, event)`, `("GET", ["users", $"{id int}"])` in `match (method, parts)` | several values at once |
| `(n, nil)`, `(_, err)` in `match strconv.Atoi(text)`, `(name, value, true)` in `match strings.Cut(line, "=")` | all the results of a call |
| `[]`, `[x]`, `["add", name, ...tags]`, `[first, ...]`, `[..., last]` | a slice, or an array if the `...` has no name |
| `Order{Paid: true, Customer: Customer{Name: name}}` | a struct with those fields, or a pointer to one that is not nil |
| `$"/users/{id int}"`, `$"{name}: {value}"` | a text with that form |
| `io.EOF`, `(e *fs.PathError)`, `*fs.PathError` alone, `*fs.PathError{Op: "open"}`, `StoreError.NotFound(_, id)`, `StoreError` | an error, with `errors.Is` or `errors.As` |
| `(n int)`, `int, int64`, `(s fmt.Stringer)`, `User{Age: 30}`, `*User{Name: name}` | the type of a value in an `any` or another interface |

- Match on the call itself, not on variables declared for it: `match store.Find(id) { (item, nil) => …, (_, StoreError.NotFound(id)) => …, (_, err) => … }`.
  After a `?`, the patterns are for the results before the error, and with one there are no parentheses:
  `match strconv.Atoi(text)? { 0 => … }`. It works with `go (f(), g())` too, and with a `go for`. `m[k]`,
  `<-ch` and `v.(T)` are one value: declare `v, ok := m[k]` before.
- For a `*User`, the pattern has no `*`: `User{Name: name}`, and `nil` is another arm. The `*` is only for a pointer
  that is in an interface.
- Several patterns share an arm if they have the same variables: `Shape.Circle(x), Shape.Square(x) => 2 * x`. A pointer has
  no type there, `Node.Left(p), Node.Right(p)`: `p *Tree` would be a product.
- In an error, a variable whose name begins with a lower-case letter goes in parentheses, or it would be a new one:
  `(errClosed)`. A type in lower case needs a name or a `_`: `(u user)`, `(_ user)`. Inside another pattern, a type has
  no parentheses: `Result.Failed(e *fs.PathError)`, `(_, e *fs.PathError)`.
- A variable in a text is a `string`, or has the type after its name: integers, floats, `bool`, `time.Duration`, enums
  with `@[json]` and types with `UnmarshalText`. If it cannot be read, the pattern does not match. Two values need some
  text between them.
- Each variable takes the text up to the first place where what follows it in the pattern is. It can be empty, and the
  last one takes all the rest, up to the text that ends the pattern: `$"[{t}]"` takes all of `[a]b]`, and
  `$"/users/{id}"` takes `/users/` and `/users/7/posts` too. Give it a type, put the longer pattern before it, or match
  on `strings.Split(path, "/")`. `{_ int}` only checks it.

## Strings

```go
fmt.Println($"{name} is {age:3d} years old, {ratio:.1f}% {{of all}}")
log.Print($"loaded {len(users)} users")
return errors.New($"reading {path}: {err:w}")
```

- `$"{x}"` is `%v`. The format goes after a colon without the `%`: `{x:q}`, `{x:+v}`, `{x:08.3f}`, `{name:-10s}`. A
  brace is `{{` or `}}`, also those of a JSON: `` $`{{"id": {id}}}` ``. Any expression can be inside, also with quotes:
  `$"{m["a"]}"`.
- `` $`…` `` and `$"""` have values too. Without values, use a string of Go, which can be a constant.
- Prefer `fmt.Println($"…")` to `Printf`, `errors.New($"…")` to `fmt.Errorf`, and `t.Error($"…")` to `t.Errorf`. Leave
  `log/slog` with its pairs of keys and values.

Texts of several lines go between `"""`, without the indentation that all the lines have and without escapes:

```go
const usage = """
	usage: tool [flags]

	  -v   say more
	"""
```

It begins on the line after the first `"""`. With the last `"""` on a line of its own, the text ends in a line break.

### SQL

```go
use rows := db.QueryContext(ctx, $"""
	select {columns} from orders
	where customer = {f.Customer:?} and total > {f.Min:?}
	order by {order:s}
	limit {f.Size:?}
	""")?
```

- `{x:?}` makes `x` an argument of the query, and `{x:$}` does it for Postgres, with `$1`, `$2`… **Never** put a value
  from outside in the text. A plain `{x}` is an error, unless it is a constant such as a list of columns.
- `{order:s}` writes it in the text, on purpose. Only for names of tables, columns or an `order by` that the program
  chose from its own list.
- The string has to be the argument itself, of a parameter called `query` or `sql` that comes before a last `...any`:
  those of `database/sql`, pgx and your own. Not a variable made before the call.
- For a `like`, `'%' || {name:?} || '%'` (in MySQL, `concat('%', {name:?}, '%')`), never a value inside the quotes. For
  a list in Postgres, `= any({ids:$})`. In the others, `in ({marks:s})`, where `marks` is `?, ?, ?`, and the values
  after the query as an `[]any`, `args...`. Such a query has no `{x:?}`: it is one or the other.
- An optional filter stays in the query. With a pointer, `({f.Name:?} is null or name = {f.Name:?})`, and in Postgres
  `({f.Name:$}::text is null or …)`. With a `string`, whose zero value is not a null,
  `({f.City:?} = '' or city = {f.City:?})`.

## Tests

```go
func TestParse(t *testing.T) {
	shape, err := Parse("circle 2")
	assert err == nil
	assert shape is Shape.Circle(r) && r == 2, "the radius"
	for _, c := range []struct{ text string; want int = -1 }{{text: "x"}, {"7", 7}} {
		assert number(c.text) == c.want, $"number({c.text:q})"
	}
}
```

- `assert cond` or `assert cond, message` ends the test and shows the condition with the values of its operands, so
  write the comparison in it and no message that repeats them. For slices, maps and structs that have them,
  `assert slices.Equal(got, want)`, `maps.Equal` or `reflect.DeepEqual`. It is only for files such as `x_test.gty`.
- It finds the `t`, `b`, `f` or `testing.TB` of the function around. In your helpers, take a `t testing.TB` and call
  `t.Helper()`.
- For checks that must not end the test, `t.Error($"…")`. In the body of a `go for`, an `assert` ends only its element.

## With Go, and to publish

- For a `.go` file, `Level.Warn` is `LevelWarn`, `Shape.Circle(2)` is `ShapeCircle{R: 2}`, `Option.Some(3)` is
  `OptionSome[int]{Value: 3}`, a variant without data is `ShapeEmpty{}`, and a field `Name? string` is
  `Field[string]{Set: true, Value: "Ann"}`. In `.gty` files those names do not exist.
- `goty export ./...` writes the `.go` file of each `.gty` one. A library, or a program that others get with
  `go install`, publishes both, because `go` does not know the second: run it before each tag, and
  `goty export -check ./...` in CI. Never edit what it wrote. While the `.go` files are not up to date, `goty vet` says
  so and exits with 1.
- `goty export -o dist` makes a copy of the module that `go` builds without goty.
- `//go:generate` goes in a `.go` file: `go generate` does not read the others.
- [sqlc](https://sqlc.dev) takes enums with `@[sql]` as the types of columns, with its `overrides`.

## Common mistakes

| Wrong | Right |
|---|---|
| `Circle(2)`, `ShapeCircle{R: 2}`, `Shape.Empty()` | `Shape.Circle(2)`, `Shape.Empty` |
| `case Shape.Circle(r):` | `Shape.Circle(r) =>`, in a `match` |
| `Level.Info \| Level.Warn =>`, which compiles and is one number | `Level.Info, Level.Warn =>` |
| `1..9 =>`, `>= 5 =>`, `match { n > 9 => … }` | `n if n >= 5 =>`, or an `if` with `else if` |
| `1 => return a`, in a `match` | `1 => a` if it has a value, `1 => { return a }` if not |
| `_ => errors.New("…")?` in a `match` with a value, `m[k] ?? errors.New("…")?` | a variant of an enum of errors: `_ => ParseError.Token(t)?`, `m[k] ?? StoreError.NotFound(k)?`; or a statement whose arms return, and `v, ok := m[k]` with an `if !ok` |
| `!x is Shape.Circle`, `!name in m` | `!(x is Shape.Circle)`, `!(name in m)` |
| `x in [1, 2]`, `for x in xs` | `x in []int{1, 2}`, `for _, x := range xs` |
| `v is n int` | `v is (n int)` |
| `x is nil`, `n is 3` | `x == nil`, `n == 3` |
| `v.(string) ?? ""` | `if v is (s string) { s } else { "" }` |
| `name ?? "nobody"`, with a `string` | `cmp.Or(name, "nobody")` |
| `m[k] ?? 0 + n` | `(m[k] ?? 0) + n` |
| `f()? "failed: %w"`, `f()? fmt.Sprintf(…)` | `f()? $"reading {path}"` |
| `open(path)? "opening".Name()` | `(open(path)? "opening").Name()` |
| `return save(x)? "saving"` | `save(x)? "saving"`, and then `return nil` |
| `return match n { 1 => a(), _ => b() }`, if they return a value and an error | `return match n { 1 => a()?, _ => b()? }, nil` |
| `f()?` in `main`, or where no `error` is returned | a `run() error` that `main` calls |
| `os.Open(path)?` or `find(id)? "getting"` in a `func … (T, StoreError)` | `os.Open(path)? err => StoreError.Open(path, err)`, or `error` as its last result |
| `{x:%d}`, `{x:.2}` for two decimals | `{x:d}`, `{x:.2f}` |
| `fmt.Println($"{err:w}")` | `:w` only in `errors.New(…)` and in the messages of an enum of errors |
| `x => return x + 1`, `x => total += x` | `x => x + 1`, `x => { total += x }` |

## All together

A whole program, as `goty fmt` leaves it:

```go
// Orders says what some orders cost.
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// A Discount is what a customer pays less.
enum Discount {
	Percent(n int)
	Fixed(cents int)
	None
}

@[json]
enum Status int {
	Open @[json: "open"]
	Paid @[json: "paid"]
}

enum OrderError error {
	BadCoupon(id int, coupon string) = $"order {id}: what is the coupon {coupon:q}?"
}

type Order struct {
	ID      int    `json:"id"`
	Cents   int    `json:"cents"`
	Status  Status `json:"status"`
	Coupon? string `json:"coupon"`
}

// discount reads the coupon: "-10%" is a part of the price, and "-5" some euros.
func (o Order) discount() (Discount, error) {
	return match o.Coupon ?? "" {
		""              => Discount.None,
		$"-{n int}%"    => Discount.Percent(n),
		$"-{n int}"     => Discount.Fixed(n * 100),
		(coupon string) => OrderError.BadCoupon(o.ID, coupon)?,
	}, nil
}

func (o Order) total() (int, error) {
	return match o.discount()? {
		Discount.Percent(n int)   => o.Cents * (100 - n) / 100,
		Discount.Fixed(cents int) => max(o.Cents-cents, 0),
		Discount.None             => o.Cents,
	}, nil
}

func run(path string) error {
	var orders []Order
	json.Unmarshal(os.ReadFile(path)?, &orders)? $"parsing {path}"
	for _, o := range orders {
		if o.Status is Status.Paid {
			continue
		}
		total := o.total()?
		fmt.Println($"order {o.ID}: {float64(total) / 100:.2f}")
	}
	return nil
}

func main() {
	if err := run(if len(os.Args) > 1 { os.Args[1] } else { "orders.json" }); err != nil {
		fmt.Fprintln(os.Stderr, "orders:", err)
		os.Exit(1)
	}
}
```
