// Package srcmap builds a translation out of edits to a source file and maps
// byte offsets between the source and the translation.
//
// A translation is the source with some spans replaced: text that is copied
// keeps its bytes, so offsets inside it map exactly; text that replaces a
// span (or is inserted between two bytes) maps as a whole to that span.
package srcmap

import (
	"encoding/json"
	"fmt"
	"sort"
)

// An Edit replaces the source bytes [Start, End) with New. Start == End
// inserts New before the byte at Start.
type Edit struct {
	Start, End int
	New        string
}

// A Segment is a stretch of the translation and the stretch of the source it
// comes from. Copied segments hold the same bytes in both, so their lengths
// are equal; other segments hold text that replaced the source span.
type Segment struct {
	Src, Out       int // start offsets in the source and in the translation
	SrcLen, OutLen int
	Copied         bool
}

// A Map maps offsets between a source and its translation. Its segments
// cover both files in order, without gaps.
type Map struct {
	segs   []Segment
	srcLen int
	outLen int
}

// Apply returns src with edits applied, and the map between the two. Edits
// must be sorted by position and must not overlap; several insertions at the
// same offset are applied in order.
func Apply(src []byte, edits []Edit) ([]byte, *Map, error) {
	size := len(src)
	for _, e := range edits {
		size += len(e.New)
	}
	out := make([]byte, 0, size)
	m := &Map{srcLen: len(src)}
	last := 0
	copyTo := func(end int) {
		if end > last {
			m.segs = append(m.segs, Segment{Src: last, Out: len(out), SrcLen: end - last, OutLen: end - last, Copied: true})
			out = append(out, src[last:end]...)
		}
	}
	for i, e := range edits {
		if e.Start < last || e.End < e.Start || e.End > len(src) {
			return nil, nil, fmt.Errorf("srcmap: edit %d [%d,%d) is out of order, overlapping or out of range (source length %d, previous edit ends at %d)",
				i, e.Start, e.End, len(src), last)
		}
		copyTo(e.Start)
		if e.End > e.Start || e.New != "" {
			m.segs = append(m.segs, Segment{Src: e.Start, Out: len(out), SrcLen: e.End - e.Start, OutLen: len(e.New)})
			out = append(out, e.New...)
		}
		last = e.End
	}
	copyTo(len(src))
	m.outLen = len(out)
	return out, m, nil
}

// Identity returns the map of a translation that is a copy of a source of n
// bytes.
func Identity(n int) *Map {
	m := &Map{srcLen: n, outLen: n}
	if n > 0 {
		m.segs = []Segment{{SrcLen: n, OutLen: n, Copied: true}}
	}
	return m
}

// jsonMap is the JSON form of a Map.
type jsonMap struct {
	Segments []Segment
	Src, Out int // the lengths of the source and the translation
}

// MarshalJSON lets one goty process leave a map for another.
func (m *Map) MarshalJSON() ([]byte, error) {
	return json.Marshal(jsonMap{m.segs, m.srcLen, m.outLen})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (m *Map) UnmarshalJSON(data []byte) error {
	var j jsonMap
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	*m = Map{segs: j.Segments, srcLen: j.Src, outLen: j.Out}
	return nil
}

// Segments returns the map's segments in order.
func (m *Map) Segments() []Segment { return m.segs }

// ToOut maps an offset in the source, 0 through the source length, to the
// translation. An offset in copied text, including just after it, maps
// exactly. An offset inside a replaced span maps to the start of its
// replacement, and exact is false.
func (m *Map) ToOut(off int) (out int, exact bool) {
	return convert(m.segs, off, m.srcLen, m.outLen,
		func(s Segment) (int, int) { return s.Src, s.SrcLen },
		func(s Segment) int { return s.Out })
}

// ToSrc maps an offset in the translation, 0 through its length, back to the
// source. An offset in copied text, including just after it, maps exactly. An
// offset inside generated text maps to the start of the source span it
// replaced, and exact is false.
func (m *Map) ToSrc(off int) (src int, exact bool) {
	return convert(m.segs, off, m.outLen, m.srcLen,
		func(s Segment) (int, int) { return s.Out, s.OutLen },
		func(s Segment) int { return s.Src })
}

// convert maps off from one side of the segments to the other. from returns
// a segment's start and length on the side off belongs to; to returns its
// start on the other side.
func convert(segs []Segment, off, fromLen, toLen int, from func(Segment) (int, int), to func(Segment) int) (int, bool) {
	off = min(max(off, 0), fromLen)
	// Segments are contiguous, so their ends grow; skip those that end
	// before off.
	i := sort.Search(len(segs), func(i int) bool {
		start, n := from(segs[i])
		return start+n >= off
	})
	// An offset names the byte that starts there, so copied text holding that
	// byte wins; next comes copied text that ends at off (a position just
	// after an identifier, as in completion), then the generated text off
	// falls in.
	after, fallback := -1, -1
	for ; i < len(segs); i++ {
		s := segs[i]
		start, n := from(s)
		if start > off {
			break
		}
		switch {
		case s.Copied && off < start+n:
			return to(s) + off - start, true
		case s.Copied:
			if after < 0 {
				after = i
			}
		case fallback < 0 && (off < start+n || n == 0):
			fallback = i
		}
	}
	switch {
	case after >= 0:
		start, _ := from(segs[after])
		return to(segs[after]) + off - start, true
	case fallback >= 0:
		return to(segs[fallback]), false
	case len(segs) == 0:
		return 0, true
	default:
		// The end of the file, after generated text.
		return toLen, false
	}
}
