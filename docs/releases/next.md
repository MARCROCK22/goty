<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

- **A type alone after `is`** asks whether a value has it, without a name for it. It is short for
  `v is (_ int)`, which still works, for any type:

  ```go
  if v is string || v is []byte {
  	return "text"
  }
  if err is *fs.PathError || err is fs.ErrClosed { // errors.As for a type, errors.Is for a variable
  	return "a problem with a file"
  }
  ```

  `v` keeps its type. To use the value with the other one, it needs a name, as before:
  `v is (n int) && n > 0`.

- **`??=`** gives a value to what has none, and its right runs only then:

  ```go
  func NewClient(opts *Options) *Client {
  	opts ??= &Options{}
  	opts.Log ??= slog.Default()
  	opts.Headers ??= map[string]string{}
  	opts.Headers["User-Agent"] ??= "goty" // if the map does not have the key
  	...
  }

  func (c *Client) User(id int) (*User, error) {
  	c.users[id] ??= c.fetch(id)?
  	return c.users[id], nil
  }
  ```

  What is missing is the same as for `??`. The code action "Convert to ??=" of the editor turns an
  `if x == nil { x = v }` into it.

- **Patterns that take a text apart.** A string with values in a `match`, or after `is`, does the
  opposite of what it does as a value:

  ```go
  func parse(line string) Line {
  	return match strings.TrimSpace(line) {
  		"", $"#{_}" => Line.Comment,
  		$"{at time.Time} {method} {path} {status int}" if status >= 100 =>
  			Line.Request(at, method, path, status),
  		$"{at time.Time} [{level Level}] {service}: {text}" => Line.Log(at, level, service, text),
  		other => Line.Other(other),
  	}
  }

  if header is $"{name}: {value}" && strings.EqualFold(name, "host") {
  	return value
  }
  ```

  Each variable takes the text up to the first place where what comes after it is. With a type, it
  is read as one: numbers and booleans with `strconv`, `time.Duration`, and any type with
  `UnmarshalText`, such as `time.Time`, `netip.Addr` or an enum with `@[json]`. If it cannot be, the text
  does not have the pattern, and the next arm has its chance. The Go code is the `strings.Cut` and
  `strconv.Atoi` that one would write.

- **Texts of several lines without their indentation**, between `"""`:

  ```go
  func search(ctx context.Context, db *sql.DB, f Filter) (*sql.Rows, error) {
  	return db.QueryContext(ctx, $"""
  		select id, total
  		from orders
  		where customer_id = {f.Customer:?}
  		  and total > {f.Min:?}
  		limit {f.Limit:?}
  		""")
  }

  const usage = """
  	usage: tool [flags]

  	  -n   how many
  	  `-v`  say more
  	"""
  ```

  What all the lines have at the beginning is not in the text, and nothing in it is an escape. `"""` is
  a constant, as any other string literal, and `$"""` has values, as `$"…"`. `goty fmt` moves the lines
  with the code, and the code action `Convert to """` of the editor changes a string between back
  quotes to one.

- **`go for`** runs the body of a loop for all the elements of a list at the same time, waits for them, and
  has their values in the order of the list. `go(8) for` runs 8 at the same time at most:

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

  `return` and `?` in the body are for its element, and the `?` after it returns the first error in the
  order of the list. With a limit, no other element starts after an error. A variable from out of the
  body cannot get a value in it, since all the elements would do it at the same time. The Go code is the
  `sync.WaitGroup` with a slice for the values and another one for the errors that one would write.

- The editor offers types after `is` if the value is of an interface.

## What changes in code for v0.8.0

- The name of a type of Go alone in a pattern is an error. It was a variable with that name,
  which has any value, so this compiled, and said "the number a" for the text `a`:

  ```go
  text := match v {
  	int => $"the number {int}"
  }
  ```

  It is `(n int) =>`, or `(_ int) =>` without the value, and in another pattern `_ int`, as in
  `Option.Some(_ string)`. The code action "Write (_ int)" of the editor does the second. A name
  of your own, as `user =>`, is still a variable, also if there is a type with that name.

## What is fixed

- The type of a variable in a pattern can be in parentheses: `(_ [](int))`.
- In `if v is (x T) { ... } else { ... }`, an `x` in the `else` was the variable of the pattern, and not
  the one that the function has with that name.
- In the editor, a condition with an error after `is` and an `else` no longer leaves the rest of the
  file without help, and the name in `ok := v is ...`, or the value after it, has its information.
- `return f(g()?)`, with an `f` that has several results, did not compile in the block of a loop that has
  a `use`.
- A lambda alone as a statement, as `() => 1`, is an error where it is, and not one of the Go code.
- In `for ...; v is int; post { ... }`, what a function in `post` declares with the name of something from
  out of the loop could give Go code that does not compile.
