# goty

goty es un reemplazo directo del comando `go` que además entiende archivos
`.goty`. Fase 0: goty todavía no tiene sintaxis propia, así que un `.goty` es
Go puro. El objetivo de esta fase es demostrar que **todo código Go funciona
igual con goty** antes de añadir nada encima.

```sh
go install ./cmd/goty

goty run main.goty
goty build ./...
goty test ./...
goty mod tidy        # los comandos que no compilan pasan directo a go
```

El plan de la fase 1 (sintaxis propia, extensión de VS Code) está en
[`docs/PLAN.md`](docs/PLAN.md), y la especificación del lenguaje en
[`docs/spec.md`](docs/spec.md).

## Cómo funciona

Para `build`, `install`, `list`, `run`, `test` y `vet`, goty traduce cada
`NOMBRE.goty` del módulo (o del workspace) y de la línea de comandos, y se lo
pasa a `go` con `-overlay`: `go` ve un `NOMBRE.go` virtual al lado de cada
`.goty`. No se escribe nada en tu proyecto. La traducción empieza con una
directiva `//line` para que los errores, los panics y los logs de los tests
apunten al `.goty`. Si el `.goty` trae sus propias directivas `//line` o
`/*line*/` con ruta relativa, se reescriben como absolutas respecto a la
carpeta del `.goty`, que es como go las resuelve en un `.go`.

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

## Tests

| Suite | Qué comprueba | Cómo correrla |
|---|---|---|
| `internal/syntax` | El parser y el formateador de goty (fork de `go/parser` y `go/printer`) dan, con código Go, el mismo árbol, los mismos errores y el mismo formato que go en todos los `.go` de `$GOROOT`; fuzzing diferencial contra go | `go test ./internal/syntax` |
| `internal/srcmap` | El mapa de posiciones entre un `.goty` y su traducción; fuzzing de sus propiedades | `go test ./internal/srcmap` |
| `internal/transpile` | La traducción es la identidad salvo las directivas `//line` relativas, y su mapa de posiciones es correcto; golden tests en `testdata/golden` (`-update` para regenerar); en los más de 11 000 `.go` de `$GOROOT` solo cambian esas directivas | `go test ./internal/transpile` |
| `internal/driver` | Lectura de argumentos igual que `go` (`-C`, `-overlay`, `-args`, archivos de `go run`), búsqueda de `.goty`, conflictos, filtro de stderr | `go test ./internal/driver` |
| `e2e` | El binario completo sobre proyectos pequeños; un escenario por archivo `testdata/*.txtar` | `go test ./e2e` |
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

- `goty test -cover` falla en paquetes con `.goty`: la herramienta `cover` de
  go lee los archivos del disco e ignora `-overlay`
  (`e2e/testdata/known_limitation_cover.txtar`).
- `goty run` muestra, en errores de compilación con posición secundaria, la
  posición en la traducción temporal entre corchetes. Los demás comandos la
  quitan; `run` no puede filtrar stderr sin quitarle la terminal al programa
  (`e2e/testdata/known_limitation_run_secondary_position.txtar`).
- Los `.goty` de dependencias en la caché de módulos no se traducen: `-overlay`
  no puede reemplazar archivos bajo `GOMODCACHE`. Las librerías deben publicar
  `.go`.
- `go generate` no se ejecuta sobre directivas dentro de `.goty`.
- `go list` muestra el nombre virtual `NOMBRE.go`.
- En tiempo de ejecución (`runtime.Caller`, panics, logs de los tests), las
  posiciones de un `.goty` que viene de un `-overlay` nombran su archivo de
  respaldo; go, en un `.go` de un overlay, nombra la ruta virtual del `.go`.
  En los errores de compilación los dos nombran el archivo de respaldo
  (`e2e/testdata/overlay_goty_compile_error.txtar`).
- `runtime.Caller` y las trazas dicen `NOMBRE.goty`; un programa que compruebe
  que su propio archivo se llama `.go` se comporta distinto (son las entradas
  de `known_differences.txt`).
