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
- In the editor, a condition with an error after `is` and an `else` no longer leaves the rest of the
  file without help, and the name in `ok := v is ...`, or the value after it, has its information.
