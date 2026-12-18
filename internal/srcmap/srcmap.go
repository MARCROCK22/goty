// Package srcmap builds a translation out of pieces of a source file and maps
// byte offsets between the source and the translation.
//
// A translation is made of text copied from the source, which keeps its bytes,
// so that offsets inside it map exactly, and of generated text, which maps as a
// whole to the span of the source it stands for. The pieces can be in another
// order than in the source, part of the source can be missing, and part of it
// can be there twice.
package srcmap

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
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
// are equal; other segments hold generated text that stands for the source
// span.
type Segment struct {
	Src, Out       int // start offsets in the source and in the translation
	SrcLen, OutLen int
	Copied         bool
	Again          bool `json:",omitempty"` // a copied segment whose source has another one, the one ToOut takes
}

// A Map maps offsets between a source and its translation. Its segments
// cover the translation in order, without gaps.
type Map struct {
	segs   []Segment
	srcLen int
	outLen int
	bySrc  []int // indexes of the segments, but for Again ones, sorted by Src
}

// A Builder builds a translation piece by piece, and its map.
type Builder struct {
	src  []byte
	out  []byte
	segs []Segment
}

// NewBuilder returns a Builder for a translation of src.
func NewBuilder(src []byte) *Builder {
	return &Builder{src: src, out: make([]byte, 0, len(src)+len(src)/8+64)}
}

// Copy adds the source bytes [start, end). Each byte of the source can be
// copied once.
func (b *Builder) Copy(start, end int) { b.copy(start, end, false) }

// CopyAgain adds the source bytes [start, end), which Copy adds too, before or
// after.
func (b *Builder) CopyAgain(start, end int) { b.copy(start, end, true) }

func (b *Builder) copy(start, end int, again bool) {
	if start >= end {
		return
	}
	if n := len(b.segs); n > 0 {
		last := &b.segs[n-1]
		if last.Copied && last.Again == again && last.Src+last.SrcLen == start {
			last.SrcLen += end - start
			last.OutLen += end - start
			b.out = append(b.out, b.src[start:end]...)
			return
		}
	}
	b.segs = append(b.segs, Segment{Src: start, Out: len(b.out), SrcLen: end - start, OutLen: end - start, Copied: true, Again: again})
	b.out = append(b.out, b.src[start:end]...)
}

// Generate adds text that stands for the source bytes [start, end).
func (b *Builder) Generate(text string, start, end int) {
	if text == "" && start == end {
		return
	}
	b.segs = append(b.segs, Segment{Src: start, Out: len(b.out), SrcLen: end - start, OutLen: len(text)})
	b.out = append(b.out, text...)
}

// Result returns the translation and its map.
func (b *Builder) Result() ([]byte, *Map) {
	return b.out, newMap(b.segs, len(b.src), len(b.out))
}

func newMap(segs []Segment, srcLen, outLen int) *Map {
	m := &Map{segs: segs, srcLen: srcLen, outLen: outLen, bySrc: make([]int, 0, len(segs))}
	for i, s := range segs {
		if !s.Again {
			m.bySrc = append(m.bySrc, i)
		}
	}
	slices.SortStableFunc(m.bySrc, func(i, j int) int { return cmp.Compare(segs[i].Src, segs[j].Src) })
	return m
}

// Apply returns src with edits applied, and the map between the two. Edits
// must be sorted by position and must not overlap; several insertions at the
// same offset are applied in order.
func Apply(src []byte, edits []Edit) ([]byte, *Map, error) {
	b := NewBuilder(src)
	last := 0
	for i, e := range edits {
		if e.Start < last || e.End < e.Start || e.End > len(src) {
			return nil, nil, fmt.Errorf("srcmap: edit %d [%d,%d) is out of order, overlapping or out of range (source length %d, previous edit ends at %d)",
				i, e.Start, e.End, len(src), last)
		}
		b.Copy(last, e.Start)
		b.Generate(e.New, e.Start, e.End)
		last = e.End
	}
	b.Copy(last, len(src))
	out, m := b.Result()
	return out, m, nil
}

// Identity returns the map of a translation that is a copy of a source of n
// bytes.
func Identity(n int) *Map {
	var segs []Segment
	if n > 0 {
		segs = []Segment{{SrcLen: n, OutLen: n, Copied: true}}
	}
	return newMap(segs, n, n)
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
	*m = *newMap(j.Segments, j.Src, j.Out)
	return nil
}

// Segments returns the map's segments, in the order of the translation.
func (m *Map) Segments() []Segment { return m.segs }

// ToSrc maps an offset in the translation, 0 through its length, back to the
// source. An offset in copied text, including just after it, maps exactly. An
// offset inside generated text maps to the start of the source span it stands
// for, and exact is false.
func (m *Map) ToSrc(off int) (src int, exact bool) {
	off = min(max(off, 0), m.outLen)
	// Segments are contiguous, so their ends grow; skip those that end
	// before off.
	i := sort.Search(len(m.segs), func(i int) bool {
		return m.segs[i].Out+m.segs[i].OutLen >= off
	})
	var best candidate
	for ; i < len(m.segs) && m.segs[i].Out <= off; i++ {
		s := m.segs[i]
		if best.add(s, off-s.Out, s.OutLen, s.Src); best.done {
			break
		}
	}
	return best.result(m.srcLen, len(m.segs) == 0)
}

// ToOut maps an offset in the source, 0 through the source length, to the
// translation. An offset in copied text, including just after it, maps
// exactly. An offset in the rest of the source maps to the start of the
// generated text that stands for it, if any, or else of the next copied text,
// and exact is false.
func (m *Map) ToOut(off int) (out int, exact bool) {
	off = min(max(off, 0), m.srcLen)
	// The segments that start after off.
	end := sort.Search(len(m.bySrc), func(i int) bool { return m.segs[m.bySrc[i]].Src > off })
	var best candidate
	for i := end - 1; i >= 0; i-- {
		s := m.segs[m.bySrc[i]]
		if best.add(s, off-s.Src, s.SrcLen, s.Out); best.done {
			break
		}
		// Go on: the span of generated text can hold others.
	}
	if !best.found {
		for _, i := range m.bySrc[end:] {
			if s := m.segs[i]; s.Copied {
				return s.Out, false
			}
		}
	}
	return best.result(m.outLen, len(m.segs) == 0)
}

// SrcRange maps a range of the translation to the source. It is exact if both
// ends are in copied text. Otherwise the range covers the spans of the source
// that the generated text at its ends stands for.
func (m *Map) SrcRange(start, end int) (srcStart, srcEnd int, exact bool) {
	return mapRange(start, end, m.ToSrc, func(off int) int {
		i := sort.Search(len(m.segs), func(i int) bool { return m.segs[i].Out+m.segs[i].OutLen > off })
		if i == len(m.segs) {
			return m.srcLen
		}
		return m.segs[i].Src + m.segs[i].SrcLen
	})
}

// OutRange maps a range of the source to the translation. It is exact if both
// ends are in copied text.
func (m *Map) OutRange(start, end int) (outStart, outEnd int, exact bool) {
	return mapRange(start, end, m.ToOut, func(off int) int { out, _ := m.ToOut(off); return out })
}

// mapRange maps a range with to, which maps an offset. spanEnd returns the end
// of what a byte of generated text, or one that has no copy, stands for.
func mapRange(start, end int, to func(int) (int, bool), spanEnd func(int) int) (a, b int, exact bool) {
	a, exact = to(start)
	if end <= start {
		return a, a, exact
	}
	// The end is after the last byte of the range, whatever comes next.
	b, ok := to(end - 1)
	if ok {
		b++
	} else {
		b = spanEnd(end - 1)
	}
	return a, max(a, b), exact && ok
}

// A candidate is the best way found to map an offset: the copied text that
// holds the byte there; next, copied text that ends there, as in a position
// just after an identifier, for completion; then the generated text it falls
// in.
type candidate struct {
	off   int
	rank  int // 1: generated text; 2: the end of copied text; 3: copied text
	found bool
	done  bool
}

// add considers segment s, which has n bytes on the side of the offset, the
// offset being the byte rel of it, and starts at to on the other side.
func (c *candidate) add(s Segment, rel, n, to int) {
	rank := 0
	switch {
	case s.Copied && rel < n:
		rank, to = 3, to+rel
	case s.Copied && rel == n:
		rank, to = 2, to+rel
	case !s.Copied && (rel < n || n == 0 && rel == 0):
		rank = 1
	}
	if rank > c.rank {
		*c = candidate{off: to, rank: rank, found: true, done: rank == 3}
	}
}

// result returns the offset found. If there is none, it is after the generated
// text at the end of the file, whose length on the other side is end.
func (c *candidate) result(end int, empty bool) (int, bool) {
	switch {
	case c.found:
		return c.off, c.rank > 1
	case empty:
		return 0, true
	default:
		return end, false
	}
}
