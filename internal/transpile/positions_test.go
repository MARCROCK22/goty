package transpile_test

import (
	"fmt"
	"go/token"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/testutil"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestPositions checks that the code of a .gty file has in its Build
// translation the positions that go gives to the same code in a .go file. The
// exceptions are the few tokens after something that takes less space than what
// it stands for, up to the first one that can end a line.
func TestPositions(t *testing.T) {
	inputs := map[string]string{
		"several lines": `package p

func f(x, y int, c bool) int {
	g := func(...int) int { return 0 }
	y = g(if c {
		x
	} else {
		y
	}, x +
		y) + g(x)
	return g(x, if c { x } else if y > 0 { y } else { 2 }, y) + g(
		x, // a comment
		if x > 0 && (if c { y < 0 } else { x > 1 }) { x } else { y })
}
`,
		"directives": `package p
//line other.y:10
func f(x int, c bool) (int, int) {
	y := if c { x } else { 2 }
//line third.y:100:7
	z := if c { x } else { y }; z++
	return /*line a.y:3:4*/ x + (if c { x } else { y }), /*line /b.y:5*/ (if c { x } else { y }) + x
}
`,
	}
	files, err := filepath.Glob("testdata/lower/*.gty")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		inputs[f] = string(data)
	}
	for seed := range uint64(2) {
		g := &generator{Rand: rand.New(rand.NewPCG(seed, 0))}
		inputs[fmt.Sprint("random ", seed)] = g.program(100)
	}
	for name, src := range inputs {
		t.Run(name, func(t *testing.T) {
			path := testutil.AbsPath("/src/p.gty")
			res, _, err := translate(path, []byte(src), transpile.Build)
			if err != nil {
				t.Fatal(err)
			}
			srcTokens, outTokens := scan(path, []byte(src)), scan(testutil.AbsPath("/tmp/p.go"), res.Go)
			total, wrong := 0, 0
			canBreak := true
			for _, tok := range outTokens {
				off, exact := res.Map.ToSrc(tok.offset)
				want, ok := srcTokens.at(off)
				if exact && ok && want.text == tok.text {
					total++
					if want.pos != tok.pos {
						wrong++
						if canBreak {
							t.Errorf("%s is at %s, want %s", tok.text, tok.pos, want.pos)
						}
					}
				}
				canBreak = tok.canBreak
			}
			t.Logf("%d of %d tokens have another position", wrong, total)
			if t.Failed() {
				t.Logf("%s", res.Go)
			}
		})
	}
}

type scannedToken struct {
	offset   int
	text     string
	pos      string
	canBreak bool // there can be a line break after it
}

type scannedTokens []scannedToken

// scan returns the tokens of a Go file.
func scan(path string, src []byte) scannedTokens {
	fset := token.NewFileSet()
	file := fset.AddFile(path, -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	var list scannedTokens
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return list
		}
		t := scannedToken{offset: file.Offset(pos), text: lit, pos: fset.Position(pos).String(), canBreak: transpile.BreaksLine(tok)}
		if tok.IsOperator() {
			t.text = tok.String()
		}
		if lit != "\n" {
			list = append(list, t)
		}
	}
}

// at returns the token at offset off.
func (ts scannedTokens) at(off int) (scannedToken, bool) {
	i, ok := slices.BinarySearchFunc(ts, off, func(t scannedToken, off int) int { return t.offset - off })
	if !ok {
		return scannedToken{}, false
	}
	return ts[i], true
}
