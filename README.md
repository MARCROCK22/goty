# goty

goty es un reemplazo directo del comando `go` que además entiende archivos
`.goty`. Fase 0: goty todavía no tiene sintaxis propia, así que un `.goty` es
Go puro. El objetivo de esta fase es demostrar que **todo código Go funciona
igual con goty** antes de añadir nada encima.

```sh
go install ./cmd/goty

goty run main.goty
goty build ./...
goty test -cover ./...
goty fmt ./...       # formatea los .go y los .goty
goty mod tidy        # ve los imports de los .goty
goty env GOPATH      # los comandos que no cargan paquetes pasan directo a go
```

El plan de la fase 1 (sintaxis propia, extensión de VS Code) está en
[`docs/PLAN.md`](docs/PLAN.md), y la especificación del lenguaje en
[`docs/spec.md`](docs/spec.md).

## Cómo funciona

Para los comandos que cargan paquetes (`build`, `install`, `list`, `run`,
`test`, `vet`, `get`, `mod tidy`, `mod vendor`, `mod why`, `work sync` y
`work vendor`), goty traduce cada `NOMBRE.goty` del módulo (o del workspace) y
de la línea de comandos, y se lo pasa a `go` con `-overlay`: `go` ve un
`NOMBRE.go` virtual al lado de cada `.goty`. Así `goty mod tidy` conserva los
requisitos que solo usan los `.goty`. `fix`, `generate` y `clean` también
aceptan `-overlay`, pero actuarían sobre los archivos virtuales: pasan a `go`
sin tocar, como el resto. No se escribe nada en tu proyecto. La traducción
empieza con una directiva `//line` para que los errores, los panics y los logs
de los tests apunten al `.goty`. Si el `.goty` trae sus propias directivas
`//line` o `/*line*/` con ruta relativa, se reescriben como absolutas respecto
a la carpeta del `.goty`, que es como go las resuelve en un `.go`.

Si le pasas tu propio `-overlay`, goty lo combina con el suyo, y los `.goty`
que vengan en él cuentan como si estuvieran en disco, igual que go trata
cualquier archivo de un overlay: un `.goty` que solo existe en el overlay se
traduce, uno que el overlay borra no, y un `.go` que el overlay borra deja
sitio a la traducción del `.goty` del mismo nombre. Así funcionan también los
archivos sin guardar que mandan los editores. Un `.goty` del overlay se
traduce con el nombre de su archivo de respaldo, como go compila un `.go` del
overlay: los errores nombran ese archivo, sus directivas `//line` relativas se
resuelven respecto a su carpeta, y `go vet`, que vuelve a leer del disco los
archivos de los paquetes con cgo, lo encuentra
(`e2e/testdata/overlay_goty_cgo_vet.txtar`).

### Cobertura

`goty test -cover` (y `-coverprofile`, `-coverpkg`, `goty build -cover`...) mide
los `.goty`, y el perfil los nombra. go instrumenta los paquetes con su
herramienta `cover`, que lee los archivos del disco e ignora `-overlay`; goty
le pasa `-toolexec` a `go` para ejecutarse en su lugar, e instrumenta él los
paquetes con `.goty` con un fork de `cover` (`internal/cover`) que pone las
posiciones del `.goty`. Los paquetes sin `.goty` los instrumenta la herramienta
de go. `goty tool cover -func` y `-html` encuentran también los paquetes hechos
solo de `.goty`.

## goty fmt

`goty fmt [paquetes o archivos]` formatea los `.go` y los `.goty` como `go fmt`
los `.go`: los reescribe y dice cuáles cambió. Con Go puro el resultado es, byte
a byte, el de gofmt. Además de las opciones de `go fmt` acepta las de gofmt
(`-l`, `-w`, `-d`, `-e`, `-s`, `-r`), archivos de cualquier carpeta y `-` para
la entrada estándar; `goty help fmt` las explica. En un proyecto sin `.goty`, y
sin esas opciones, ejecuta `go fmt` tal cual.

## Editor: goty-lsp

```sh
go install ./cmd/goty-lsp
```

`goty-lsp` es un servidor de lenguaje (LSP) para `.go` y `.goty` que envuelve
gopls: un solo gopls sirve todo el proyecto. goty-lsp abre en gopls cada
`NOMBRE.goty` del workspace como un `NOMBRE.go` virtual con su traducción, lo
mantiene al día mientras lo editas o cambia en disco, y cambia los nombres en
los mensajes: el editor solo ve `.goty`, gopls solo ve `.go`. Los `.go` de
verdad pasan sin tocar. Así funcionan en los `.goty` los diagnósticos, hover,
ir a definición, referencias, rename, completado y el resto de gopls. El
formato de los `.goty` lo da goty-lsp, el mismo de `goty fmt`.

goty-lsp abre los `.goty` de las carpetas del workspace y, como gopls con su
opción `expandWorkspaceToModule` (activa por defecto), los de los módulos
principales de cada carpeta, aunque queden fuera de ella: el módulo que la
contiene o los módulos de su `go.work`. Salta lo que go salta (`testdata`,
`vendor`, carpetas que empiezan por `.` o `_`). Los `.goty` de fuera los abre
solo mientras el editor los tenga abiertos. gopls carga el workspace al
arrancar, antes de tener los archivos virtuales, así que goty-lsp le hace
cargarlo otra vez con ellos: abre en gopls un archivo virtual
`.goty-lsp/vendor/modules.txt` (gopls recarga todo cuando cambia un
`vendor/modules.txt`), que no se escribe en disco y que goty-lsp cierra cuando
ya no quedan `.goty`. Como gopls tiene abiertos todos los `.go` virtuales,
goty-lsp quita de los `.goty` que el editor no tiene abiertos lo que gopls solo
muestra en archivos abiertos: las pistas (hints) y los avisos de archivo fuera
de todo paquete.

goty-lsp usa gopls v0.25.0, la versión con la que se prueba. Lo busca en
`GOTY_GOPLS` y en la carpeta de caché del usuario
(`~/.cache/goty/gopls/v0.25.0/gopls` en Linux); si no está, lo instala ahí con
`go install`. Los argumentos de `goty-lsp` pasan a gopls, y
`GOTY_LSP_TRACE=ARCHIVO` guarda todos los mensajes en los dos sentidos. Si
`NOMBRE.goty` y `NOMBRE.go` existen a la vez, goty-lsp marca el error en el
`.goty` y deja el `.go` a gopls.

Cualquier editor con cliente LSP puede usar `goty-lsp` como servidor de los
`.go` y los `.goty`.

## Editor: VS Code

La extensión está en `editors/vscode`. No se publica en el Marketplace: el CI
la empaqueta en cada cambio (artefacto `goty-vsix` del trabajo "VS Code
extension"), o se empaqueta a mano:

```sh
go install ./cmd/goty ./cmd/goty-lsp
cd editors/vscode && npm ci && npm run compile && npm run package
code --install-extension goty.vsix
```

- Da el lenguaje `goty` a los `.goty` (con el resaltado de Go; cada sintaxis
  nueva traerá el suyo) y arranca `goty-lsp` para los `.go`, los `.goty`,
  `go.mod` y `go.work`. Los `.goty` se formatean al guardar y se indentan con
  tabuladores, como hace vscode-go con los `.go`. Busca `goty-lsp` y `goty` en el PATH, en `GOBIN`, en
  `GOPATH/bin` y en `~/go/bin`, o donde digan los ajustes `goty.lspPath` y
  `goty.path`. Los ajustes de gopls van, como con vscode-go, en `"gopls"`.
- En un workspace con `.goty`, apaga el servidor de lenguaje de vscode-go
  (`"go.useLanguageServer": false` en los ajustes del workspace, o sea en
  `.vscode/settings.json`) para que un solo gopls atienda todo; vscode-go
  puede preguntar, como mucho una vez al mes, por qué se apagó.
  `"goty.disableGoLanguageServer": false` lo evita, pero entonces hay dos
  gopls y el de vscode-go marca como no definido lo que declaran los `.goty`.
- Depuración, con vscode-go y Delve: una configuración de lanzamiento normal de
  vscode-go (`"type": "go"`) compila con goty. La extensión pone primero en el
  PATH de Delve una carpeta suya con un `go` que es goty (un enlace; una copia
  en Windows), y goty, al buscar el `go` de verdad, se salta a sí mismo. Como
  la traducción de cada `.goty` empieza con una directiva `//line`, el binario
  apunta a los `.goty`: los breakpoints, los pasos y la pila están en ellos.
  Hace falta un `.vscode/launch.json`, porque vscode-go solo arma una
  configuración por su cuenta cuando el archivo activo es un `.go`:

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

| Suite | Qué comprueba | Cómo correrla |
|---|---|---|
| `internal/syntax` | El parser y el formateador de goty (fork de `go/parser` y `go/printer`) dan, con código Go, el mismo árbol, los mismos errores y el mismo formato que go en todos los `.go` de `$GOROOT`; fuzzing diferencial contra go | `go test ./internal/syntax` |
| `internal/srcmap` | El mapa de posiciones entre un `.goty` y su traducción; fuzzing de sus propiedades | `go test ./internal/srcmap` |
| `internal/transpile` | La traducción es la identidad salvo las directivas `//line` relativas, y su mapa de posiciones es correcto; golden tests en `testdata/golden` (`-update` para regenerar); en los más de 11 000 `.go` de `$GOROOT` solo cambian esas directivas | `go test ./internal/transpile` |
| `internal/gofmt`, `internal/diff` | `goty fmt` da con todos los `.go` de `$GOROOT` la misma salida que gofmt (formato, `-s`, diffs, lista, errores), y con una muestra de ellos las demás opciones; los tests del propio gofmt | `go test ./internal/gofmt ./internal/diff` |
| `internal/cover` | El fork de `cover` instrumenta los paquetes de la stdlib y de `cmd` igual, byte a byte, que la herramienta de go, en los tres modos | `go test ./internal/cover` |
| `internal/driver` | Lectura de argumentos igual que `go` (`-C`, `-overlay`, `-toolexec`, `-args`, archivos de `go run`), `GOFLAGS`, búsqueda de `.goty`, conflictos, filtro de stderr, qué archivos formatea `goty fmt` | `go test ./internal/driver` |
| `e2e` | El binario completo sobre proyectos pequeños: un escenario por archivo `testdata/*.txtar`; y los mismos comandos de cobertura y de `fmt` con go en un módulo de `.go` y con goty en el mismo módulo con `.goty`, que deben dar lo mismo | `go test ./e2e` |
| `internal/lsp` | goty-lsp: el proxy contra un gopls falso (archivos virtuales, renombrado de URIs, progreso, diagnósticos, carpetas), contra gopls de verdad (`TestGopls*`: diagnósticos, recarga del workspace) y la lectura de mensajes JSON-RPC, con fuzzing (`FuzzParseMessage`). `TestLatency` mide cuánto añade goty-lsp a gopls en un proyecto de Go puro | `go test ./internal/lsp` (los `TestGopls*` se saltan sin gopls v0.25.0; `GOTY_REQUIRE_GOPLS=1` lo instala) y `GOTY_LATENCY=1 go test -run TestLatency -v ./internal/lsp` |
| `internal/parity` | Paridad con gopls: corre los tests de marcadores y de integración de gopls v0.25.0 contra gopls y contra goty-lsp, con cada `.go` del proyecto de prueba convertido en `.goty`, y compara test por test; las diferencias conocidas, con su razón, en `internal/parity/known.txt` | `go run ./internal/parity` (unos 40 minutos en 4 núcleos; el CI lo reparte en 6 trabajos) |
| `editors/vscode` | La extensión en un VS Code de verdad: lenguaje de los `.goty`, errores de un `.goty` cerrado, hover y definición de un `.go` a un `.goty`, comandos de gopls, formato, servidor de vscode-go apagado, y un breakpoint y un paso en un `.goty` con Delve | `cd editors/vscode && npm ci && npm run compile && GOTY_VSCODE_GO=1 xvfb-run -a npm test` (descarga VS Code y vscode-go en `.vscode-test`; necesita `dlv`) |
| `conformance` | goty contra go con código real: el corpus de tests del compilador (`$GOROOT/test`) y los tests de los paquetes de la stdlib con sus `.go` convertidos en `.goty`, de dos formas: copiados fuera de GOROOT (`TestStdPackagesAsGoty`) y en su sitio, con un `-overlay` que borra cada `NOMBRE.go` y añade `NOMBRE.goty` sin escribir en GOROOT (`TestStdPackagesInGOROOT`) | `go test ./conformance` (muestra) o `GOTY_CONFORMANCE=full go test -timeout 120m ./conformance` |

`go test ./...` corre todo con la muestra de conformidad (alrededor de un
minuto en 4 núcleos; la primera vez algo más, mientras se llena la caché de
las suites). Con `-short` se saltan las suites lentas. Los fuzzers
(`FuzzParserMatchesGoParser`, `FuzzApply`, `FuzzTranslate`) corren 5 minutos
cada uno en el CI; en local, `go test -run '^$' -fuzz NOMBRE PAQUETE`.

`e2e` y `conformance` no usan tu caché de go sino una propia, en
`goty-tests/` dentro de la carpeta de caché del usuario (`~/.cache/goty-tests`
en Linux): `go run` guarda en la caché cada ejecutable que enlaza, y una
corrida completa dejaría ahí varios GB. Los paquetes compilados se conservan
entre corridas y los ejecutables se borran durante y al final de cada una; si
la caché pasa de 1 GB al terminar una corrida, se vacía entera. Una
corrida usa en cambio una caché temporal, más lenta, que se borra al terminar,
si otra corrida de la misma suite está usando la compartida, y siempre en
sistemas sin `flock` como Windows. La carpeta se puede borrar cuando quieras.

Las diferencias conocidas con go se listan en
`conformance/testdata/known_differences.txt`; la suite falla si una entrada
deja de ser cierta, para que la lista no quede obsoleta. Algunos tests de la
stdlib dependen de los tiempos de la máquina (`TestDeltaProfile` de
`net/http/pprof` se salta solo si una ráfaga de 20 ms no deja rastro en el
perfil de mutex); por eso, si go y goty difieren en `TestStdPackagesInGOROOT`,
se corren los dos otra vez, goty primero, y la diferencia solo cuenta si se
repite. goty solo cambia lo que go compila, así que una diferencia causada por
goty se repite siempre.

## Limitaciones conocidas

- `goty fmt` y la instrumentación de `-cover` son las de go1.27.4: en un
  proyecto que use otra versión de go (la directiva `toolchain`), los `.goty` se
  formatean e instrumentan con ellas, y los `.go` de paquetes sin `.goty`, con
  las de la otra versión.
- Con `-toolexec`, go ejecuta sus herramientas con tu comando, pero la
  instrumentación de los paquetes con `.goty`, que hace goty mismo, no pasa por
  él.
- En el editor, los `.goty` se formatean siempre como gofmt: el ajuste
  `gofumpt` de gopls solo vale para los `.go`.
- `goty run` muestra, en errores de compilación con posición secundaria, la
  posición en la traducción temporal entre corchetes. Los demás comandos la
  quitan; `run` no puede filtrar stderr sin quitarle la terminal al programa
  (`e2e/testdata/known_limitation_run_secondary_position.txtar`).
- Solo se traducen los `.goty` de los módulos principales (el módulo actual o
  los de su `go.work`), no los de las dependencias: ni en la caché de módulos
  (`-overlay` no puede reemplazar archivos bajo `GOMODCACHE`) ni en una
  carpeta local de un `replace`. Las librerías deben publicar `.go`; para
  trabajar con varios módulos propios, usa un `go.work`. Lo mismo vale en el
  editor.
- `go generate` no se ejecuta sobre directivas dentro de `.goty`.
- `go list` muestra el nombre virtual `NOMBRE.go`.
- En tiempo de ejecución (`runtime.Caller`, panics, logs de los tests), las
  posiciones de un `.goty` que viene de un `-overlay` nombran su archivo de
  respaldo; go, en un `.go` de un overlay, nombra la ruta virtual del `.go`.
  En los errores de compilación los dos nombran el archivo de respaldo
  (`e2e/testdata/overlay_goty_compile_error.txtar`).
- En el editor, gopls no analiza cgo en archivos que no están en disco, y los
  `.go` virtuales nunca lo están: en un `.goty` con `import "C"` faltan los
  avisos del analizador `cgocall` (gopls hace lo mismo con un `.go` sin
  guardar).
- En el editor, el completado de rutas de import (`import "modulo/..."`) no
  ofrece los paquetes hechos solo de `.goty`: gopls busca en disco carpetas
  con archivos `.go`.
- En el editor, los comandos de gopls que exigen tener todo guardado (vendor,
  correr tests y benchmarks desde gopls, `go generate`, govulncheck y el
  arreglo que cambia la directiva `go`) fallan con "All files must be saved
  first" si el workspace tiene `.goty`: los `.go` virtuales no están en disco.
  La lista de archivos sin guardar incluye el `.goty-lsp/vendor/modules.txt`
  virtual. `go mod tidy` desde el editor sí funciona.
- En el editor, gopls le pasa su overlay a `go list` y `go mod`, pero no a
  `go get`: "Upgrade transitive dependencies" (`go get -u ./...`) no ve los
  paquetes hechos solo de `.goty`. En la terminal, `goty get -u ./...` sí.
- En el editor, organizar los imports no ve lo que importan los otros `.goty`
  del paquete: gopls lee del disco los demás archivos del paquete, como con un
  `.go` sin guardar.
- En el editor, gopls tiene abiertos todos los `.go` virtuales, y trata
  distinto a los archivos abiertos. goty-lsp quita las pistas y los avisos de
  archivo huérfano de los `.goty` que el editor no tiene abiertos, pero quedan
  diferencias con un proyecto de `.go`: los analizadores corren en todos los
  paquetes con `.goty`, no solo en los que tienen un archivo abierto; un
  módulo anidado en la carpeta con `.goty` tiene su propia vista de gopls
  (sus paquetes se diagnostican y aparecen en `gopls.packages`), y también un
  `.goty` de otro GOOS o GOARCH; los `.goty` de carpetas que excluye
  `directoryFilters` se diagnostican; y un `.goty` suelto
  (`//go:build ignore`) aparece en la búsqueda de símbolos del workspace.
- goty-lsp lee `expandWorkspaceToModule` y `env` de las opciones de
  inicialización; si cambian después en la configuración, no los sigue.
- Al depurar desde VS Code, el programa depurado hereda el PATH de Delve: si
  ejecuta `go`, ejecuta goty (que hace lo mismo que go con los `.go`).
- Al arrancar, gopls carga el workspace una vez más que sin goty-lsp (ver
  "Editor: goty-lsp"), y en ese momento un `.go` abierto puede mostrar un
  instante errores de lo que declaran los `.goty` (`undefined: …`), hasta que
  gopls los tiene.
- `runtime.Caller` y las trazas dicen `NOMBRE.goty`; un programa que compruebe
  que su propio archivo se llama `.go` se comporta distinto (son las entradas
  de `known_differences.txt`).
