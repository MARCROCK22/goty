<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

## No parentheses for a struct after `is`

A struct after `is` needs no parentheses in the header of an `if`, a `for`, a `switch` or a `match`:

```go
if v is User{Name: "Marcos", Age: 30} {
	fmt.Println("it is Marcos")
}
for i := 0; list[i] is User{Age: 30}; i++ {
	fmt.Println(list[i].Name)
}
```

Until now it was an error, as with a composite literal in Go. Those that have the parentheses are still
right, and `goty fmt` removes them. The editor offers the fields in the braces, also before the block is
there.

## Composite literals in the header of a statement

A composite literal needs no parentheses in the header of an `if`, a `for`, a `switch` or a `match` either. In
Go it is an error:

```go
if p == Point{1, 2} {
	fmt.Println("here")
}
for _, name := range Names{"ana", "bo"} {
	fmt.Println(name)
}
```

The braces are those of the literal if what comes after them cannot follow a block. The parentheses can
stay, and `goty fmt` leaves them, since they are Go.

## A line can end in `is` and in `in`

As in `==` and `&&`:

```go
if order.Status is
	Status.Paid(total) && total > 100 {
```

## An argument without a name after one with a name

It can be there if those with a name are in the places of their parameters, which is what a function at the
end needs:

```go
retry(times: 3, () => save(file))
Connect(host: "localhost", 8080)
```

After one that is out of its place, all of them still need a name. The completions of the editor know it.

## `?` after an error that is not of a call

It can be in a variable or in a field, or come from a channel:

```go
n, err := r.Read(buf)
if err == io.EOF {
	return total, nil
}
err? "reading"

(<-errs)? // the first one that ends
```

Its type has to be `error`. The action "Convert error check to ?" of the editor offers it for an `if err !=
nil` that has no call before it.

## Arms of `match` with a statement, without braces

One that begins with an expression needs no braces, as a call:

```go
match level {
	Level.Warn        => warnings++,
	Level.Error(code) => codes = append(codes, code),
	_                 => {},
}
```

`return`, `break` and `x := 1` still need them. In a lambda, `n => total += n` is still an error.

## A type alone in the patterns of `match`

As after `is`. Until now it needed a `_` before it, `(_ int)`:

```go
match v {
	(s string)           => s,
	int, int64           => "an integer",
	*User                => "a user",
	[]any                => "a list",
	Option.Some(float64) => "some number",
	_                    => "other",
}
```

It is so in the data of a variant, in the elements of a slice, in the fields of a struct and with several
values too, and in a `match` on an error: `*fs.PathError => retry()`. The name of a type of yours in lower
case is still that of a variable, as any other name: `user` needs `(_ user)`. The error for one that is not
used says it, and the editor writes it. The editor completes the types in all these places.

## Patterns that ask for their type

The pattern of a struct, of a variant or of a text can be for a value of an interface, such as an `any` or an
`error`. It asks whether the value has that type, and looks at what is in it:

```go
match message {
	Join{Room: "go", User: user} => greet(user),
	Timer.Tick(seconds)          => log.Println(seconds),
	$"ping {id int}"             => reply(id),
	_                            => {},
}

if v is User{Age: 30, Name: name} {
	fmt.Println(name)
}
if err is LimitError{Max: max} { // the first one that errors.As finds
	return max
}
```

Until now it needed a variable with the type first, and another `match` or `is` for what is in it.

As in Go, an `any` with a `*User` is not a `User{...}`. It is a `*User{...}`, a pattern for a pointer that is not nil and for
what it points to, which many errors need:

```go
match err {
	nil                                   => {},
	*fs.PathError{Op: "open", Path: path} => log.Println("cannot open", path),
	*json.SyntaxError{Offset: at}         => log.Println("not JSON at the byte", at),
	_                                     => { return err },
}
```

And the pattern of a struct can be for a pointer to one, `p is User{Age: 30}` with a `*User`, also in the fields of
another. It has no `*`, since the type of `p` says it already. It is false if the pointer is nil, and a `match` on it asks for an arm for `nil`:

```go
host := match user {
	nil                             => "there is nobody",
	User{Invited: User{Name: name}} => name,
	User{Name: name}                => $"{name} came alone",
}
```

The editor completes the fields and the variants in all these places.

## Several patterns with the same variables

The patterns of an arm can have variables, if all of them have the same ones with the same types. Until now, each
one needed an arm of its own:

```go
simpler := match e {
	Expr.Add(Expr.Num(0), a), Expr.Add(a, Expr.Num(0)) => a,
	Expr.Mul(Expr.Num(1), a), Expr.Mul(a, Expr.Num(1)) => a,
	_                                                  => e,
}
match path {
	$"/users/{id int}", $"/people/{id int}" if id > 0 => show(id),
	_                                                 => notFound(),
}
```

The variables have the data of the first pattern that has the value. The guard is one for the arm, and it is
evaluated once. In the editor, renaming the variable changes it in all the patterns.

## `@[sql]`: enums that are texts in a database

An enum without data can be the type of a column of text, without its methods `Value` and `Scan` by hand:

```go
@[json, sql]
enum Status {
	Paid @[json: "paid"]
	Sent @[json: "sent", sql: "on its way"]
}

db.Exec($"update orders set status = {Status.Sent:?} where id = {id:?}") // on its way
```

The name in the database is that of `@[sql: "..."]`, or else the one in JSON, or the one of the variant. A name
that no variant has is an error, when it is written and when it is read, and so is a null: for that there are
`sql.Null[Status]` and `*Status`. It works with `database/sql` and with pgx, and in the code of sqlc:
[the README](https://github.com/MARCROCK22/goty#sqlc) says how to use goty with it.

The error of `@[json]` for a value that no variant has says the same as this one now: `7 is not a value of
Status`, and not `7 is not a Status`.

## Fields that can be absent

A `?` after the name of a field says that a value of the struct can have it or not, which is not the same as
having it with nil. In a `PATCH`, a JSON without the email leaves it as it is, and one with `"email": null`
removes it:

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

- To read `p.Name` without asking is an error. A pattern with the field takes only the structs that have it, and
  a `match` asks for an arm for the ones that do not. `p.Name ?? "nobody"` and `p.Name ??= "nobody"` work too, if the
  type of the field cannot be nil.
- A literal with the field and an assignment make it present, also with nil: `UserPatch{Email: nil}`,
  `p.Email = nil`.
- `encoding/json` does not write a field that is absent. A null for a type that cannot be nil, such as that of
  `Name`, is an error when it is read, and not an empty text.
- In Go, the field is a struct with `Set` and `Value`: that is what `.go` files use, and what any library with
  reflection sees. [The specification](https://github.com/MARCROCK22/goty/blob/main/docs/spec.md#fields-that-can-be-absent)
  has what the validator of gin needs to know it.
- It needs Go 1.24 or later in the go.mod file.

## What is fixed

In the editor, the information of a field whose type is a struct has the default values and the attributes of its
fields, and the completions do not offer a package that only the Go code imports, as `json` for an enum with
`@[json]`.

Also in the editor, a file with `s is Shape.Circle(r`, without its last parenthesis, does not lose what there is after
that line. One that ends in `if v is (n int) && !(1 in m`, while somebody writes it, has its information too, and so
has one with a pattern for a variant that is not there, as `Cmd.Runn([name, ...])` or `Cmd.Runn(Args{Dir: dir})`. And all
the names of a file have their information and their definition now, and renaming one changes all the places where it is.
It was not so with these:

- A variant where a variable has the name that Go gives it, as `LevelWarn` for `Level.Warn`:

  ```go
  LevelWarn := 2
  fmt.Println(LevelWarn, Level.Warn)
  ```

- An alias of an enum with a type parameter that nothing says: `P` in `o is P.None`, with
  `type P[T, U any] = Option[T]`.
- The label of a `goto` to a loop that also has a `break` or a `continue` with that label, if something
  in the header of the loop goes before it in Go, as the call in `for i := start()?; i < n; i++`.
- The last pattern of a `match` if the ones before it leave nothing else, as `false` or `off` in
  `match b { true => 1, false => 2 }` and `match b { on => 1, off => 2 }`.
- `true`, `false`, `nil` and the functions of the language, such as `len`, in the default values of
  parameters and fields: `func Dial(host string, retry bool = true)`.
- The type parameters in the methods of an enum with data, as the `T` of
  `func (o Option[T]) Or(other T) T`, and in its messages if it is one of errors, had no definition.
- The data of a variant of an enum of errors, in the expressions of its message, had the information of a
  variable of the Go code at their beginning: `n` in `Many(n int) = strconv.Itoa(n)`.
- A variable whose type has a name that another variable hides had `gotyTmpType1_main` as its type, and now
  it has the real one:

  ```go
  func open(url string) {
  	u := if url != "" { parse(url) } else { nil } // *url.URL
  ```

- The variables of a condition that takes any value, an error, as `p is P{A: a}` for a `P`. And the code after it is no longer
  unreachable for the editor.

And these are of the language, and not only of the editor:

- The variables of a pattern are not in the pattern itself, so a value that is there with the name of one of
  them is the one that is outside. With a constant, as here, it was an error. With the variable of an error,
  as in `(e *fs.PathError, (e))`, goty did not say when the first `e` was not used:

  ```go
  const n = 7
  match pair {
  	Pair.Nums(n int, (n)) => $"{n} and seven"
  	_                     => "other"
  }
  ```

- A type whose array has a length with the syntax of goty that uses the type itself is an error, and goty failed with a
  panic: `type T [go for range T { 1 }]int`.
