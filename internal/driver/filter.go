package driver

import (
	"bytes"
	"io"
	"regexp"
)

// overlayFilter removes the physical positions that the compiler appends to
// some error messages for files of the overlay.
//
// A //line directive makes the compiler report positions in the .goty file.
// For the secondary positions of an error (such as "other declaration of x"
// or "previous case"), it also appends the position in the file it actually
// compiled, in brackets:
//
//	./a.goty:5:6[/tmp/goty-overlay-123/0000_a.go:6:6]: other declaration of x
//
// That file is goty's temporary translation, so the bracket is noise that a
// .go file would not produce. overlayFilter deletes brackets that contain the
// overlay directory. It also puts the messages of goty's own errors in their
// place: see transpile.Source.Stub. It passes everything else through
// unchanged.
type overlayFilter struct {
	w       io.Writer
	bracket *regexp.Regexp
	errors  errorFilter
	json    bool   // the output is of a command with -json
	pending []byte // an incomplete last line
	err     error
}

func newOverlayFilter(w io.Writer, ov *overlay, json bool) *overlayFilter {
	return &overlayFilter{
		w:       w,
		bracket: regexp.MustCompile(`\[` + regexp.QuoteMeta(ov.dir) + `[^\]\n]*\]`),
		errors:  errorFilter{ov.errors},
		json:    json,
	}
}

// Write filters complete lines and keeps an incomplete last line until the
// rest of it arrives, so a bracket split across writes is still found.
func (f *overlayFilter) Write(p []byte) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.pending = append(f.pending, p...)
	if i := bytes.LastIndexByte(f.pending, '\n'); i >= 0 {
		f.write(f.pending[:i+1])
		f.pending = append(f.pending[:0], f.pending[i+1:]...)
	}
	return len(p), f.err
}

// Flush writes any incomplete last line.
func (f *overlayFilter) Flush() error {
	if len(f.pending) > 0 && f.err == nil {
		f.write(f.pending)
		f.pending = f.pending[:0]
	}
	return f.err
}

func (f *overlayFilter) write(b []byte) {
	if _, err := f.w.Write(f.errors.replace(f.bracket.ReplaceAll(b, nil), f.json)); err != nil {
		f.err = err
	}
}
