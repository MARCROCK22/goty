// Inventory is a program in Go that uses a package with files in goty. It has nothing
// of goty itself, but go does not know the other files: run it with goty.
package main

import (
	"fmt"
	"strings"

	"github.com/MARCROCK22/goty/examples/mixed/inventory/stock"
)

func main() {
	s := stock.New(stock.Item{Name: "pen", Units: 12}, stock.Item{Name: "ink", Units: 2}, stock.Item{Name: "paper"})
	fmt.Println(strings.Join(s.Report(), "\n"))
	fmt.Println("to buy:", s.Missing())
}

// Output:
// pen: 12
// ink: only 2
// paper: none!
// to buy: [ink paper]
