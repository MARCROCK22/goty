<img src="editors/vscode/icons/goty.svg" width="96" alt="The logo of goty: a g in two colors">

# goty

goty is Go with some more syntax, and a drop-in replacement for the `go` command
that understands it. Go code is goty code and means the same, but for seven words that are
keywords in goty and cannot be names there: `assert`, `enum`, `errdefer`, `in`, `is`, `match`
and `use`. What is new goes in `.gty` files (or `.goty`, which is the same), which live next to
`.go` files in the same packages, where those words are still names:

```go
// main.gty
package main

import (
	"fmt"
	"os"
)

func main() {
	name := if len(os.Args) > 1 { os.Args[1] } else { "world" }
	fmt.Println("Hello,", name)
}
```

```sh
go install github.com/MARCROCK22/goty/cmd/goty@latest
```

It needs Go 1.27. [The installation guide](docs/install.md) goes step by step, with the
extension for VS Code and the programs already built.

```sh
goty run main.gty
goty build ./...
goty test -cover ./...
goty fmt ./...       # formats the .go and .gty files
goty export ./...    # writes the .go files to publish a library
goty export -o dist  # makes a copy of the module that go builds without goty
goty mod tidy        # sees the imports of the .gty files
goty env GOPATH      # commands that load no packages go straight to go
```

goty's own syntax, so far:

- **`if` as an expression**: `x := if c { a } else { b }`, with `else if`, in any
  place where Go takes a value.
- **`?` to return errors**: `data := os.ReadFile(path)?` returns the error from
  the function, if there is one, `parse(data)? "parsing " + path` puts a
  context before it, and `check(cfg)? err => &ConfigError{path, err}` returns the error
  that a function gives for it. It can come after an error in a variable or from a channel
  too: `err?`, `(<-errs)? "waiting"`.

- **`errdefer`**, a `defer` that only happens if the function returns an error:

  ```go
	f := os.Create(path)?
	errdefer f.Close()
	f.Write(data)?
	return f, nil // open
  ```

- **`use`**, a variable that is closed at the end of its block, such as each turn of a loop,
  and not at the end of the function. The error of `Close` is not lost:

  ```go
	for _, path := range paths {
		use f := os.Open(path)?
		if f.Stat()?.Size() == 0 { continue }
		io.Copy(out, f)?
	}
  ```

- **`go (...)` for several calls at the same time**, which waits for all of them and has their
  results. With a `?`, it returns the first error in the order of the source:

  ```go
	user, orders := go (api.User(ctx, id), api.Orders(ctx, id))? $"loading {id}"
  ```

- **`go for` for all the elements of a list at the same time**, or only so many of them, with their
  values in the order of the list. A `?` in the body ends its element, and the one after it returns the
  first error. To change a variable from out of the body, which would be a data race, does not
  compile:

  ```go
	users := go for _, id := range ids { api.User(ctx, id) }?
	thumbs := go(8) for i, url := range urls { // 8 at the same time at most
		use body := http.Get(url)?.Body
		img, _ := image.Decode(body)? $"decoding {url}"
		return resize(img, $"{i:04d}.png")
	}? $"{len(urls)} thumbnails"
  ```

- **`?.` and `??` for what can be missing**: `user?.Address?.City` is `""` if `user` or its
  address is nil, instead of a panic, and `a ?? b` is `b` if there is nothing in `a`: a nil,
  a key that is not in a map, or a call that returns an error, or a false after its value.

  ```go
	name := user?.Name ?? "nobody"
	port := config.Port ?? 8080 // Port is a *int, and port an int
	count := stock["milk"] ?? -1
	number := strconv.Atoi(text) ?? 0
	home := os.LookupEnv("HOME") ?? "/"
	handle := handlers[name] ?? panic($"no handler {name:q}")
  ```

  `a ??= b` gives `a` a value only if it has none, and the right runs only then:

  ```go
	opts ??= &Options{}
	opts.Log ??= slog.Default()
	opts.Headers["User-Agent"] ??= "goty" // if the map does not have the key
	c.users[id] ??= c.fetch(id)?
  ```

- **Default values of parameters**, constants or `nil`, for the last arguments of a call:

  ```go
	func Connect(host string, port int = 80, wait time.Duration = 5*time.Second) *Conn { ... }

	Connect("localhost")
	Connect("localhost", 8080)
  ```

- **Names of arguments**, in the calls of any function or method that has a declaration, in Go
  too, and for the data of a variant:

  ```go
	Connect("localhost", wait: time.Minute) // port 80
	strings.Replace(text, old: "a", new: "b", n: 1)
	Shape.Rect(w: 1, h: 2)
	retry(times: 3, () => save(file))
  ```

- **Required fields** and **default values of fields**, for the literals of a struct:

  ```go
	type Server struct {
		Host string        @[required]
		Port int           = 8080
		Wait time.Duration = 30 * time.Second
	}

	Server{Host: "localhost"} // port 8080, waits for 30 seconds
	Server{Port: 80}          // an error: Host is missing
  ```

- **Fields that can be absent**, with a `?`, which is not the same as being nil. It tells apart a JSON
  without the field from one with a null, as the body of a `PATCH` needs, and the field cannot be read
  without asking for it:

  ```go
	type UserPatch struct {
		Name?  string  `json:"name"`  // can be absent, but not null
		Email? *string `json:"email"` // can be absent, null, or a text
	}

	if patch is UserPatch{Email: email} { // only if it is there, and it can be nil
		user.Email = email
	}
	name := patch.Name ?? "nobody"
	patch.Email = nil // it is there now
  ```

  `encoding/json` knows them. For any other library that uses reflection, such as a validator, each one is a
  struct: [the specification](docs/spec.md#fields-that-can-be-absent) says how to tell the one of gin.

- **Enums**, with data or without, and **`match`**, which checks that no variant is
  missing:

  ```go
	enum Shape { Circle(r float64); Rect(w, h float64); Empty }

	var area float64 = match shape {
		Shape.Circle(r float64) => math.Pi * r * r,
		Shape.Rect(w, h float64) => {
			if w < 0 || h < 0 {
				return 0 // the value of the arm
			}
			return w * h
		},
		Shape.Empty => 0,
	}
  ```

  The data of a variant can have patterns too, with as many levels as necessary, and
  `match` still knows what is missing:

  ```go
	match event {
		Event.Key("q", _), Event.Quit                     => os.Exit(0),
		Event.Click(Option.Some(Shape.Circle(r float64))) => fmt.Println("a circle of", r),
		Event.Click(_), Event.Key(_, _)                   => {},
	}
  ```

  An arm can be a statement too, such as `Event.Tick => ticks++` or `_ => { return nil }`. And it can have
  several patterns, also with variables if all of them have the same ones:
  `Shape.Circle(r), Shape.Square(r) => 2 * r`.

  It can look at several values at once, with a pattern for each one:

  ```go
	next := match (state, event) {
		(State.Idle, Event.Start)   => State.Running,
		(State.Running, Event.Stop) => State.Idle,
		(s State, _)                => s,
	}
  ```

  Or at all the results of a call:

  ```go
	port := match strconv.Atoi(text) {
		(n, nil) if n > 0 => n,
		(_, nil)          => 80,
		(_, err)          => fail(err),
	}
  ```

  And at the elements of a slice and the fields of a struct. A match that has all the lengths
  needs no arm for the rest:

  ```go
	reply := match strings.Fields(line) {
		["add", name, ...tags] => add(name, tags)?,
		["list"], []           => list(),
		[other, ...]           => $"what is {other}?",
	}

	label := match order {
		Order{Items: []} => "empty",
		Order{Status: Status.Paid(total), Customer: Customer{VIP: true}} => gift(total),
		Order{ID: id} => $"order {id}",
	}
  ```

  On an error, the patterns are what `errors.Is` and `errors.As` look for in it:

  ```go
	match err {
		nil                                   => fmt.Println("done"),
		fs.ErrNotExist                        => create(name),
		*fs.PathError{Op: "open", Path: path} => fmt.Println("cannot open", path),
		(e *fs.PathError)                     => fmt.Println("cannot", e.Op, e.Path),
		_                                     => log.Fatal(err),
	}
  ```

  On a value of another interface, such as `any`, a type asks whether the value has it, as in a
  type switch, alone or with a variable:

  ```go
	text := match v {
		nil              => "nothing",
		(n int) if n < 0 => "a negative number",
		(s string)       => s,
		(s fmt.Stringer) => s.String(),
		[]any, []string  => "a list",
		_                => fmt.Sprintf("a %T", v),
	}
  ```

  So do a struct, a variant and a text, which look at what is in it too. And a pointer to a struct
  has its patterns, if it is not nil:

  ```go
	reply := match message {
		Join{User: User{Name: name}} => $"{name} is here", // User is a *User
		Timer.Tick(seconds)          => $"{seconds} seconds",
		$"ping {id int}"             => $"pong {id}",
		_                            => "",
	}
  ```

- **Enums of errors**, each variant with its message. `{err:w}` is an error that it has
  inside, for `errors.Is` and `errors.As`, and a `match` on any error finds the variants with
  their data:

  ```go
	enum StoreError error {
		NotFound(kind string, id int) = $"{kind} {id} does not exist"
		Query(sql string, err error)  = $"{sql:q}: {err:w}"
		Closed                        = "the store is closed"
	}

	match err {
		nil                           => w.WriteHeader(204),
		StoreError.NotFound(kind, id) => http.Error(w, $"no {kind} {id}", 404),
		context.DeadlineExceeded      => http.Error(w, "it took too long", 504),
		_                             => http.Error(w, "internal error", 500),
	}
  ```

  A `?` after a variant returns it from the function, so it can be where a value goes:

  ```go
	item := s.items[id] ?? StoreError.NotFound("item", id)?
	price := match kind {
		"book" => 10,
		"pen"  => 2,
		_      => StoreError.NotFound(kind, id)?,
	}
  ```

  A function can say that those are all its errors. A `?` there is for them, and for any other with a
  function that says which one it is:

  ```go
	func (e Env) Int(name string) (int, EnvError) {
		text := e.Text(name)? // its error is an EnvError
		return strconv.Atoi(text)? err => EnvError.Bad(name, err), nil
	}

	port := env.Int("PORT") ?? 8080
  ```

- Enums without data can be **flags**, and have **names in JSON**:

  ```go
	@[flag, json]
	enum Perm uint8 {
		Read  @[json: "read"]
		Write @[json: "write"]
	}

	p := Perm.Read | Perm.Write
	p.Has(Perm.Read)                          // true
	json.Marshal(p)                           // "read|write"
	json.Unmarshal([]byte(`"read|fly"`), &p)  // an error: unknown Perm "fly"
  ```

- Or **names in a database**, for a column of text. It is also what [sqlc](#sqlc) needs:

  ```go
	@[json, sql]
	enum Status {
		Paid @[json: "paid"]
		Sent @[json: "sent", sql: "on its way"]
	}

	db.Exec($"update orders set status = {Status.Sent:?} where id = {id:?}") // on its way
	var s Status
	db.QueryRow($"select status from orders where id = {id:?}").Scan(&s)
  ```

- **`@[implements: ...]`**, the interfaces that a type has to implement:

  ```go
	@[implements: http.ResponseWriter, http.Flusher]
	type recorder struct {
		http.ResponseWriter
		status int
	}
	// an error: *recorder does not implement http.Flusher (missing method Flush)
  ```

- **`is`**, to ask whether a value is one variant, with the names of its data where it is, or
  whether it has a type, in an `any` or inside an error:

  ```go
	if shape is Shape.Circle(r) && r > 10 {
		fmt.Println("a big circle of", r)
	}
	for list is List.Node(value, next) { ... }
	ready := state is State.Done || state is State.Failed
	text := v is string || v is []byte
	if err is *fs.PathError { ... } // errors.As
	if v is User{Age: 30, Name: name} { ... } // v is an any, or a *User
	if v is *User{Name: name} { ... } // v is an any with a *User
  ```

- **Composite literals in the header** of an `if`, a `for`, a `switch` or a `match`, without
  parentheses around them:

  ```go
	if p == Point{1, 2} { ... }
	for _, name := range Names{"ana", "bo"} { ... }
  ```

- **`in`**, to ask whether a value is a key of a map, or an element of a slice or an array:

  ```go
	if role in []string{"admin", "owner"} && !(name in banned) { ... }
	known := name in ages
  ```

- **Lambdas**: `slices.SortFunc(users, (a, b User) int => cmp.Compare(a.Age, b.Age))`,
  `(x int) int => x + 1` or `() => { ... }`.

- **Strings with values inside**: `$"hello {name}, pi is {math.Pi:.2f}"`, with the formats
  of package `fmt`, and the same between back quotes or `"""`, for several lines. As what they say
  about an error: `data := os.ReadFile(path)? $"reading {path}"`.

  In a pattern they do the opposite, and take a text apart:

  ```go
	page := match path {
		"/"                       => "home",
		$"/users/{id int}"        => $"user {id}",
		$"/files/{dir}/{name}.gz" => $"{name} in {dir}",
		_                         => "404",
	}
	if header is $"{name}: {value}" && strings.EqualFold(name, "host") {
		return value
	}
  ```
  ```go
	// what go gets for the second arm, and for the if
	if tmp1, ok := strings.CutPrefix(path, "/users/"); ok {
		if id, err := strconv.Atoi(tmp1); err == nil {
			page = fmt.Sprintf("user %v", id)
			break
		}
	}
	if name, value, ok := strings.Cut(header, ": "); ok && strings.EqualFold(name, "host") {
		return value
	}
  ```

- **Texts of several lines**, without the indentation that they have in the code, which is not in
  the text:

  ```go
	const usage = """
		usage: tool [flags]

		  -v   say more
		"""
  ```
  ```go
	// what go gets
	const usage = `usage: tool [flags]

  -v   say more
`
  ```

  As between back quotes, nothing in it is an escape. `$"""` has values too, as `$"…"`.

- **Values in SQL queries** are arguments, never text: `{id:?}` writes the `?` in the query and
  sends `id` after it, and `{id:$}` writes the `$1`, `$2`… of Postgres. A plain `{id}` is an
  error there, so nobody writes an SQL injection by accident:

  ```go
	rows := db.QueryContext(ctx, $"""
		select id, total from orders
		where customer = {customer:?} and total > {least:?}
		order by {order:s}
		""")?
  ```
  ```go
	// what go gets
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`select id, total from orders
where customer = ? and total > ?
order by %s
`, order), customer, least)
  ```

- **`assert` in tests**, whose message has the condition and the values in it:

  ```go
	func TestAdd(t *testing.T) {
		assert Add(2, 3) == want, "small numbers"
	}
  ```
  ```
	add_test.gty:8: small numbers: assert Add(2, 3) == want
	    Add(2, 3) = 5
	    want = 6
  ```

The new words are keywords in `.gty` files, so a package such as testify's `assert` gets
another name there: `import check "github.com/stretchr/testify/assert"`. The
[specification](docs/spec.md#keywords) says what else that means.

The types can come from the place where the code is, as in
`(a, b) => cmp.Compare(a.Age, b.Age)`, `Shape.Circle(r) => r * r`, `s is Shape.Circle(r)` or
`x := match ...`, and
then `goty fmt` writes them.

There are [91 small programs](examples/README.md) that show each feature, in
[`examples/`](examples): clone the repository and run them, for instance with
`goty run ./match/derivative` in that directory.

The plan is in [`docs/PLAN.md`](docs/PLAN.md). The specification of the language,
with how each thing is translated to Go, is in [`docs/spec.md`](docs/spec.md).

## How it works

For the commands that load packages (`build`, `install`, `list`, `run`,
`test`, `vet`, `get`, `mod tidy`, `mod vendor`, `mod why`, `work sync` and
`work vendor`), goty translates every `NAME.gty` in the module (or the
workspace) and on the command line, and passes it to `go` with `-overlay`: `go`
sees a virtual `NAME.go` next to each `.gty` file. That way `goty mod tidy`
keeps the requirements that only `.gty` files use. `fix`, `generate` and
`clean` accept `-overlay` too, but they would act on the virtual files: they go
to `go` untouched, like everything else. Nothing is written into your project,
but for [`goty export`](#goty-export).
The translation starts with a `//line` directive, so that errors, panics and
test logs point at the `.gty` file. If the `.gty` file has `//line` or
`/*line*/` directives of its own with a relative path, they are rewritten as
absolute, relative to the directory of the `.gty` file, which is how go
resolves them in a `.go` file.

The code with goty's syntax becomes ordinary Go, with `//line` directives where
code moves, so that positions stay right. When a translation depends on the
types of the package (as in `x := if ...`, whose variable needs a type, with any
`?`, which returns zero values, and with `errdefer`, `use`, `go (...)`, `go for`, `?.`, `??`, `??=`, enums, `match`, `is`, `in`,
`assert`, lambdas, calls of functions with default values, literals of structs that have
them and fields that can be absent), goty type-checks the package with a fork of `go/types`, for which go compiles what the package
imports, and keeps the translation in its cache until something in the package or its
imports changes. Other files are translated on their own. The cache, which also remembers
which files have no goty syntax so as not to parse them again, is in `goty/translations`
inside the user's cache directory (`~/.cache/goty/translations` on Linux,
`%LocalAppData%\goty\translations` on Windows); you can delete it at any time.

Errors in goty's syntax and type errors come out among those of go, in its format
and order, and only if the package is part of what go builds: the overlay has a
stub for the file, with an error for go to find in each place, and goty puts the
message in.

If you pass an `-overlay` of your own, goty merges it with its own, and the
`.gty` files in it count as if they were on disk, as go treats any file of an
overlay: a `.gty` file that exists only in the overlay is translated, one that
the overlay deletes is not, and a `.go` file that the overlay deletes makes room
for the translation of the `.gty` file with the same name. The unsaved files
that editors send work this way too. A `.gty` file from the overlay is
translated under the name of its backing file, as go compiles a `.go` file from
an overlay: errors name that file, its relative `//line` directives are resolved
against its directory, and `go vet`, which reads the files of cgo packages again
from disk, finds it (`e2e/testdata/overlay_goty_cgo_vet.txtar`). For
files with goty's syntax, `go vet` reads the translation instead
(`e2e/testdata/vet_cgo_syntax.txtar`).

### Coverage

`goty test -cover` (and `-coverprofile`, `-coverpkg`, `goty build -cover`...)
measures `.gty` files, and the profile names them. go instruments packages with
its `cover` tool, which reads the files from disk and ignores `-overlay`; goty
passes `-toolexec` to `go` to run in its place, and instruments the packages
with `.gty` files itself, with a fork of `cover` (`internal/cover`) that measures
the blocks of the `.gty` file: each branch of an if expression is one, and so are
each arm of a match, the expression of a lambda, the right of a `??` or a `??=`, and what a `?` does
with an error.
go's own tool instruments the packages without `.gty` files. `goty tool cover
-func` and `-html` also find the packages made only of `.gty` files.

## Go projects with some goty

A project in Go can have `.gty` files, in the packages that it has, next to the `.go` ones,
or in others. They import each other as any two packages, and the files of a package use
what the others declare, whatever they are. There is nothing to configure: use `goty` where
you used `go`.

```sh
goty run .          # goty run main.go takes only that file, as go does
goty build ./...
goty test ./...
```

A `.go` file is Go: the syntax of goty is an error in it. But it can use everything that a
`.gty` file declares, which is for it what the translation has:

| In a `.gty` file | In a `.go` file |
|---|---|
| Functions, types, variables and constants, with whatever syntax inside | The same |
| `func Connect(host string, port int = 80)` | All the arguments: `Connect("localhost", 80)` |
| `Connect("localhost", port: 81)` | No names. In a `.gty` file, they can also be those of a function of a `.go` file |
| `Each(list, x => x * 2)` | A function: `Each(list, func(x int) int { return x * 2 })` |
| `enum Level { Low, High }` | A type, `Level`, with the constants `LevelLow` and `LevelHigh`. A `switch` does not say which ones it lacks |
| `enum Shape { Circle(r float64), Empty }` | An interface, `Shape`, with the structs `ShapeCircle{R: 2}` and `ShapeEmpty{}`, for a `switch s := s.(type)`. There is no `Shape.Circle(2)`, and no `match` |
| `enum E error { Missing(id int) = $"no {id}" }` | An interface with the method of `error`, and `EMissing{Id: 1}`, for `errors.Is` and `errors.As` |
| `enum Option[T any] { Some(value T), None }` | `OptionSome[int]{Value: 1}` and `OptionNone[int]{}` |
| `type Patch struct { Name? string }` | `Name` is a struct with `Set` and `Value`: `p.Name.Set`. To give it a value, `Field[string]{Set: true, Value: "Ann"}` |
| A function that returns errors with `?` | An error like any other, for `errors.Is` and `errors.As` |

The names of the variants in Go, such as `LevelLow`, do not exist in a `.gty` file. If the
package declares something else called `LevelLow`, in any file, the constant is `LevelLow_`.

[An example](examples/mixed/both/main.go) has all of them.

Who does not have goty, or a tool that only knows go, needs the translations of the `.gty`
files. There are two ways:

- `goty export -o dist` makes in `dist` a copy of the module that go builds without goty:
  with the `.go` files in the place of the `.gty` ones, `go.mod`, and the other files of the
  module but for the ones that git ignores. The project stays as it is. Use it to deliver
  the code, or to build where goty is not.

  ```sh
  goty export -o dist
  cd dist && go build ./...
  ```

  The next time, it changes only what is not the same, and removes what is not necessary
  anymore. Do not edit what is there: change the project, and do it again. goty and go do
  not take it for a part of the project; `.gitignore` can have it. If the module is in a
  workspace, the copy is of all of it; `GOWORK=off goty export -o dist` copies the module
  alone, and then go needs `GOWORK=off` in `dist` too. [The specification](docs/spec.md#a-copy-for-go--o) says which files it has.
- `goty export` writes each `.go` file next to its `.gty` file. It is the one for a library
  that others import.

### sqlc

[sqlc](https://sqlc.dev) writes Go code for the queries of a database, and that code can be in a
package with files of goty, or be used from others. The enums and the structs of goty can be the
types of the columns, with its `overrides`:

```yaml
overrides:
  - column: orders.status
    go_type: {import: example.com/shop/kinds, package: kinds, type: Status}
```

- An enum with `@[sql]` is for a column of text, or of an enum of Postgres. One without it is for a
  column with a number, and needs nothing.
- For a column that can be null, `pointer: true` in the `go_type`, or a `sql.Null[Status]`.
- For an array of an enum of Postgres, pgx has to know its type, as with any type of Go:
  `conn.LoadType` and `conn.TypeMap().RegisterType`.
- A type of the same package is only `{type: Status}`. Its file cannot be `models.gty`, `db.gty` or
  another one with the name of a file of sqlc.
- `//go:generate sqlc generate` goes in a `.go` file, since `go generate` does not read the others.
- The [names of arguments](docs/spec.md#names-of-arguments) are there for the functions of sqlc too:
  `q.GetUser(ctx, id: 7)`. Not if the name is a keyword of goty, as `match`: that one goes without it.

## goty fmt

`goty fmt [packages or files]` formats `.go` and `.gty` files as `go fmt` does
`.go` files: it rewrites them and says which ones it changed. With pure Go, the
result is that of gofmt, byte for byte; goty's syntax is an error in a `.go`
file. Besides the flags of `go fmt`, it takes those of gofmt (`-l`, `-w`, `-d`,
`-e`, `-s`, `-r`), files from any directory, and `-` for standard input; `goty
help fmt` explains them. In a project without `.gty` files, and without those
flags, it runs `go fmt` as it is.

In `.gty` files it also writes the types that goty infers and the code does not say:
`u => u.Name` becomes `(u User) string => u.Name`, `Shape.Circle(r) => r * r` in a
`match` becomes `Shape.Circle(r float64) => r * r`, `x := match ...` becomes `var x T = match ...`,
`Option.Some(1)` becomes `Option[int].Some(1)`, and `enum Level { ... }` becomes
`enum Level int { ... }`. They are optional in the language, but they help who reads the
code. It never changes what the code does, and it does not write a type that the file
cannot say, such as one of a package that it does not import: see
[the specification](docs/spec.md#types-that-goty-fmt-writes). For this it has to load
the packages of the files that lack types; a file that has them all costs nothing
more.

## goty export

go does not know `.gty` files, so a library has to have `.go` files too, for the
modules that import it. `goty export [packages or files]` writes them, one `NAME.go`
next to each `NAME.gty`, with the translation that go compiles, formatted as gofmt does
and without anything of goty in it:

```sh
goty export ./...          # before each version: git add, commit and tag them
goty export -check ./...   # in CI: exits with 1 if they are not up to date
```

They start with `// Code generated by goty export from NAME.gty. DO NOT EDIT.`, and goty
knows them by that line: it goes on using the `.gty` files, so there is no need to run
it while you work. `goty vet` says if they are not up to date, and `goty export` never
writes over another `.go` file. `goty help export` has the flags, and
[the specification](docs/spec.md#goty-export) the details, such as what it does with the
files for other platforms.

Publish the `.gty` files too. The modules of go that import the library use the `.go`
files, and those of goty also have [its enums as such and the default values of its functions and structs](docs/spec.md#libraries-with-enums-and-default-values),
with `shapes.Shape.Circle(2)` and `match`.

## Editor: goty-lsp

```sh
go install github.com/MARCROCK22/goty/cmd/goty-lsp@latest
```

`goty-lsp` is a language server (LSP) for `.go` and `.gty` files that wraps
gopls: a single gopls serves the whole project. goty-lsp opens each `NAME.gty`
of the workspace in gopls as a virtual `NAME.go` with its translation, keeps it
up to date as you edit it or it changes on disk, and changes the names in the
messages: the editor only sees `.gty`, gopls only sees `.go`. Real `.go` files
pass through untouched. Diagnostics, hover, go to definition, references,
rename, completion and the rest of gopls work in `.gty` files this way.
goty-lsp formats `.gty` files itself, like `goty fmt`, also with the types that goty
infers. If it has not loaded the packages yet, it formats the file without them, and
writes them the next time.

In a file with goty's syntax, what gopls sees is not what you see, so goty-lsp
changes the positions and the edits in the messages with the map of the
translation. It translates files with errors too, so that everything goes on
working while you write. It reports the errors of goty's syntax, and the type
errors of the files whose translation depends on types, for which it keeps the
packages they import loaded. An edit of gopls that does not fit in the source,
because it changes something that only the translation has, is refused with a
message. Imports are not a problem, whatever the translation adds to them: goty-lsp
looks at which ones gopls adds and removes, and edits the source itself.

A variant of an enum has another name in Go: `Level.Warn` is `LevelWarn` in a `.go`
file. goty-lsp relates them, so that definitions, references and new names go
from one to the other. In the same way, a field that can be absent has the type that you wrote, and not
its struct in Go. It adds to what gopls offers the completion of variants, of the
words of goty where they can be, such as `errdefer`, `match` or `in`, and of the names
of the data of a variant, the declaration of an enum in goty when you hover over it,
and code actions: "Convert error check to ?",
`Convert fmt.Sprintf to $"..."`, also for `Printf`, `Errorf`, `log.Printf`, `t.Errorf` and the
like, "Convert to ??=" for an `if x == nil { x = v }`, `Convert to """` for a string of several
lines between back quotes, "Add the missing cases" to a match that
does not have them all, and "Add the required fields" to the literal of a struct.

goty-lsp opens the `.gty` files of the workspace folders and, like gopls with
its `expandWorkspaceToModule` setting (on by default), those of the main modules
of each folder, even outside of it: the module that contains it or the modules
of its `go.work`. It skips what go skips (`testdata`, `vendor`, directories that
start with `.` or `_`). It opens `.gty` files from elsewhere only while the
editor has them open. gopls loads the workspace when it starts, before it has
the virtual files, so goty-lsp makes it load again with them: it opens in gopls
a virtual file `.goty-lsp/vendor/modules.txt` (gopls loads everything again when
a `vendor/modules.txt` changes), which is never written to disk and which
goty-lsp closes when there are no `.gty` files left. As gopls has all the
virtual `.go` files open, goty-lsp removes from the `.gty` files that the editor
does not have open what gopls only shows in open files: hints, and warnings
about files outside of any package.

goty-lsp uses gopls v0.25.0, the version it is tested with. It looks for it in
`GOTY_GOPLS` and in the user's cache directory
(`~/.cache/goty/gopls/v0.25.0/gopls` on Linux); if it is not there, it installs
it there with `go install`. The arguments of `goty-lsp` go to gopls, and
`GOTY_LSP_TRACE=FILE` saves all the messages in both directions. If `NAME.gty`
and `NAME.go` both exist, goty-lsp marks the error in the `.gty` file and leaves
the `.go` file to gopls, unless `goty export` wrote it: then gopls works with the
`.gty` file.

Any editor with an LSP client can use `goty-lsp` as the server for `.go` and
`.gty` files.

## Editor: VS Code

The extension is in `editors/vscode`. It is not published on the Marketplace: each
[release](https://github.com/MARCROCK22/goty/releases) has it as a `.vsix` file
([how to install it](docs/install.md#2-vs-code)), CI packages it on every change
(artifact `goty-vsix` of the "VS Code extension" job), or you can package it by hand,
in this repository:

```sh
go install ./cmd/goty ./cmd/goty-lsp
cd editors/vscode && npm ci && npm run compile && npm run package
code --install-extension goty.vsix
```

- It gives `.gty` files the language `goty` (with highlighting) and starts
  `goty-lsp` for `.go` and `.gty` files, `go.mod` and `go.work`. `.gty` files
  are formatted on save, also when `editor.defaultFormatter` names another
  extension, and indented with tabs, as vscode-go does with `.go` files.
  Saving also organizes their imports, and writes `fmt.Printf("as %v", x)` and
  the like as `fmt.Print($"as {x}")`
  ([which ones](docs/spec.md#strings-with-values-inside)). To turn that off:
  `"[goty]": {"editor.codeActionsOnSave": {"source.convertToString": "never"}}`.
  The extension looks for `goty-lsp` and `goty` in PATH, `GOBIN`, `GOPATH/bin` and `~/go/bin`,
  or where the settings `goty.lspPath` and `goty.path` say. The settings of
  gopls go in `"gopls"`, as with vscode-go.
- In a workspace with `.gty` files, it turns off the language server of
  vscode-go (`"go.useLanguageServer": false` in the workspace settings, that is,
  in `.vscode/settings.json`) so that a single gopls serves everything;
  vscode-go may ask, once a month at most, why it was turned off. It also turns
  off there what vscode-go runs when a `.go` file is saved (`"go.buildOnSave"`,
  `"go.vetOnSave"` and `"go.lintOnSave"`, unless the workspace has a value): the
  normal `go` does not see the `.gty` files. If no
  formatter of `.go` files is chosen, it also chooses goty-lsp there
  (`"editor.defaultFormatter"` in `"[go]"`): without its server, vscode-go
  formats them itself, and VS Code does not format on save when two extensions
  can.
  `"goty.disableGoLanguageServer": false` avoids that, but then there are two
  gopls, and the one of vscode-go marks as undefined what `.gty` files declare.
- Tests: "run test" and "debug test" over each test, example, benchmark and
  subtest whose name is a constant, the icons beside them, and the Testing view,
  in `_test.go` and `_test.gty` files. They run `goty test`, and "Run with
  Coverage" colors the `.gty` files. Only "debug" needs vscode-go. They follow the
  settings that it has for its own tests: `go.testFlags`, `go.testTags`,
  `go.testTimeout`, `go.testEnvVars`, `go.testEnvFile`, and
  `"go.enableCodeLens": {"runtest": false}` to have no buttons over the tests. To
  see those of files with a build tag, gopls needs it too:
  `"gopls": {"build.buildFlags": ["-tags=integration"]}`.
- vscode-go finds no tests without its language server, so its part of the Testing
  view is turned off in the workspace settings (`"go.testExplorer.enable": false`).
  They also get `"go.alternateTools": {"go": "goty"}`, if `goty` is in PATH or
  `GOBIN`, where vscode-go looks for it. With that, its tasks, and its commands for
  whole packages, such as "Go: Test Package", run goty (the first time, after a
  reload of the window). For somebody who opens the project without goty, vscode-go
  may find no `go` then: to keep the `go` of always, write `{"go": "go"}` there.
- Debugging, with vscode-go and Delve: a normal launch configuration of
  vscode-go (`"type": "go"`) builds with goty. The extension puts first in
  Delve's PATH a directory of its own with a `go` that is goty (a link; a copy on
  Windows), and goty, when it looks for the real `go`, skips itself. As the
  translation of each `.gty` file starts with a `//line` directive, the binary
  points at the `.gty` files: breakpoints, steps and the stack are in them. It
  takes a `.vscode/launch.json`, because vscode-go only makes a configuration on
  its own when the active file is a `.go` file:

  ```json
  {
    "version": "0.2.0",
    "configurations": [
      {
        "name": "app",
        "type": "go",
        "request": "launch",
        "mode": "debug",
        "program": "${workspaceFolder}/app"
      }
    ]
  }
  ```

## Tests

| Suite | What it checks | How to run it |
|---|---|---|
| `internal/syntax` | goty's parser and printer (forks of `go/parser` and `go/printer`) give, for Go code, the same tree, the same errors and the same format as go on every `.go` file in `$GOROOT`; differential fuzzing against go; and how they read and format goty's syntax | `go test ./internal/syntax` |
| `internal/syntax/types` | goty's type checker (a fork of `go/types`) finds the same types, objects and errors as go's in the packages of the standard library and in the tests of go's type checkers; and the types and errors of goty's syntax | `go test ./internal/syntax/types` |
| `internal/srcmap` | The position map between a `.gty` file and its translation; fuzzing of its properties | `go test ./internal/srcmap` |
| `internal/transpile` | The translation of Go is the identity but for relative `//line` directives, also in the more than 11,000 `.go` files of `$GOROOT`; golden tests of the translation of goty's syntax in `testdata` (`-update` to write them again); the lines and columns the compiler sees (`TestPositions`); and random programs with goty's syntax do the same, in the same order, as with a simple translation that nobody would like to read (`TestSemantics`; `-seed` and `-programs` for others), and with the types that goty infers written in them (`TestAddTypes*`) | `go test ./internal/transpile` |
| `internal/load` | Loading and type-checking packages with `.gty` files: imports, tests, cgo, changes, errors of `go list` | `go test ./internal/load` |
| `internal/gofmt`, `internal/diff` | `goty fmt` gives for every `.go` file in `$GOROOT` the same output as gofmt (format, `-s`, diffs, list, errors), and for a sample of them with the other flags; gofmt's own tests | `go test ./internal/gofmt ./internal/diff` |
| `internal/cover` | The fork of `cover` instruments the packages of the standard library and of `cmd` exactly, byte for byte, as go's tool does, in all three modes | `go test ./internal/cover` |
| `internal/driver` | Reading arguments as `go` does (`-C`, `-overlay`, `-toolexec`, `-args`, files of `go run`), `GOFLAGS`, finding `.gty` files, conflicts, the stderr filter, goty's cache, which files `goty fmt` formats and for which it knows the types, how `goty export` finds a platform for each file, and what it copies with `-o`, and where the packages of other modules are | `go test ./internal/driver` |
| `e2e` | The whole binary on small projects: one scenario per file `testdata/*.txtar`; and the same coverage and `fmt` commands with go in a module of `.go` files and with goty in the same module with `.gty` files, which must do the same; the coverage of goty's syntax (each branch, arm and lambda has to count as many times as it runs), breakpoints and steps in it with Delve; and that what `goty export` writes, also with `-o`, works the same with go, also as a published module, whose enums a module of goty uses from the module cache, `vendor`, a `replace` and a workspace | `go test ./e2e` (`TestDebug*` need `dlv`; `GOTY_REQUIRE_DLV=1` makes it fail without it). `GOTY_OVERHEAD=1 go test -run TestOverhead -v ./e2e` measures how much goty adds to the commands of go |
| `internal/lsp` | goty-lsp: the proxy against a fake gopls (virtual files, renaming of URIs, progress, diagnostics, folders), against the real gopls (`TestGopls*`: diagnostics, reloading the workspace, and the requests of an editor in files with goty's syntax), the positions and edits in files with goty's syntax (with fuzzing, `FuzzMapResult`), and reading JSON-RPC messages (`FuzzParseMessage`). `TestConvertStd` converts the error checks of packages of the standard library to `?` with the code action, and runs their tests with goty. `TestGoplsSame` checks that each feature of goty leaves the completions, hovers and signatures of the Go code around it as they are. `TestLatency` measures how much goty-lsp adds to gopls in a pure Go project, and in a file whose translation depends on types | `go test ./internal/lsp` (the `TestGopls*` tests are skipped without gopls v0.25.0; `GOTY_REQUIRE_GOPLS=1` installs it), `GOTY_CONFORMANCE=full go test -run TestConvertStd -timeout 60m ./internal/lsp` for the whole library, the same with `TestGoplsSame` for all its places, and `GOTY_LATENCY=1 go test -run TestLatency -v ./internal/lsp` |
| `internal/parity` | Parity with gopls: runs the marker and integration tests of gopls v0.25.0 against gopls and against goty-lsp, with every `.go` file of the test project turned into a `.gty` file (but those that have a keyword of goty as a name), and compares them test by test; the known differences, with their reason, are in `internal/parity/known.txt` | `go run ./internal/parity` (about 40 minutes on 4 cores; CI splits it into 6 jobs) |
| `editors/vscode` | The extension in a real VS Code: the language of `.gty` files, errors of a closed `.gty` file, hover and definition from a `.go` to a `.gty` file, gopls commands, formatting, vscode-go's server turned off, the tests of `.go` and `.gty` files (their buttons, results, coverage and debugging), and a breakpoint and a step in a `.gty` file with Delve | `cd editors/vscode && npm ci && npm run compile && GOTY_VSCODE_GO=1 xvfb-run -a npm test` (downloads VS Code and vscode-go into `.vscode-test`; needs `dlv`) |
| `conformance` | goty against go with real code: the compiler's test corpus (`$GOROOT/test`) and the tests of the standard library packages with their `.go` files turned into `.gty` files (but those that have a keyword of goty as a name, about one in thirteen), in two ways: copied out of GOROOT (`TestStdPackagesAsGoty`) and in place, with an `-overlay` that deletes each `NAME.go` and adds `NAME.gty` without writing into GOROOT (`TestStdPackagesInGOROOT`) | `go test ./conformance` (a sample) or `GOTY_CONFORMANCE=full go test -timeout 120m ./conformance` |

`go test ./...` runs everything with the conformance sample (about a minute on 4
cores; somewhat more the first time, while the cache of the suites fills up).
`-short` skips the slow suites. The fuzzers (`FuzzParserMatchesGoParser`,
`FuzzApply`, `FuzzTranslate`, `FuzzAddTypes`, `FuzzParseMessage`, `FuzzMapResult`,
`FuzzDiff`) run for 5 minutes each in CI; locally,
`go test -run '^$' -fuzz NAME PACKAGE`.

CI runs `go test ./...` on Linux, on Windows and on macOS, the tests of the extension
on the first two, and the rest on Linux. It also builds the files of a release on every
change, and tries them on each system (`.github/release`). On Windows, the temporary directory must not have a short
name (`RUNNER~1`) in its path, because gopls does not work in such a folder.

`e2e` and `conformance` do not use your go cache but one of their own, in
`goty-tests/` inside the user's cache directory (`~/.cache/goty-tests` on
Linux): `go run` keeps in the cache every executable it links, and a full run
would leave several GB there. Compiled packages are kept between runs, and
executables are deleted during and at the end of each one; if the cache is over
1 GB when a run ends, it is emptied. A run uses instead a temporary cache,
slower, which is deleted at the end, if another run of the same suite is using
the shared one, and always on systems without `flock` such as Windows. You can
delete the directory at any time.

The known differences with go are listed in
`conformance/testdata/known_differences.txt`; the suite fails if an entry is no
longer true, so that the list does not go stale. Some tests of the standard
library depend on the timing of the machine (`TestDeltaProfile` of
`net/http/pprof` skips itself if a 20 ms burst leaves no trace in the mutex
profile); so if go and goty differ in `TestStdPackagesInGOROOT`, both run again,
up to three times, and the difference only counts if it happens each time. goty only
changes what go compiles, so a difference caused by goty always happens again.

## Known limitations

- `goty fmt` and the instrumentation of `-cover` are those of go1.27.5: in a
  project that uses another version of go (the `toolchain` directive), `.gty`
  files are formatted and instrumented with them, and the `.go` files of packages
  without `.gty` files with those of the other version.
- With `-toolexec`, go runs its tools with your command, but the instrumentation
  of packages with `.gty` files, which goty does itself, does not go through it.
- In the editor, `.gty` files are always formatted like gofmt: the `gofumpt`
  setting of gopls only applies to `.go` files.
- `goty run` shows, in compile errors with a secondary position, the position in
  the temporary translation in brackets. The other commands remove it; `run`
  cannot filter stderr without taking the terminal away from the program
  (`e2e/testdata/known_limitation_run_secondary_position.txtar`).
- Only the `.gty` files of the main modules are translated (the current module
  or those of its `go.work`), not those of dependencies: neither in the module
  cache (`-overlay` cannot replace files under `GOMODCACHE`) nor in the local
  directory of a `replace`. Libraries must publish the `.go` files of `goty
  export`, and goty reads their `.gty` files only to know their enums; to work with
  several modules of your own, use a `go.work`. The same goes for the editor, where
  "Go to Definition" on an enum of a library goes to its `.go` file.
- `go generate` does not run on directives inside `.gty` files.
- `go list` shows the virtual name `NAME.go`.
- Packages that use SWIG cannot have `.gty` files whose translation depends on
  types.
- In a `.gty` file with `import "C"`, only the first of the errors that goty
  finds in each line is shown: cgo reads the file before the compiler.
- With `-cover`, the condition of an `else if` in an if expression is in no block
  of the profile, as what follows a function literal in Go.
- In the debugger, the variables that a translation adds (`tmp1`...) appear among
  the local variables.
- In the editor, gopls works on the translation, so in code with goty's syntax
  some things are missing: signature help in a call whose arguments move out of
  it; "Create function" for a call with goty's syntax among its arguments; and
  extracting a part of a branch.
- In the editor, gopls knows the variants of an enum by their Go names (`LevelWarn`,
  `ShapeCircle`): it shows those in its type hierarchy, in some of its messages and among the
  completions of packages that the file does not import yet. The variables of a pattern are
  not references to the data that they have.
- In the editor, when a file starts to depend on types, errors of other files can
  show `any` for a moment in the place of a type, until goty-lsp has loaded the
  packages it imports.
- In the editor, gopls knows a new name `C.x` in a `.gty` file only after its
  "Regenerate cgo definitions" command, as in an unsaved `.go` file.
- At run time (`runtime.Caller`, panics, test logs), the positions of a `.gty`
  file that comes from an `-overlay` name its backing file; go, for a `.go` file
  of an overlay, names the virtual path of the `.go` file. In compile errors both
  name the backing file (`e2e/testdata/overlay_goty_compile_error.txtar`).
- In the editor, gopls does not analyze cgo in files that are not on disk, and
  the virtual `.go` files never are: in a `.gty` file with `import "C"`, the
  warnings of the `cgocall` analyzer are missing (gopls does the same with an
  unsaved `.go` file).
- In the editor, completion of import paths (`import "module/..."`) does not
  offer the packages made only of `.gty` files: gopls looks on disk for
  directories with `.go` files.
- In the editor, the gopls commands that need everything saved (vendor, running
  tests and benchmarks from gopls, `go generate`, govulncheck and the fix that
  changes the `go` directive) fail with "All files must be saved first" if the
  workspace has `.gty` files: the virtual `.go` files are not on disk. The list
  of unsaved files includes the virtual `.goty-lsp/vendor/modules.txt`.
  `go mod tidy` from the editor does work.
- In the editor, gopls passes its overlay to `go list` and `go mod`, but not to
  `go get`: "Upgrade transitive dependencies" (`go get -u ./...`) does not see the
  packages made only of `.gty` files. In the terminal, `goty get -u ./...` does.
- In the editor, organizing imports does not see what the other `.gty` files of
  the package import: gopls reads the other files of the package from disk, as
  with an unsaved `.go` file.
- In the editor, gopls has all the virtual `.go` files open, and treats open
  files differently. goty-lsp removes the hints and the orphaned file warnings
  from the `.gty` files that the editor does not have open, but some differences
  with a project of `.go` files remain: analyzers run on all the packages with
  `.gty` files, not only on those with an open file; a nested module in the
  folder with `.gty` files has its own gopls view (its packages are diagnosed
  and appear in `gopls.packages`), and so does a `.gty` file for another GOOS or
  GOARCH; the `.gty` files of directories that `directoryFilters` excludes are
  diagnosed; and a loose `.gty` file (`//go:build ignore`) appears in the
  workspace symbol search.
- goty-lsp reads `expandWorkspaceToModule` and `env` from the initialization
  options; if they change in the configuration later, it does not follow them.
- When debugging from VS Code, the debugged program inherits Delve's PATH: if it
  runs `go`, it runs goty (which does the same as go with `.go` files).
- When it starts, gopls loads the workspace once more than without goty-lsp (see
  "Editor: goty-lsp"), and at that point an open `.go` file can show for a moment
  errors about what `.gty` files declare (`undefined: …`), until gopls has them.
- `runtime.Caller` and stack traces say `NAME.gty`; a program that checks that
  its own file is called `.go` behaves differently (those are the entries of
  `known_differences.txt`).

## Releases

A tag `vX.Y.Z` with the version of `editors/vscode/package.json` makes the workflow
`release` build the files and draft a release with them and the notes in
`docs/releases/vX.Y.Z.md`, which is `next.md` until then. It is public when somebody publishes the draft; the tag is
enough for `go install`.

## License

[BSD-3-Clause](LICENSE). goty has code of Go, in `internal/syntax`, `internal/cover`,
`internal/gofmt` and `internal/diff`, which is under
[the license of Go](internal/syntax/LICENSE), another BSD-3-Clause.
