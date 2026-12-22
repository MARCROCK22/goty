# Goty for VS Code

Support for [goty](https://github.com/MARCROCK22/goty) in VS Code:

- The language `goty` for `.gty` files, and `.goty` ones, which are the same.
- `goty-lsp` (gopls, wrapped) for the `.go` and `.gty` files of the project,
  with a single gopls: diagnostics, hover, go to definition, references, rename,
  completion and the rest of gopls also in `.gty` files, which are formatted
  with `goty fmt` (on save, as vscode-go does with `.go` files): it also writes
  the types that goty infers, as in `(u User) string => u.Name`.
- The code actions "Convert error check to ?", `Convert fmt.Sprintf to $"..."` (also for
  `Printf`, `Errorf`, `log.Printf`, `t.Errorf` and the like), "Convert to ??=" (for an
  `if x == nil { x = v }`), `Convert to """` (for a string of several lines between back quotes), "Add the missing cases" (to a `match`) and "Add the required fields" (to the literal of a struct), and in
  completion the variants of enums and the words of goty, such as `errdefer`.
- Saving a `.gty` file converts all its `fmt.Sprintf` and the like. To turn that off:
  `"[goty]": {"editor.codeActionsOnSave": {"source.convertToString": "never"}}`.
- Debugging of `.gty` files with the debugger of vscode-go (Delve).
- "run test" and "debug test" over each test, and the Testing view, with
  coverage, for `_test.go` and `_test.gty` files: they run `goty test`.

It needs `goty` and `goty-lsp`
([how to install them](https://github.com/MARCROCK22/goty/blob/main/docs/install.md));
goty-lsp installs gopls v0.25.0 the first time. To debug, it needs
the Go extension (vscode-go) and `dlv`.

The details, the settings and the limitations are in the section "Editor: VS
Code" of goty's README.
