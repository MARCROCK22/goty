package driver

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestQuoted(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string // nil: an error
	}{
		{"", []string{}},
		{"  a \tb\n", []string{"a", "b"}},
		{`"a b" 'c "d"' e`, []string{"a b", `c "d"`, "e"}},
		{`'' ""`, []string{"", ""}},
		{`a'b c'`, []string{"a'b", "c'"}}, // quotes only count at the start
		{`"a"b`, []string{"a", "b"}},
		{`a 'b`, nil},
		{`"a`, nil},
	} {
		got, err := splitQuoted(tt.in)
		if (err != nil) != (tt.want == nil) || !slices.Equal(got, tt.want) {
			t.Errorf("splitQuoted(%q) = %q, %v, want %q", tt.in, got, err, tt.want)
		}
	}

	for _, fields := range [][]string{
		{},
		{"a", "b"},
		{"/with space/goty", "-x", ""},
		{`it's`, `say "hi"`, "tab\tnewline\n"},
	} {
		s, err := joinQuoted(fields)
		if err != nil {
			t.Errorf("joinQuoted(%q): %v", fields, err)
			continue
		}
		if got, err := splitQuoted(s); err != nil || !slices.Equal(got, fields) {
			t.Errorf("joinQuoted(%q) = %s, which splits into %q, %v", fields, s, got, err)
		}
	}
	if s, err := joinQuoted([]string{`'"`}); err == nil {
		t.Errorf("a field with both quotes was quoted as %s", s)
	}
}

func TestReadGOFLAGS(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "env")
	if err := os.WriteFile(file, []byte("GOFLAGS=-old\nGOFLAGSX=-no\nGOFLAGS=-mod=mod -cover\nGOPROXY=off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, goflags, goenv string
		want                 []string
	}{
		{"environment", "-v -tags=a,b", file, []string{"-v", "-tags=a,b"}},
		{"file", "", file, []string{"-mod=mod", "-cover"}},
		{"file off", "", "off", nil},
		{"no file", "", filepath.Join(dir, "missing"), nil},
		{"quotes", "'-ldflags=-s -w' -v", "off", []string{"-ldflags=-s -w", "-v"}},
		{"not accepted by go", "'-v", "off", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GOFLAGS", tt.goflags)
			t.Setenv("GOENV", tt.goenv)
			if got := readGOFLAGS(); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGoflagsValue(t *testing.T) {
	for _, tt := range []struct {
		flags []string
		want  string
	}{
		{nil, ""},
		{[]string{"-mod=mod"}, ""},
		{[]string{"-mod=mod", "-overlay=/tmp/o.json"}, "/tmp/o.json"},
		{[]string{"--overlay=o.json", "-trimpath"}, "o.json"},
		{[]string{"-overlay"}, ""}, // GOFLAGS requires -flag=value
		{[]string{"-overlayx=o.json"}, ""},
		{[]string{"-overlay=first.json", "-overlay=last.json"}, "last.json"},
	} {
		if got := goflagsValue(tt.flags, "overlay"); got != tt.want {
			t.Errorf("goflagsValue(%q) = %q, want %q", tt.flags, got, tt.want)
		}
	}
}

func TestGoflagsCover(t *testing.T) {
	for _, tt := range []struct {
		flag string
		want bool
	}{
		{"-cover", true},
		{"--covermode=atomic", true},
		{"-coverpkg=./...", true},
		{"-coverx", false},
		{"-v", false},
	} {
		if got := goflagsCover([]string{"-trimpath", tt.flag}); got != tt.want {
			t.Errorf("goflagsCover(%q) = %v, want %v", tt.flag, got, tt.want)
		}
	}
}
