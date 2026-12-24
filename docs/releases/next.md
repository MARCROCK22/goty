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

## What is fixed

In the editor, a type where a value should be, while somebody writes it, no longer leaves the rest of the file without
help: a `?` after one that lacks its type arguments, as `Option?` in the pattern of a `match`, and after a list or a
struct in a condition, as `if n > 1 && []User? {` or `case User{}?:`.

`goty test` and `goty vet` say all the type errors of the tests that use goty's syntax, such as an `assert`, and not only the
first one: ten for each package at most, as `go test` does for those of a test in Go.
