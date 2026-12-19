// Library is a program in Go that uses a library written in goty. As the .go files of
// the library are there, go can run it: go run ./mixed/library
package main

import (
	"fmt"

	"github.com/MARCROCK22/goty/examples/mixed/library/geometry"
)

func main() {
	shapes := []geometry.Shape{
		geometry.ShapeCircle{R: 1},
		geometry.ShapeRect{W: 2, H: 3},
	}
	largest, err := geometry.Largest(shapes...)
	if err != nil {
		fmt.Println(err)
		return
	}
	if r, ok := largest.(geometry.ShapeRect); ok {
		fmt.Printf("a rectangle of %v x %v: %.2f\n", r.W, r.H, r.Area())
	}
	all := func(geometry.Shape) bool { return true }
	fmt.Printf("total: %.2f\n", geometry.Total(shapes, all))
}

// Output:
// a rectangle of 2 x 3: 6.00
// total: 9.14
