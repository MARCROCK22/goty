<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->
Patterns for the parts of slices and structs, enums of errors, values that are arguments of a query
of SQL, several calls at the same time, variables that are closed at the end of their block, and
types that say which interfaces they implement.
There is a new keyword, and a query needs a format for its values: see
[what changes in code for v0.7.0](#what-changes-in-code-for-v070).

- **Patterns for slices and structs**: `match args { ["add", name, ...rest] => ..., _ => ... }` and
  `user{Role: "admin", Name: n} => n`.
- **Enums of errors**, `enum StoreError error { NotFound(id int) = $"no order {id}" }`, whose
  variants are errors that a `match` on any error finds.
- **Values in queries of SQL**: ``db.Query($"select * from orders where id = {id:?}")`` gives `id`
  to the database as an argument. `{id:$}` writes `$1`, for Postgres.
- **Several calls at the same time**: `user, orders := go (api.User(id), api.Orders(id))?` waits
  for all of them, and has their results.
- **`use`** closes a value at the end of its block, such as each turn of a loop, and its error
  is not lost: `use f := os.Open(path)?`.
- **`@[implements: io.Reader, io.Closer]`** before a type or an enum is an error if it does not
  implement them.

## What changes in code for v0.7.0

- **`use` is a keyword in `.gty` files**: nothing can have it as its name. `.go` files do not
  change, also those of a package with `.gty` files, but goty cannot use what they declare with that
  name.
- **A value in a query of SQL needs a format**: `db.Query($"... where id = {id}")` is an error,
  because what `id` has would be SQL. `{id:?}` or `{id:$}` makes it an argument, and `{order:s}` says
  that its text is part of the query on purpose. A constant needs none.

## What is fixed

- With an error of syntax in a file, goty could show another one of its package before it, such as
  an import that is not used.
- goty stopped with a panic at a constant too large, as in `var p P = 1 << 600`, if its type is
  declared with one that does not exist, as in `type P Q` without a `Q`. The type checker of Go has
  the same mistake.
- `goty fmt` needed two runs to line up the arrows of a `match` with a line break in the brackets of
  a pattern.
