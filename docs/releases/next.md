<!-- The notes of the next version. Whoever publishes it completes them and gives the file its name. -->

## Fixes

- A variable with its type in parentheses inside another pattern, `(_, (e *fs.PathError))`, says that a pattern in another
  cannot be in parentheses, as `(_, (n int))` does. With a pointer, it said `undefined: e`, and that its type is not an
  expression. There are messages too for the other places where `e *T` is the product of two constants: an arm with several
  patterns, `Node.Left(p *Tree), Node.Right(p *Tree)`, and `e *fs.PathError =>` without parentheses.
