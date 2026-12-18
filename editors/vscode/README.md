# Goty para VS Code

Soporte de [goty](https://github.com/MARCROCK22/goty) en VS Code:

- El lenguaje `goty` para los archivos `.goty`.
- `goty-lsp` (gopls envuelto) para los `.go` y los `.goty` del proyecto, con un
  solo gopls: diagnósticos, hover, ir a definición, referencias, rename,
  completado y el resto de gopls también en los `.goty`, que se formatean con
  `goty fmt` (al guardar, como vscode-go hace con los `.go`).
- Depuración de los `.goty` con el depurador de vscode-go (Delve).

Necesita `goty` y `goty-lsp` (`go install ./cmd/goty ./cmd/goty-lsp` en el
repositorio de goty); goty-lsp instala gopls v0.25.0 la primera vez. Para
depurar, la extensión de Go (vscode-go) y `dlv`.

Los detalles, los ajustes y las limitaciones están en la sección "Editor: VS
Code" del README de goty.
