package driver

import (
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const ov = "-overlay=OV"
	tests := []struct {
		name        string
		cmdline     string // the goty command line after "goty"
		want        string // the go command line, as returned by command("OV")
		files       []string
		chdir       string
		userOverlay string
		toolexec    string
		cover       bool
	}{
		{
			name:    "build without goty files",
			cmdline: "build ./...",
			want:    "build " + ov + " ./...",
		},
		{
			name:    "run one goty file",
			cmdline: "run main.gty",
			want:    "run " + ov + " main.go",
			files:   []string{"main.gty"},
		},
		{
			name:    "run mixed go and goty files",
			cmdline: "run main.gty util.go extra.gty",
			want:    "run " + ov + " main.go util.go extra.go",
			files:   []string{"main.gty", "extra.gty"},
		},
		{
			name:    "run program arguments are not files",
			cmdline: "run main.gty input input.gty",
			want:    "run " + ov + " main.go input input.gty",
			files:   []string{"main.gty"},
		},
		{
			name:    "run package then program arguments",
			cmdline: "run . data.gty",
			want:    "run " + ov + " . data.gty",
		},
		{
			name:    "run value flags",
			cmdline: "run -tags foo -exec wrapper -race main.gty",
			want:    "run " + ov + " -tags foo -exec wrapper -race main.go",
			files:   []string{"main.gty"},
		},
		{
			name:    "run flag values ending in .gty are not files",
			cmdline: "run -o out.gty -ldflags=-s main.gty",
			want:    "run " + ov + " -o out.gty -ldflags=-s main.go",
			files:   []string{"main.gty"},
		},
		{
			name:    "chdir flag stays first",
			cmdline: "run -C sub main.gty",
			want:    "run -C sub " + ov + " main.go",
			files:   []string{"main.gty"},
			chdir:   "sub",
		},
		{
			name:    "chdir flag with equals",
			cmdline: "build -C=sub -o bin .",
			want:    "build -C=sub " + ov + " -o bin .",
			chdir:   "sub",
		},
		{
			name:        "user overlay removed",
			cmdline:     "build -overlay my.json ./...",
			want:        "build " + ov + " ./...",
			userOverlay: "my.json",
		},
		{
			name:        "user overlay with equals and double dash",
			cmdline:     "build --overlay=my.json ./...",
			want:        "build " + ov + " ./...",
			userOverlay: "my.json",
		},
		{
			name:    "overlay without value is left for go to reject",
			cmdline: "build -overlay",
			want:    "build " + ov + " -overlay",
		},
		{
			name:    "double dash ends flags",
			cmdline: "build -- -odd.gty",
			want:    "build " + ov + " -- -odd.go",
			files:   []string{"-odd.gty"},
		},
		{
			name:    "build stops reading flags at first positional",
			cmdline: "build a.gty -v b.gty",
			want:    "build " + ov + " a.go -v b.go",
			files:   []string{"a.gty", "b.gty"},
		},
		{
			name:    "test flags after packages",
			cmdline: "test a_test.gty -count 1 a.gty",
			want:    "test " + ov + " a_test.go -count 1 a.go",
			files:   []string{"a_test.gty", "a.gty"},
		},
		{
			name:    "test args after -args are untouched",
			cmdline: "test ./... -run X -args in.gty -v",
			want:    "test " + ov + " ./... -run X -args in.gty -v",
		},
		{
			name:    "test.-prefixed value flag",
			cmdline: "test -test.run case.gty x_test.gty",
			want:    "test " + ov + " -test.run case.gty x_test.go",
			files:   []string{"x_test.gty"},
		},
		{
			name:    "vet value flag -c",
			cmdline: "vet -c 2 a.gty",
			want:    "vet " + ov + " -c 2 a.go",
			files:   []string{"a.gty"},
		},
		{
			name:    "test bool flag -c does not take a value",
			cmdline: "test -c a_test.gty",
			want:    "test " + ov + " -c a_test.go",
			files:   []string{"a_test.gty"},
		},
		{
			name:    "list format flag",
			cmdline: "list -f {{.Dir}}.gty a.gty",
			want:    "list " + ov + " -f {{.Dir}}.gty a.go",
			files:   []string{"a.gty"},
		},
		{
			name:    "test file name suffixes are kept",
			cmdline: "test x_linux_test.gty",
			want:    "test " + ov + " x_linux_test.go",
			files:   []string{"x_linux_test.gty"},
		},
		{
			name:    "mod tidy value flags",
			cmdline: "mod tidy -go 1.21 -compat 1.20 -e",
			want:    "mod tidy " + ov + " -go 1.21 -compat 1.20 -e",
		},
		{
			name:    "mod vendor with -C and a user overlay",
			cmdline: "mod vendor -C sub -overlay u.json -o out",
			want:    "mod vendor -C sub " + ov + " -o out",
			chdir:   "sub", userOverlay: "u.json",
		},
		{
			name:    "work vendor output directory",
			cmdline: "work vendor -o out",
			want:    "work vendor " + ov + " -o out",
		},
		{
			name:     "user toolexec is taken out",
			cmdline:  "build -toolexec wrapper -v .",
			want:     "build " + ov + " -toolexec=wrapper -v .",
			toolexec: "wrapper",
		},
		{
			name:     "empty toolexec with equals",
			cmdline:  "test -toolexec= .",
			want:     "test " + ov + " -toolexec= .",
			toolexec: "",
		},
		{
			name:    "toolexec without value is left for go to reject",
			cmdline: "build -toolexec",
			want:    "build " + ov + " -toolexec",
		},
		{
			name:    "coverage",
			cmdline: "test -cover ./...",
			want:    "test " + ov + " -cover ./...",
			cover:   true,
		},
		{
			name:    "coverage flag with a value after the packages",
			cmdline: "test a_test.gty -coverprofile c.gty",
			want:    "test " + ov + " a_test.go -coverprofile c.gty",
			files:   []string{"a_test.gty"},
			cover:   true,
		},
		{
			name:    "coverage with the test. prefix",
			cmdline: "test -test.coverprofile=c.out .",
			want:    "test " + ov + " -test.coverprofile=c.out .",
			cover:   true,
		},
		{
			name:    "coverage flags of the program or the test",
			cmdline: "test . -args -cover",
			want:    "test " + ov + " . -args -cover",
		},
		{
			name:    "vet has no coverage flags",
			cmdline: "vet -cover .",
			want:    "vet " + ov + " -cover .",
		},
		{
			name:    "get packages",
			cmdline: "get -u example.com/m@latest",
			want:    "get " + ov + " -u example.com/m@latest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sub, rest := overlayCommand(strings.Fields(tt.cmdline))
			inv := parse(sub, rest)
			if got := strings.Join(inv.command("OV"), " "); got != tt.want {
				t.Errorf("command:\n got: %s\nwant: %s", got, tt.want)
			}
			if got := inv.fileArgs(); !slices.Equal(got, tt.files) {
				t.Errorf("fileArgs = %q, want %q", got, tt.files)
			}
			if inv.chdir != tt.chdir {
				t.Errorf("chdir = %q, want %q", inv.chdir, tt.chdir)
			}
			if inv.userOverlay != tt.userOverlay {
				t.Errorf("userOverlay = %q, want %q", inv.userOverlay, tt.userOverlay)
			}
			toolexec := ""
			if inv.toolexec != nil {
				toolexec = *inv.toolexec
			}
			if toolexec != tt.toolexec {
				t.Errorf("toolexec = %q, want %q", toolexec, tt.toolexec)
			}
			if inv.cover != tt.cover {
				t.Errorf("cover = %v, want %v", inv.cover, tt.cover)
			}
		})
	}
}

func TestOverlayCommand(t *testing.T) {
	for _, tt := range []struct {
		cmdline, sub string
	}{
		{"build ./...", "build"},
		{"get example.com/m", "get"},
		{"mod tidy", "mod tidy"},
		{"mod why -m example.com/m", "mod why"},
		{"work sync", "work sync"},
		{"mod edit -require example.com/m@v1.0.0", ""},
		{"mod", ""},
		{"work use ./m", ""},
		{"fmt ./...", ""},
		{"generate ./...", ""},
		{"env GOPATH", ""},
		{"", ""},
	} {
		sub, rest := overlayCommand(strings.Fields(tt.cmdline))
		if sub != tt.sub {
			t.Errorf("overlayCommand(%q) = %q, want %q", tt.cmdline, sub, tt.sub)
		}
		if want := strings.Fields(strings.TrimPrefix(tt.cmdline, tt.sub)); sub != "" && !slices.Equal(rest, want) {
			t.Errorf("overlayCommand(%q) rest = %q, want %q", tt.cmdline, rest, want)
		}
	}
}

func TestParseDoesNotModifyInput(t *testing.T) {
	args := []string{"-C", "sub", "-overlay", "x.json", "main.gty"}
	orig := slices.Clone(args)
	inv := parse("run", args)
	inv.command("OV")
	if !slices.Equal(args, orig) {
		t.Errorf("parse modified its input: %q, want %q", args, orig)
	}
}

func TestSplitFlag(t *testing.T) {
	tests := []struct {
		in       string
		name     string
		value    string
		hasValue bool
		ok       bool
	}{
		{in: "-v", name: "v", ok: true},
		{in: "--v", name: "v", ok: true},
		{in: "-o=x", name: "o", value: "x", hasValue: true, ok: true},
		{in: "-gcflags=-N -l", name: "gcflags", value: "-N -l", hasValue: true, ok: true},
		{in: "-overlay=", name: "overlay", value: "", hasValue: true, ok: true},
		{in: "-", ok: false},
		{in: "--", ok: false},
		{in: "main.gty", ok: false},
		{in: "", ok: false},
	}
	for _, tt := range tests {
		name, value, hasValue, ok := splitFlag(tt.in)
		if name != tt.name || value != tt.value || hasValue != tt.hasValue || ok != tt.ok {
			t.Errorf("splitFlag(%q) = %q, %q, %v, %v; want %q, %q, %v, %v",
				tt.in, name, value, hasValue, ok, tt.name, tt.value, tt.hasValue, tt.ok)
		}
	}
}

func TestGoName(t *testing.T) {
	tests := map[string]string{
		"main.gty":           "main.go",
		"dir/x_test.gty":     "dir/x_test.go",
		"/abs/x_windows.gty": "/abs/x_windows.go",
		"weird.gty.gty":      "weird.gty.go",
		"name.with.dots.gty": "name.with.dots.go",
	}
	for in, want := range tests {
		if got := goName(in); got != want {
			t.Errorf("goName(%q) = %q, want %q", in, got, want)
		}
	}
}
