package driver

import (
	"bytes"
	"errors"
	"testing"
)

func TestOverlayFilter(t *testing.T) {
	const dir = "/tmp/goty-overlay-42"
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{
			name:   "secondary position",
			writes: []string{"\t./a.goty:5:6[/tmp/goty-overlay-42/0000_a.go:6:6]: other declaration of x\n"},
			want:   "\t./a.goty:5:6: other declaration of x\n",
		},
		{
			name:   "two brackets on one line",
			writes: []string{"x[/tmp/goty-overlay-42/a.go:1:1] y[/tmp/goty-overlay-42/b.go:2:2] z\n"},
			want:   "x y z\n",
		},
		{
			name:   "other brackets are kept",
			writes: []string{"s[1] = [/other/dir/a.go:1:1] [/tmp/goty-overlay-4/a.go:1:1]\n"},
			want:   "s[1] = [/other/dir/a.go:1:1] [/tmp/goty-overlay-4/a.go:1:1]\n",
		},
		{
			name:   "bracket split across writes",
			writes: []string{"./a.goty:5:6[/tmp/goty-ov", "erlay-42/0000_a.go:6:6]: other", " declaration\nnext line\n"},
			want:   "./a.goty:5:6: other declaration\nnext line\n",
		},
		{
			name:   "incomplete last line is flushed",
			writes: []string{"no newline[/tmp/goty-overlay-42/x.go:1:1]"},
			want:   "no newline",
		},
		{
			name:   "unterminated bracket is left alone",
			writes: []string{"odd [/tmp/goty-overlay-42/x.go\nnext]\n"},
			want:   "odd [/tmp/goty-overlay-42/x.go\nnext]\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			f := newOverlayFilter(&out, &overlay{dir: dir}, false)
			for _, w := range tt.writes {
				n, err := f.Write([]byte(w))
				if err != nil || n != len(w) {
					t.Fatalf("Write(%q) = %d, %v; want %d, nil", w, n, err, len(w))
				}
			}
			if err := f.Flush(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("output %q, want %q", out.String(), tt.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestOverlayFilterReportsWriteErrors(t *testing.T) {
	f := newOverlayFilter(failingWriter{}, &overlay{dir: "/tmp/goty-overlay-1"}, false)
	if _, err := f.Write([]byte("line\n")); err == nil {
		t.Fatal("Write: got nil error, want the underlying error")
	}
	if _, err := f.Write([]byte("more\n")); err == nil {
		t.Fatal("second Write: got nil error, want the sticky error")
	}
	if err := f.Flush(); err == nil {
		t.Fatal("Flush: got nil error, want the sticky error")
	}
}
