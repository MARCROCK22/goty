package diff

import "strings"

// An Edit replaces the lines [Start, End) of a text, counted from 0, with
// the lines New.
type Edit struct {
	Start, End int
	New        []string
}

// Edits returns the edits, in order, that turn old into new, found as Diff
// finds its chunks. Lines include their newline.
func Edits(old, new []string) []Edit {
	var edits []Edit
	var done pair // compared up to old[:done.x] and new[:done.y]
	for _, m := range tgs(old, new) {
		if m.x < done.x {
			continue // already reached from an earlier match
		}
		start, end := m, m
		for start.x > done.x && start.y > done.y && old[start.x-1] == new[start.y-1] {
			start.x--
			start.y--
		}
		for end.x < len(old) && end.y < len(new) && old[end.x] == new[end.y] {
			end.x++
			end.y++
		}
		if start != done {
			edits = append(edits, Edit{Start: done.x, End: start.x, New: new[done.y:start.y]})
		}
		done = end
	}
	return edits
}

// Split returns the lines of text, including their newlines. The last one
// has none if text does not end in a newline.
func Split(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
