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
