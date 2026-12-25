<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

A `match` can be on a call with several results, with a pattern for each one: `match strconv.Atoi(text) { (n, nil) => n,
(_, err) => fail(err) }`.

## A `match` on a call with several results

Until now, the results had to be in variables before the match:

```go
	item, err := store.Find(id)
	match (item, err) {
```

Now the call can be the value:

```go
func status(store Store, id string) (int, string) {
	match store.Find(id) {
		(Item{Hidden: true}, nil)     => { return 404, "not here" },
		(item, nil)                   => { return 200, item.Name },
		(_, StoreError.NotFound(key)) => { return 404, $"no {key}" },
		(_, StoreError.Closed)        => { return 503, "try later" },
	}
}

func port(text string) int {
	return match strconv.Atoi(text) {
		(n, nil) if n > 0 => n,
		(_, nil)          => 80,
		(_, err)          => fail(err),
	}
}
```

In Go, the second one is:

```go
func port(text string) int {
	switch n, err := strconv.Atoi(text); {
	case err == nil && n > 0:
		return n
	case err == nil:
		return 80
	default:
		return fail(err)
	}
}
```

- The patterns are those of a `match (a, b)`, and `match` still knows which combination is missing.
- The variables in Go have the names that the arms give them, if they all agree.
- After a `?`, the patterns are for the results before the error: `match load(id)? $"loading {id}" { (name, tags) => ... }`.
- It can be a `go (f(), g())` too, with the results of all its calls, and a `go for`:
  `match go for _, url := range urls { fetch(url) } { (pages, nil) => ..., (_, err) => ... }`.
- `m[k]`, `<-ch` and `v.(T)` are still one value. For their `ok`, declare both before: `v, ok := m[k]`.
- In the editor, the completion offers the patterns of each result, and "Add the missing cases" writes the arms.

## Fixes

- A guard that changes the variable of its arm, as `n if inc(&n)`, changed it for the next arms too, which could take another
  arm than theirs. Now they have the value as it was.
- The variable of an arm, or of an `is`, could have a name that the Go of another arm, or of the `else`, needed for something
  else. With `err`, an `errdefer` there did not run if the result of the function was `err` too. With that of a type, or of a
  result and a `return` without values, or `t` and an `assert`, it was not valid Go.
- `match (go for i, x := range list { ... }) {`, with two variables, was a syntax error.
- A `go for` in the header of a `match`, a `for`, an `if` or a `switch` needs no parentheses:
  `for _, y := range go for x := range list { ... } {`.
