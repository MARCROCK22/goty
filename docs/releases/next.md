<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

## What is fixed

In the editor, a type where a value should be, while somebody writes it, no longer leaves the rest of the file without
help: a `?` after one that lacks its type arguments, as `Option?` in the pattern of a `match`, and after a list or a
struct in a condition, as `if n > 1 && []User? {` or `case User{}?:`.

`goty test` and `goty vet` say all the type errors of the tests that use goty's syntax, such as an `assert`, and not only the
first one: ten for each package at most, as `go test` does for those of a test in Go.
