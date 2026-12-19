package gotyfile

import (
	"errors"
	"slices"
	"testing"
)

func TestNames(t *testing.T) {
	for _, test := range []struct {
		name, goName string
		is, isTest   bool
	}{
		{"a.gty", "a.go", true, false},
		{"a.goty", "a.go", true, false},
		{"/w/a.b/a_windows_test.goty", "/w/a.b/a_windows_test.go", true, true},
		{"a_test.gty", "a_test.go", true, true},
		{"a_test.go", "", false, false},
		{"a.go", "", false, false},
		{"agoty", "", false, false},
		{"a.gty.goty", "a.gty.go", true, false},
		{"a.goty.txt", "", false, false},
	} {
		if got := Is(test.name); got != test.is {
			t.Errorf("Is(%q) = %v", test.name, got)
		}
		if got := IsTest(test.name); got != test.isTest {
			t.Errorf("IsTest(%q) = %v", test.name, got)
		}
		if !test.is {
			continue
		}
		if got := GoName(test.name); got != test.goName {
			t.Errorf("GoName(%q) = %q", test.name, got)
		}
		if got := Names(test.goName); !slices.Contains(got, test.name) {
			t.Errorf("Names(%q) = %q", test.goName, got)
		}
	}
}

func TestRead(t *testing.T) {
	no := errors.New("no file")
	files := map[string]string{"a.goty": "a", "b.gty": "b"}
	read := func(name string) ([]byte, error) {
		if text, ok := files[name]; ok {
			return []byte(text), nil
		}
		return nil, no
	}
	for goName, want := range map[string]string{"a.go": "a.goty", "b.go": "b.gty", "c.go": ""} {
		name, text, err := Read(goName, read)
		if name != want || string(text) != files[want] || (err == nil) != (want != "") {
			t.Errorf("Read(%q) = %q, %q, %v", goName, name, text, err)
		}
	}
}
