package lsp

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

// BenchmarkProxy measures what goty-lsp adds to a request in pure Go, without
// the processes around it: an editor sends a references request, and a fake
// gopls answers with 40 locations in .go files, straight or through the
// proxy, with or without .goty files in the workspace.
func BenchmarkProxy(b *testing.B) {
	var locs []string
	for i := range 40 {
		locs = append(locs, fmt.Sprintf(`{"uri":"file:///home/u/src/m/p%d/f%d.go","range":{"start":{"line":%d,"character":4},"end":{"line":%d,"character":9}}}`, i%7, i, i, i))
	}
	result := "[" + strings.Join(locs, ",") + "]"
	request := `{"jsonrpc":"2.0","id":%d,"method":"textDocument/references","params":{"textDocument":{"uri":"file:///home/u/src/m/p1/f1.go"},"position":{"line":9,"character":15},"context":{"includeDeclaration":true}}}`

	for _, mode := range []string{"direct", "proxy", "proxy with goty"} {
		through := mode != "direct"
		b.Run(mode, func(b *testing.B) {
			edIn, srvOut := io.Pipe()
			srvIn, edOut := io.Pipe()
			srvR, srvW := io.Reader(srvIn), io.Writer(srvOut)
			if through {
				pxIn, pxOut := srvIn, srvOut // the editor's side of the proxy
				gpIn, pxToGp := io.Pipe()
				pxFromGp, gpOut := io.Pipe()
				p := newProxy(newStream(pxIn, pxOut), newStream(pxFromGp, pxToGp), io.Discard)
				if mode == "proxy with goty" {
					p.doc("/home/u/src/m/z.goty") // names get renamed
				}
				go p.fromClient()
				go p.fromServer()
				srvR, srvW = gpIn, gpOut
				defer func() {
					for _, c := range []io.Closer{gpIn, pxToGp, pxFromGp, gpOut} {
						c.Close()
					}
				}()
			}
			defer func() {
				for _, c := range []io.Closer{edIn, srvOut, srvIn, edOut} {
					c.Close()
				}
			}()
			go func() { // gopls
				s := newStream(srvR, srvW)
				for {
					body, err := s.read()
					if err != nil {
						return
					}
					m, _ := parseMessage(body)
					if m.Method != "" && m.ID != nil {
						s.write([]byte(`{"jsonrpc":"2.0","result":` + result + `,"id":` + string(m.ID) + `}`))
					}
				}
			}()
			editor := newStream(edIn, edOut)
			b.ResetTimer()
			for i := range b.N {
				if err := editor.write(fmt.Appendf(nil, request, i)); err != nil {
					b.Fatal(err)
				}
				if _, err := editor.read(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkParseMessage reads the envelope of a response with 40 locations.
func BenchmarkParseMessage(b *testing.B) {
	var locs []string
	for i := range 40 {
		locs = append(locs, fmt.Sprintf(`{"uri":"file:///home/u/src/m/p%d/f%d.go","range":{"start":{"line":%d,"character":4},"end":{"line":%d,"character":9}}}`, i%7, i, i, i))
	}
	body := []byte(`{"jsonrpc":"2.0","result":[` + strings.Join(locs, ",") + `],"id":7}`)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if _, err := parseMessage(body); err != nil {
			b.Fatal(err)
		}
	}
}
