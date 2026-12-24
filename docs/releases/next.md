<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

A function can say in its signature all the errors that it has, `func (e Env) Int(name string) (int, EnvError)`, and use
`?` inside. And the left of a `??` can be a call of one: `env.Int("PORT") ?? 8080`.

## `?` in a function that returns an enum of errors

In v0.11.0, a `?` could come after a call whose last result is an enum of errors, but the function with the `?` had to
return an `error`. Now it can return the enum:

```go
enum EnvError error {
	Missing(name string)        = $"{name} is not set"
	Bad(name string, err error) = $"{name}: {err:w}"
}

func (e Env) Text(name string) (string, EnvError) {
	return e[name] ?? EnvError.Missing(name)?, nil
}

func (e Env) Int(name string) (int, EnvError) {
	text := e.Text(name)? // its error is an EnvError
	return strconv.Atoi(text)? err => EnvError.Bad(name, err), nil
}
```

In Go:

```go
func (e Env) Int(name string) (int, EnvError) {
	text, err := e.Text(name)
	if err != nil {
		return 0, err
	}
	tmp1, err1 := strconv.Atoi(text)
	if err1 != nil {
		err := err1
		return 0, EnvErrorBad{Name: name, Err: err}
	}
	return tmp1, nil
}
```

- Who calls it knows all its errors, so a `match` on one needs no `_`, and does not compile if the enum has a new one some
  day.
- A `?` alone is for the errors of that enum: those of a call, of a variable, `err?`, of a variant, `EnvError.Missing(name)?`,
  and of all the calls of a `go (f(), g())?`.
- Any other error needs a function after the `?` that says which one of the enum it is. A context that is a string is an
  error there, because it makes another error, with `fmt.Errorf`.
- An `errdefer`, and a `use` whose `Close` returns an error, still need a function whose last result is `error`.

## `??` after a call that returns an enum of errors

```go
	port := env.Int("PORT") ?? 8080
	host := env.Text("HOST") ?? "localhost"
```

It is what it was for a call that returns an `error`: if there is one, the value is the right side, and the error is lost.

## In the editor

"Convert error check to ?" also takes the `if err != nil` of an error that is an enum, and those of the functions that return
one.

## Fixes

- In a `.go` file, a block with only a name after a header that ends in one, `if A{A}`, was a syntax error. It is one in a `.gty`
  file, where `A{A}` looks like a literal, but for Go the syntax is right, and what it says is that `A` is not used.
- A generic function after a `?` whose type arguments come only from what the function around returns, as
  `func as[E error](err error) E`, was right for goty, but its Go did not compile.
- For `errs?`, with a channel of an enum of errors, the message says to write `(<-errs)?`, as with one of `error`.
