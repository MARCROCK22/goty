<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

## An error of an enum where a value goes

A `?` after a variant of an enum of errors returns it from the function. As nothing runs after it, it can be where the
others give a value: on the right of a `??` or a `??=`, in an arm of a `match`, in a branch of an `if`, and as the whole
body of a lambda or of a `go for`:

```go
enum StoreError error {
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Closed                        = "the store is closed"
}

func (s *Store) Price(kind string, id int) (int, error) {
	item := s.items[id] ?? StoreError.NotFound("item", id)?
	price := match kind {
		"book" => 10,
		"pen"  => 2,
		_      => StoreError.NotFound(kind, id)? "pricing",
	}
	return price * item.Count, nil
}
```

In Go, they are the `return` that one writes by hand:

```go
	item, ok := s.items[id]
	if !ok {
		return 0, StoreErrorNotFound{Kind: "item", Id: id}
	}
```

- It takes a context, as any other `?`.
- After a variable of the type of the enum, `e?`, it returns the error if there is one. The variable can be nil, so that has
  no value and is only a statement, as `err?`.
- A pointer to a type that implements `error`, such as a `*ConfigError`, still cannot have a `?`: a nil one is not a nil
  `error`.

## `?` after a call that returns an enum of errors

The last result of the call can be an enum of errors, and not only `error`. A function can then say in its signature
which errors it has, and who calls it returns them as any other:

```go
func parse(text string) (Line, ParseError) { ... }

func total(text string) (int, error) {
	line := parse(text)? $"line {text:q}"
	return line.Count * strconv.Atoi(line.Price)?, nil
}
```

It works too with `go (parse(a), parse(b))?`, in a `go for`, and with a `use`. The last result of the function with the `?` still has
to be `error`.

This changes what a `go for` with a `?` does if a `return` in its body has only an enum of errors. It was a value of the list, and
now it is the error of the element, which the `?` returns:

```go
	go for _, text := range texts {
		log(text)?
		return check(text) // func check(text string) ParseError
	}?
```

For a list of them, as before, take the error in place of the `?`: `errs, err := go for ...`. In a loop that is a statement
and has no `?`, that `return` is now an error of goty, because what it gives would be lost.

## `panic` where a value goes

A call of `panic` could already be an arm of a `match`. Now it can also be on the right of a `??` or a `??=`, and in a branch
of an `if`, for what can only be missing if the program is wrong:

```go
	handle := handlers[name] ?? panic($"no handler {name:q}")
	size := if n >= 0 { n } else { panic($"bad size {n}") }
```

In Go:

```go
	handle := handlers[name]
	if handle == nil {
		panic(fmt.Sprintf("no handler %q", name))
	}
```

## What is fixed

A line break after `is` or `in` was a syntax error if the line after it had an `if` that is a value: after a `&&` or a `||`,
or with a `:=` in another argument, as in `f(shape is`, and then `Shape.Circle(_), if n := count(); n > 1 { "many" } else { "one" })`.

The comments in the parentheses of a `?`, an `if`, a `match` or a `??`, as in `n := (/* why */ parse(text)?)`, and those between a
call and its `?`, are in the Go code. They were lost.

In the editor, a type where a value should be, while somebody writes it, no longer leaves the rest of the file without
help: a `?` after one that lacks its type arguments, as `Option?` in the pattern of a `match`, and after a list or a
struct in a condition, as `if n > 1 && []User? {` or `case User{}?:`.

`goty test` and `goty vet` say all the type errors of the tests that use goty's syntax, such as an `assert`, and not only the
first one: ten for each package at most, as `go test` does for those of a test in Go.
