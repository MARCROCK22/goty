# Especificación de goty

goty es Go más sintaxis propia. Este documento define esa sintaxis, cómo se
traduce a Go y qué errores da. Crece con cada feature del
[plan](PLAN.md).

## Relación con Go

Todo programa Go válido es un programa goty válido y significa lo mismo. Un
archivo `.goty` que solo contiene Go se compila igual que si se llamara `.go`.
La sintaxis propia de goty solo ocupa construcciones que en Go son errores de
sintaxis, así que nunca cambia el significado de código Go.

## Traducción

Cada `NOMBRE.goty` se traduce a un `NOMBRE.go` virtual en la misma carpeta;
goty se lo pasa a go con `-overlay` y nunca lo escribe en disco (salvo
`goty export`). En un mismo paquete no pueden existir a la vez `NOMBRE.goty`
y `NOMBRE.go`.

La traducción copia byte a byte todo el texto que no es sintaxis de goty y
reemplaza solo las construcciones de goty. Cada reemplazo queda registrado en
un mapa de posiciones (`internal/srcmap`) entre el `.goty` y el `.go`:

- Una posición en texto copiado corresponde exactamente a la misma en el
  otro archivo.
- Una posición dentro de texto generado corresponde al inicio de la
  construcción de goty que lo produjo.

Hay dos traducciones del mismo archivo:

- **Build**, la que compila go. Empieza con `//line RUTA.goty:1:1`, de modo
  que los errores del compilador, los panics, las trazas y los logs de los
  tests nombran el `.goty`. Las directivas `//line` y `/*line*/` relativas del
  archivo se vuelven absolutas respecto a la carpeta del `.goty`, porque go
  compila la traducción desde una carpeta temporal.
- **Editor**, la que goty-lsp le da a gopls. No añade cabecera ni reescribe
  nada más que la sintaxis de goty; gopls informa posiciones en ella y el mapa
  las lleva al `.goty`.

## Sintaxis

Todavía ninguna: llegará en los hitos 5 a 8 del plan.
