// Both is a package with files of both kinds: this one, which is Go and can only have the
// syntax of Go, and features.gty. Each one uses what the other one declares. go does not
// know the other file: run it with goty.
package main

import (
	"errors"
	"fmt"
	"strings"
)

// Repeat is for features.gty, where a call can name its arguments.
func Repeat(text string, times int, sep string) string {
	return strings.TrimSuffix(strings.Repeat(text+sep, times), sep)
}

func main() {
	// A function with default values needs all its arguments here.
	fmt.Println(Connect("localhost", 80, false))

	// An enum without data is a type with constants. A switch does not say which ones
	// it lacks.
	level := LevelHigh
	switch level {
	case LevelLow, LevelHigh:
		fmt.Println(level, int(level), level.Next())
	}

	// An enum with data is an interface, and each variant a struct.
	for _, s := range []Shape{ShapeCircle{R: 1}, ShapeRect{W: 2, H: 3}, ShapeEmpty{}} {
		switch s := s.(type) {
		case ShapeRect:
			fmt.Println("a rectangle", s.W, "by", s.H)
		default:
			fmt.Printf("%T with an area of %.2f\n", s, Area(s))
		}
	}
	if some, ok := Find([]string{"pen", "ink"}, func(s string) bool { return s == "ink" }).(OptionSome[int]); ok {
		fmt.Println("found at", some.Value)
	}

	// A field that can be absent has its value in a struct, with whether it is there.
	change := Change{}
	fmt.Println(change, change.Level.Set)
	change.Level = Field[Level]{Set: true, Value: LevelLow}
	fmt.Println(change, change.Level.Value == LevelLow)

	// The errors that ? returns are like any other.
	_, err := Port("x80")
	fmt.Println(err, errors.Unwrap(err) != nil)

	fmt.Println(Line())
}

// Output:
// http://localhost:80
// High 1 Low
// main.ShapeCircle with an area of 3.14
// a rectangle 2 by 3
// main.ShapeEmpty with an area of 0.00
// found at 1
// the same false
// to Low true
// port "x80": strconv.Atoi: parsing "x80": invalid syntax true
// - - -
