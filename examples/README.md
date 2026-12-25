# Examples of goty

Small programs for each feature of [goty](../README.md). Each one can be run from this
directory, and has at its end what it prints:

```sh
git clone https://github.com/MARCROCK22/goty
cd goty/examples
goty run ./match/derivative
goty run ./programs/language
goty test ./...
```

They are written as `goty fmt` leaves them, with the types of the parameters of the
lambdas, of the variables of the patterns and so on. They can be missing: `u => u.Name` is
the same as `(u User) string => u.Name`. To see the Go that goty makes of one, run
`goty export ./match/derivative` and look at the `.go` files that it writes there, or
`goty export -o ../../examples-in-go` for a copy of all of them that go runs.

In VS Code, open this directory with [the extension](../docs/install.md#2-vs-code).

## `if` as an expression

- [basics](if-expressions/basics/main.gty): the places where it can be.
- [shipping](if-expressions/shipping/main.gty): the price of an order.
- [settings](if-expressions/settings/main.gty): values by default, with a variable for the
  branches.
- [fizzbuzz](if-expressions/fizzbuzz/main.gty): branches of different types.

## `?` to return errors

- [config](errors/config/main.gty): reading a file of settings, with contexts.
- [enum](errors/enum/main.gty): the errors of a store in an enum, with their messages, a function
  whose result is that enum, and a `match` that gives a status of HTTP to each one.
- [sentinel](errors/sentinel/main.gty): `errors.Is` and `errors.As` still find the error, and
  so does a match on it. A `?` after a variant of the enum returns it if something is not in a map.
- [typed](errors/typed/main.gty): functions that say in their signature which errors they have, those of
  an enum, so a `match` on one needs no `_`.
- [cleanup](errors/cleanup/main.gty): files, and deferred calls.
- [chaining](errors/chaining/main.gty): several calls that can fail in an expression.
- [goroutines](errors/goroutines/main.gty): in the body of a `go for`, for one of its elements.
- [value](errors/value/main.gty): after an error in a variable, from a channel or in a field.
- [wrap](errors/wrap/main.gty): a function after the `?`, which gives the error to return, and a
  `match` on the error that finds it, and the text that `strconv` could not read.

## `errdefer` to undo after an error

- [files](errdefer/files/main.gty): a file that has all that it should, or is not there.
- [transaction](errdefer/transaction/main.gty): money that moves between accounts, or does
  not.
- [services](errdefer/services/main.gty): in a loop, to stop the ones that had started.
- [order](errdefer/order/main.gty): together with `defer`, and with the values of which
  moment.

## `use` to close a value at the end of its block

- [find](use/find/main.gty): compressed files in a loop, each one closed before the next.
- [full](use/full/main.gty): a disk without space, whose error comes when the file is closed.
- [locks](use/locks/main.gty): a type to lock a mutex for a part of a function.

## `go (...)` for several calls at the same time

- [page](go/page/main.gty): what several services say, with a `?` for all of them and a
  context that stops them.
- [checks](go/checks/main.gty): several checks of a text, with all their errors.

## `go for` for all the elements of a list at the same time

- [links](go/links/main.gty): the pages of a site, three at a time, and what each one says in the
  order of the list.
- [goroutines](errors/goroutines/main.gty): the `?` in the body and the one after it.
- [locks](use/locks/main.gty): several that take from the same place, which a mutex locks.

## `?.`, `??` and `??=` for what can be missing

- [profile](nil/profile/main.gty): JSON, where almost everything can be nil.
- [settings](nil/settings/main.gty): values by default, from several places.
- [list](nil/list/main.gty): a linked list, and the calls that a nil skips.
- [environment](nil/environment/main.gty): calls that return an error or a bool, when a
  value by default is enough.
- [contacts](nil/contacts/main.gty): together with the `?` for errors.
- [client](nil/client/main.gty): options that are all optional, and a map with what was asked for,
  with `??=`.

## Default values of parameters

- [connect](defaults/connect/main.gty): the settings that a call does not need to say.
- [tree](defaults/tree/main.gty): what only the calls of a function to itself need.
- [report](defaults/report/main.gty): the functions of
  [another package](defaults/report/text/text.gty).

## Names of arguments

- [email](names/email/main.gty): functions with many parameters, where a call says some.
- [standard](names/standard/main.gty): the functions of the standard library, such as
  `time.Date`.
- [drawing](names/drawing/main.gty): the data of an enum, and the order in which the
  arguments are evaluated.

## Required fields and default values of fields

- [server](fields/server/main.gty): the settings of a server, also from JSON.
- [widgets](fields/widgets/main.gty): the fields of embedded structs.
- [cases](fields/cases/main.gty): structs without a name, as those of the table of a test, and
  generic ones.
- [client](fields/client/main.gty): the structs of
  [another package](fields/client/api/api.gty), also those that only it can make.

## Fields that can be absent

- [patch](fields/patch/main.gty): the body of a request that changes only what it has, where a
  null is not the same as nothing.
- [settings](nil/settings/main.gty) and [contacts](nil/contacts/main.gty), of the section on nil,
  have some too.

## Interfaces that a type has to implement

- [cache](implements/cache/main.gty): two generic stores, one in front of the other.
- [stream](implements/stream/main.gty): a type around an `http.ResponseWriter` that would lose
  its `Flush`.
- [A driver of SQL](sql/orders/fake/fake.gty), with interfaces that `database/sql` looks for
  when the program runs.

## Enums

- [levels](enums/levels/main.gty): integers with names.
- [permissions](enums/permissions/main.gty): bits, with the values and the type that you
  choose.
- [flags](enums/flags/main.gty): bits that goty counts, of which a value can have several.
- [json](enums/json/main.gty): enums with names in JSON.
- [machine](enums/machine/main.gty): the instructions of a small computer, with a match on each
  one and what is on its stack.
- [shapes](enums/shapes/main.gty): variants with data, and methods.
- [option](enums/option/main.gty): generic enums, for what can be missing or fail.
- [tree](enums/tree/main.gty): a binary search tree, with data of its own type.
- An enum in the data of another is in [nested](match/nested/main.gty), with the patterns to
  read it.

## `match`

- [values](match/values/main.gty): constants, conditions, runes and booleans.
- [calculator](match/calculator/main.gty): evaluating and writing expressions.
- [loops](match/loops/main.gty): `continue`, `break` and `return` in the arms of a match that
  is in a loop.
- [events](match/events/main.gty): as a statement, for the events of an editor.
- [blocks](match/blocks/main.gty): arms that need several statements for their value.
- [nested](match/nested/main.gty): enums in the data of other enums, and patterns for all
  the levels at once.
- [derivative](match/derivative/main.gty): more patterns in patterns, for the rules of
  algebra.
- [door](match/door/main.gty): a state machine, which looks at two values at once.
- [hands](match/hands/main.gty): rock, paper, scissors, with a match on the hands of both
  players, and one on two booleans.
- [results](match/results/main.gty): calls with several results, as a value and its error, with a pattern for
  each one.
- [routes](match/routes/main.gty): the parts of a path, in a slice, and the fields of an order.
- [json](match/json/main.gty): a match on the type of what `encoding/json` decodes into an
  `any`, and `is` for an object with a name.
- [inbox](match/inbox/main.gty): messages of any type, with patterns for structs, pointers to them,
  variants and texts, and a match on a pointer that can be nil.

## `is`

- [shapes](is/shapes/main.gty): questions about one variant, where a `match` would need an
  arm for the others.
- [orders](is/orders/main.gty): an enum in a struct in another enum, and a call that can fail.
- [list](is/list/main.gty): loops that go on while a value is a variant.
- [precedence](is/precedence/main.gty): a parser of arithmetic, which asks what the next
  token is.
- [types](is/types/main.gty): the types of what `encoding/json` decodes, and that of an error,
  without a name for the value.

## `in`

- [access](in/access/main.gty): slices of names, numbers and variants of an enum, also in the
  arms of a `match`.
- [words](in/words/main.gty): the keys of maps, whatever their values are, and a loop.
- [draw](in/draw/main.gty): the elements of slices and arrays.

## Lambdas

- [sorting](lambdas/sorting/main.gty): with the functions of `slices` and `strings`.
- [pipeline](lambdas/pipeline/main.gty): map, filter, reduce and group.
- [server](lambdas/server/main.gty): the handlers of a web server.
- [closures](lambdas/closures/main.gty): functions that make functions.
- [sequences](lambdas/sequences/main.gty): iterators.

## Strings with values inside

- [formats](strings/formats/main.gty): what can be in the braces.
- [table](strings/table/main.gty): an invoice in columns.
- [page](strings/page/main.gty): HTML, in several lines between `"""`, without their indentation.
- [errors](strings/errors/main.gty): as what a `?` says about an error.
- [log](strings/log/main.gty): as patterns, which take the lines of a log and the paths in it apart.

## Values in SQL

- [orders](sql/orders/main.gty): a search and a transaction, with values that are arguments of
  the query. [A driver](sql/orders/fake/fake.gty) that has no database prints what one gets.
- [status](sql/status/main.gty): an enum that is a column of text, with its names in JSON.

## `assert` in tests

These are packages with tests, for `goty test ./assert/...`:

- [cart](assert/cart/cart_test.gty): comparisons, messages, and a function for tests.
- [commands](assert/commands/commands_test.gty): with `is`, for what a parser returns.
- [queue](assert/queue/queue_test.gty): in a lambda, in a fuzz test and in a benchmark.

## With Go

- [both](mixed/both/main.go): what a `.go` file can use of
  [a `.gty` file](mixed/both/features.gty) of its package, and the other way round.
- [inventory](mixed/inventory/main.go): a package with `.go` and `.gty` files.
- [library](mixed/library/main.go): a program in Go that uses
  [a library in goty](mixed/library/geometry/geometry.gty), with the
  [file that `goty export` wrote](mixed/library/geometry/geometry.go).
  `go run ./mixed/library` works too.
- [app](mixed/library/app/main.gty): a program in goty that uses the same library, with its
  enum as such.
- [testing](mixed/testing/roman.gty): a package with
  [tests in goty](mixed/testing/roman_test.gty), a fuzz test, a benchmark and an example
  among them. `goty test -cover ./mixed/testing` measures their coverage.

## All together

- [tasks](programs/tasks/main.gty): a list of things to do, with its commands.
- [ledger](programs/ledger/main.gty): the movements of some accounts, from JSON.
- [language](programs/language/main.gty): an interpreter, with its
  [lexer](programs/language/lex.gty), its [parser](programs/language/parse.gty) and its
  [evaluator](programs/language/eval.gty). The functions of each one return an enum with its errors.
