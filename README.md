# goty

goty is a drop-in replacement for the `go` command that also understands
`.goty` files. Phase 0: goty has no syntax of its own yet, so a `.goty` file is
pure Go. The goal of this phase is to show that **all Go code works the same
with goty** before adding anything on top.

```sh
go install ./cmd/goty

goty run main.goty
goty build ./...
goty test -cover ./...
goty fmt ./...       # formats the .go and .goty files
goty mod tidy        # sees the imports of the .goty files
goty env GOPATH      # commands that load no packages go straight to go
```

The plan for phase 1 (goty's own syntax, a VS Code extension) is in
[`docs/PLAN.md`](docs/PLAN.md), and the specification of the language in
[`docs/spec.md`](docs/spec.md).

## How it works

For the commands that load packages (`build`, `install`, `list`, `run`,
`test`, `vet`, `get`, `mod tidy`, `mod vendor`, `mod why`, `work sync` and
`work vendor`), goty translates every `NAME.goty` in the module (or the
workspace) and on the command line, and passes it to `go` with `-overlay`: `go`
sees a virtual `NAME.go` next to each `.goty` file. That way `goty mod tidy`
keeps the requirements that only `.goty` files use. `fix`, `generate` and
`clean` accept `-overlay` too, but they would act on the virtual files: they go
to `go` untouched, like everything else. Nothing is written into your project.
The translation starts with a `//line` directive, so that errors, panics and
test logs point at the `.goty` file. If the `.goty` file has `//line` or
`/*line*/` directives of its own with a relative path, they are rewritten as
absolute, relative to the directory of the `.goty` file, which is how go
resolves them in a `.go` file.

If you pass an `-overlay` of your own, goty merges it with its own, and the
`.goty` files in it count as if they were on disk, as go treats any file of an
overlay: a `.goty` file that exists only in the overlay is translated, one that
the overlay deletes is not, and a `.go` file that the overlay deletes makes room
for the translation of the `.goty` file with the same name. The unsaved files
that editors send work this way too. A `.goty` file from the overlay is
translated under the name of its backing file, as go compiles a `.go` file from
an overlay: errors name that file, its relative `//line` directives are resolved
against its directory, and `go vet`, which reads the files of cgo packages again
from disk, finds it (`e2e/testdata/overlay_goty_cgo_vet.txtar`).

### Coverage

`goty test -cover` (and `-coverprofile`, `-coverpkg`, `goty build -cover`...)
measures `.goty` files, and the profile names them. go instruments packages with
its `cover` tool, which reads the files from disk and ignores `-overlay`; goty
passes `-toolexec` to `go` to run in its place, and instruments the packages
with `.goty` files itself, with a fork of `cover` (`internal/cover`) that writes
the positions of the `.goty` file. go's own tool instruments the packages
without `.goty` files. `goty tool cover -func` and `-html` also find the
packages made only of `.goty` files.

## goty fmt

`goty fmt [packages or files]` formats `.go` and `.goty` files as `go fmt` does
`.go` files: it rewrites them and says which ones it changed. With pure Go, the
result is that of gofmt, byte for byte. Besides the flags of `go fmt`, it takes
those of gofmt (`-l`, `-w`, `-d`, `-e`, `-s`, `-r`), files from any directory,
and `-` for standard input; `goty help fmt` explains them. In a project without
`.goty` files, and without those flags, it runs `go fmt` as it is.

## Editor: goty-lsp

```sh
go install ./cmd/goty-lsp
```

`goty-lsp` is a language server (LSP) for `.go` and `.goty` files that wraps
gopls: a single gopls serves the whole project. goty-lsp opens each `NAME.goty`
of the workspace in gopls as a virtual `NAME.go` with its translation, keeps it
up to date as you edit it or it changes on disk, and changes the names in the
messages: the editor only sees `.goty`, gopls only sees `.go`. Real `.go` files
pass through untouched. Diagnostics, hover, go to definition, references,
rename, completion and the rest of gopls work in `.goty` files this way.
goty-lsp formats `.goty` files itself, like `goty fmt`.

goty-lsp opens the `.goty` files of the workspace folders and, like gopls with
its `expandWorkspaceToModule` setting (on by default), those of the main modules
of each folder, even outside of it: the module that contains it or the modules
of its `go.work`. It skips what go skips (`testdata`, `vendor`, directories that
start with `.` or `_`). It opens `.goty` files from elsewhere only while the
editor has them open. gopls loads the workspace when it starts, before it has
the virtual files, so goty-lsp makes it load again with them: it opens in gopls
a virtual file `.goty-lsp/vendor/modules.txt` (gopls loads everything again when
a `vendor/modules.txt` changes), which is never written to disk and which
goty-lsp closes when there are no `.goty` files left. As gopls has all the
virtual `.go` files open, goty-lsp removes from the `.goty` files that the editor
does not have open what gopls only shows in open files: hints, and warnings
about files outside of any package.

goty-lsp uses gopls v0.25.0, the version it is tested with. It looks for it in
`GOTY_GOPLS` and in the user's cache directory
(`~/.cache/goty/gopls/v0.25.0/gopls` on Linux); if it is not there, it installs
it there with `go install`. The arguments of `goty-lsp` go to gopls, and
`GOTY_LSP_TRACE=FILE` saves all the messages in both directions. If `NAME.goty`
and `NAME.go` both exist, goty-lsp marks the error in the `.goty` file and leaves
the `.go` file to gopls.

Any editor with an LSP client can use `goty-lsp` as the server for `.go` and
`.goty` files.

## Editor: VS Code

The extension is in `editors/vscode`. It is not published on the Marketplace: CI
packages it on every change (artifact `goty-vsix` of the "VS Code extension"
job), or you can package it by hand:

```sh
go install ./cmd/goty ./cmd/goty-lsp
cd editors/vscode && npm ci && npm run compile && npm run package
code --install-extension goty.vsix
```

- It gives `.goty` files the language `goty` (with Go's highlighting; each new
  syntax will bring its own) and starts `goty-lsp` for `.go` and `.goty` files,
  `go.mod` and `go.work`. `.goty` files are formatted on save and indented with
  tabs, as vscode-go does with `.go` files. It looks for `goty-lsp` and `goty` in
  PATH, `GOBIN`, `GOPATH/bin` and `~/go/bin`, or where the settings
  `goty.lspPath` and `goty.path` say. The settings of gopls go in `"gopls"`, as
  with vscode-go.
- In a workspace with `.goty` files, it turns off the language server of
  vscode-go (`"go.useLanguageServer": false` in the workspace settings, that is,
  in `.vscode/settings.json`) so that a single gopls serves everything;
  vscode-go may ask, once a month at most, why it was turned off.
  `"goty.disableGoLanguageServer": false` avoids that, but then there are two
  gopls, and the one of vscode-go marks as undefined what `.goty` files declare.
- Debugging, with vscode-go and Delve: a normal launch configuration of
  vscode-go (`"type": "go"`) builds with goty. The extension puts first in
  Delve's PATH a directory of its own with a `go` that is goty (a link; a copy on
  Windows), and goty, when it looks for the real `go`, skips itself. As the
  translation of each `.goty` file starts with a `//line` directive, the binary
  points at the `.goty` files: breakpoints, steps and the stack are in them. It
  takes a `.vscode/launch.json`, because vscode-go only makes a configuration on
  its own when the active file is a `.go` file:

  ```json
  {
    "version": "0.2.0",
    "configurations": [
      {
        "name": "app",
        "type": "go",
        "request": "launch",
        "mode": "debug",
        "program": "${workspaceFolder}/app"
      }
    ]
  }
  ```

## Tests

| Suite | What it checks | How to run it |
|---|---|---|
| `internal/syntax` | goty's parser and printer (forks of `go/parser` and `go/printer`) give, for Go code, the same tree, the same errors and the same format as go on every `.go` file in `$GOROOT`; differential fuzzing against go | `go test ./internal/syntax` |
| `internal/srcmap` | The position map between a `.goty` file and its translation; fuzzing of its properties | `go test ./internal/srcmap` |
| `internal/transpile` | The translation is the identity but for relative `//line` directives, and its position map is right; golden tests in `testdata/golden` (`-update` to write them again); in the more than 11,000 `.go` files of `$GOROOT` only those directives change | `go test ./internal/transpile` |
| `internal/gofmt`, `internal/diff` | `goty fmt` gives for every `.go` file in `$GOROOT` the same output as gofmt (format, `-s`, diffs, list, errors), and for a sample of them with the other flags; gofmt's own tests | `go test ./internal/gofmt ./internal/diff` |
| `internal/cover` | The fork of `cover` instruments the packages of the standard library and of `cmd` exactly, byte for byte, as go's tool does, in all three modes | `go test ./internal/cover` |
| `internal/driver` | Reading arguments as `go` does (`-C`, `-overlay`, `-toolexec`, `-args`, files of `go run`), `GOFLAGS`, finding `.goty` files, conflicts, the stderr filter, which files `goty fmt` formats | `go test ./internal/driver` |
| `e2e` | The whole binary on small projects: one scenario per file `testdata/*.txtar`; and the same coverage and `fmt` commands with go in a module of `.go` files and with goty in the same module with `.goty` files, which must do the same | `go test ./e2e` |
| `internal/lsp` | goty-lsp: the proxy against a fake gopls (virtual files, renaming of URIs, progress, diagnostics, folders), against the real gopls (`TestGopls*`: diagnostics, reloading the workspace), and reading JSON-RPC messages, with fuzzing (`FuzzParseMessage`). `TestLatency` measures how much goty-lsp adds to gopls in a pure Go project | `go test ./internal/lsp` (the `TestGopls*` tests are skipped without gopls v0.25.0; `GOTY_REQUIRE_GOPLS=1` installs it) and `GOTY_LATENCY=1 go test -run TestLatency -v ./internal/lsp` |
| `internal/parity` | Parity with gopls: runs the marker and integration tests of gopls v0.25.0 against gopls and against goty-lsp, with every `.go` file of the test project turned into a `.goty` file, and compares them test by test; the known differences, with their reason, are in `internal/parity/known.txt` | `go run ./internal/parity` (about 40 minutes on 4 cores; CI splits it into 6 jobs) |
| `editors/vscode` | The extension in a real VS Code: the language of `.goty` files, errors of a closed `.goty` file, hover and definition from a `.go` to a `.goty` file, gopls commands, formatting, vscode-go's server turned off, and a breakpoint and a step in a `.goty` file with Delve | `cd editors/vscode && npm ci && npm run compile && GOTY_VSCODE_GO=1 xvfb-run -a npm test` (downloads VS Code and vscode-go into `.vscode-test`; needs `dlv`) |
| `conformance` | goty against go with real code: the compiler's test corpus (`$GOROOT/test`) and the tests of the standard library packages with their `.go` files turned into `.goty` files, in two ways: copied out of GOROOT (`TestStdPackagesAsGoty`) and in place, with an `-overlay` that deletes each `NAME.go` and adds `NAME.goty` without writing into GOROOT (`TestStdPackagesInGOROOT`) | `go test ./conformance` (a sample) or `GOTY_CONFORMANCE=full go test -timeout 120m ./conformance` |

`go test ./...` runs everything with the conformance sample (about a minute on 4
cores; somewhat more the first time, while the cache of the suites fills up).
`-short` skips the slow suites. The fuzzers (`FuzzParserMatchesGoParser`,
`FuzzApply`, `FuzzTranslate`) run for 5 minutes each in CI; locally,
`go test -run '^$' -fuzz NAME PACKAGE`.

`e2e` and `conformance` do not use your go cache but one of their own, in
`goty-tests/` inside the user's cache directory (`~/.cache/goty-tests` on
Linux): `go run` keeps in the cache every executable it links, and a full run
would leave several GB there. Compiled packages are kept between runs, and
executables are deleted during and at the end of each one; if the cache is over
1 GB when a run ends, it is emptied. A run uses instead a temporary cache,
slower, which is deleted at the end, if another run of the same suite is using
the shared one, and always on systems without `flock` such as Windows. You can
delete the directory at any time.

The known differences with go are listed in
`conformance/testdata/known_differences.txt`; the suite fails if an entry is no
longer true, so that the list does not go stale. Some tests of the standard
library depend on the timing of the machine (`TestDeltaProfile` of
`net/http/pprof` skips itself if a 20 ms burst leaves no trace in the mutex
profile); so if go and goty differ in `TestStdPackagesInGOROOT`, both run again,
goty first, and the difference only counts if it happens again. goty only
changes what go compiles, so a difference caused by goty always happens again.

## Known limitations

- `goty fmt` and the instrumentation of `-cover` are those of go1.27.4: in a
  project that uses another version of go (the `toolchain` directive), `.goty`
  files are formatted and instrumented with them, and the `.go` files of packages
  without `.goty` files with those of the other version.
- With `-toolexec`, go runs its tools with your command, but the instrumentation
  of packages with `.goty` files, which goty does itself, does not go through it.
- In the editor, `.goty` files are always formatted like gofmt: the `gofumpt`
  setting of gopls only applies to `.go` files.
- `goty run` shows, in compile errors with a secondary position, the position in
  the temporary translation in brackets. The other commands remove it; `run`
  cannot filter stderr without taking the terminal away from the program
  (`e2e/testdata/known_limitation_run_secondary_position.txtar`).
- Only the `.goty` files of the main modules are translated (the current module
  or those of its `go.work`), not those of dependencies: neither in the module
  cache (`-overlay` cannot replace files under `GOMODCACHE`) nor in the local
  directory of a `replace`. Libraries must publish `.go` files; to work with
  several modules of your own, use a `go.work`. The same goes for the editor.
- `go generate` does not run on directives inside `.goty` files.
- `go list` shows the virtual name `NAME.go`.
- At run time (`runtime.Caller`, panics, test logs), the positions of a `.goty`
  file that comes from an `-overlay` name its backing file; go, for a `.go` file
  of an overlay, names the virtual path of the `.go` file. In compile errors both
  name the backing file (`e2e/testdata/overlay_goty_compile_error.txtar`).
- In the editor, gopls does not analyze cgo in files that are not on disk, and
  the virtual `.go` files never are: in a `.goty` file with `import "C"`, the
  warnings of the `cgocall` analyzer are missing (gopls does the same with an
  unsaved `.go` file).
- In the editor, completion of import paths (`import "module/..."`) does not
  offer the packages made only of `.goty` files: gopls looks on disk for
  directories with `.go` files.
- In the editor, the gopls commands that need everything saved (vendor, running
  tests and benchmarks from gopls, `go generate`, govulncheck and the fix that
  changes the `go` directive) fail with "All files must be saved first" if the
  workspace has `.goty` files: the virtual `.go` files are not on disk. The list
  of unsaved files includes the virtual `.goty-lsp/vendor/modules.txt`.
  `go mod tidy` from the editor does work.
- In the editor, gopls passes its overlay to `go list` and `go mod`, but not to
  `go get`: "Upgrade transitive dependencies" (`go get -u ./...`) does not see the
  packages made only of `.goty` files. In the terminal, `goty get -u ./...` does.
- In the editor, organizing imports does not see what the other `.goty` files of
  the package import: gopls reads the other files of the package from disk, as
  with an unsaved `.go` file.
- In the editor, gopls has all the virtual `.go` files open, and treats open
  files differently. goty-lsp removes the hints and the orphaned file warnings
  from the `.goty` files that the editor does not have open, but some differences
  with a project of `.go` files remain: analyzers run on all the packages with
  `.goty` files, not only on those with an open file; a nested module in the
  folder with `.goty` files has its own gopls view (its packages are diagnosed
  and appear in `gopls.packages`), and so does a `.goty` file for another GOOS or
  GOARCH; the `.goty` files of directories that `directoryFilters` excludes are
  diagnosed; and a loose `.goty` file (`//go:build ignore`) appears in the
  workspace symbol search.
- goty-lsp reads `expandWorkspaceToModule` and `env` from the initialization
  options; if they change in the configuration later, it does not follow them.
- When debugging from VS Code, the debugged program inherits Delve's PATH: if it
  runs `go`, it runs goty (which does the same as go with `.go` files).
- When it starts, gopls loads the workspace once more than without goty-lsp (see
  "Editor: goty-lsp"), and at that point an open `.go` file can show for a moment
  errors about what `.goty` files declare (`undefined: …`), until gopls has them.
- `runtime.Caller` and stack traces say `NAME.goty`; a program that checks that
  its own file is called `.go` behaves differently (those are the entries of
  `known_differences.txt`).
