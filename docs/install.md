# Installing goty

goty needs [Go](https://go.dev/dl/), as it runs the `go` command. It is tested with
Go 1.27. If `go version` prints something like `go version go1.27.5 windows/amd64`
in a terminal, you have it.

## 1. `goty` and `goty-lsp`

`goty` is the command, and `goty-lsp` what an editor needs. With go:

```sh
go install github.com/MARCROCK22/goty/cmd/goty@latest github.com/MARCROCK22/goty/cmd/goty-lsp@latest
```

go leaves them in the directory `go/bin` of your home directory. The installer of Go
for Windows puts it in the `PATH`. On Linux and macOS you may have to: add this line
to `~/.profile`, or to `~/.zprofile` on macOS, and open another terminal.

```sh
export PATH="$PATH:$HOME/go/bin"
```

Then `goty version` prints the version of Go that it uses.

### Without `go install`

Each [release](https://github.com/MARCROCK22/goty/releases) has an archive for each
system with both programs:

| System | File |
|---|---|
| Windows | `goty_VERSION_windows_amd64.zip`, or `windows_arm64` with an ARM processor |
| macOS | `goty_VERSION_darwin_arm64.tar.gz`, or `darwin_amd64` with an Intel processor |
| Linux | `goty_VERSION_linux_amd64.tar.gz`, or `linux_arm64` |

Unpack it in a directory of the `PATH`. `go/bin` in your home directory is a good one,
as the VS Code extension looks there too. `SHA256SUMS` has the checksums of the files.

The programs are not signed. If macOS says that it cannot check them, remove the mark
that the browser put on them:

```sh
xattr -d com.apple.quarantine goty goty-lsp
```

## 2. VS Code

The extension is not in the Marketplace:

1. Download `goty_VERSION.vsix` from the
   [last release](https://github.com/MARCROCK22/goty/releases/latest).
2. In VS Code, in the menu `...` of the Extensions view, choose "Install from
   VSIX...". Or in a terminal: `code --install-extension goty_VERSION.vsix`.
3. To debug, install also the [Go extension](https://marketplace.visualstudio.com/items?itemName=golang.go)
   and Delve: `go install github.com/go-delve/delve/cmd/dlv@latest`.

The first time that you open a `.gty` file, goty-lsp installs the version of gopls that
it needs, which can take a minute or two.

Any other editor that has an LSP client can run `goty-lsp` for the `.go` and `.gty`
files.

## 3. The first program

```sh
mkdir hello
cd hello
goty mod init example.com/hello
```

Write this in a file `main.gty`:

```go
package main

import (
	"fmt"
	"os"
)

func main() {
	name := if len(os.Args) > 1 { os.Args[1] } else { "world" }
	fmt.Println("Hello,", name)
}
```

```sh
goty run .
goty run . you
goty build .
```

In a Go project that you have already, there is nothing to do: write `.gty` files (they
can end in `.goty` too) next to the `.go` ones and use `goty` where you used `go`. The
syntax is in the [README](../README.md), with
[examples of each feature](../examples/README.md), and, with all its details, in
[the specification](spec.md).

## A new version

Run the `go install` of the first step again, or unpack the new archive in the same
place, and install the new `.vsix`. Then run "Goty: Restart Language Server" in VS
Code, or close it and open it.

## If something does not work

- **`goty` is not found**: the directory where it is is not in the `PATH` of that
  terminal. `go env GOPATH` prints the directory that has `bin` in it.
- **"goty-lsp not found" in VS Code**: the same. The setting `goty.lspPath` can have
  its path. If it was there on Windows, see the next one.
- **"goty-lsp.exe does not start" or "spawn UNKNOWN" on Windows**: the antivirus may
  have put it in quarantine: look at "Protection history" in Windows Security. The
  programs are not signed, and Windows Defender sometimes takes one written in Go that
  it has not seen before for a trojan, with a name that ends in `!ml`: a guess of its
  model, not a virus that it knows. The programs of each release are scanned with
  Defender. Update its definitions (`Update-MpSignature` in PowerShell, as
  administrator) and install goty-lsp again. If it does the same, you can exclude that
  file only, in "Exclusions" of Windows Security, and tell
  [Microsoft](https://www.microsoft.com/wdsi/filesubmission) that it is wrong. With
  another name, please open an issue.
- **The editor says nothing about a `.gty` file**: look at the "Goty" output (View >
  Output).

To report a problem, open an [issue](https://github.com/MARCROCK22/goty/issues) with the
code and the version of goty: `go version -m` with the path of `goty` after it prints it
in the line `mod`.
