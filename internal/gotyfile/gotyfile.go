// Package gotyfile knows how the files of goty are called: their names end in .gty or
// in .goty, which mean the same. The documentation and the messages say .gty for both.
package gotyfile

import "strings"

// Exts are the extensions of the files of goty. If there are two files that only
// differ in them, which is an error, the first one is the good one for an editor.
var Exts = []string{".gty", ".goty"}

// Cut returns name without its extension, and whether it is the name of a file of goty.
func Cut(name string) (base string, ok bool) {
	for _, ext := range Exts {
		if base, ok := strings.CutSuffix(name, ext); ok {
			return base, true
		}
	}
	return name, false
}

// Is reports whether name is the one of a file of goty.
func Is(name string) bool {
	_, ok := Cut(name)
	return ok
}

// IsTest reports whether name is the one of a test file of goty.
func IsTest(name string) bool {
	base, ok := Cut(name)
	return ok && strings.HasSuffix(base, "_test")
}

// GoName returns the name of the .go file that the go command sees in the place of the
// file of goty called name. Keeping the rest of the name preserves the _test, _GOOS and
// _GOARCH suffixes that the go command reads in it.
func GoName(name string) string {
	base, _ := Cut(name)
	return base + ".go"
}

// Names returns the names of the files of goty that the .go file called goName can be
// the translation of.
func Names(goName string) []string {
	base := strings.TrimSuffix(goName, ".go")
	names := make([]string, len(Exts))
	for i, ext := range Exts {
		names[i] = base + ext
	}
	return names
}

// Read returns the file of goty that the .go file called goName can be the translation
// of, and its name, with the function that reads a file.
func Read(goName string, read func(name string) ([]byte, error)) (name string, text []byte, err error) {
	for _, name := range Names(goName) {
		text, readErr := read(name)
		if readErr == nil {
			return name, text, nil
		}
		if err == nil {
			err = readErr
		}
	}
	return "", nil, err
}
