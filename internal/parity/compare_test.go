package main

import (
	"reflect"
	"strings"
	"testing"
)

const m = goplsModule + "/internal/test/marker"

func TestParseResults(t *testing.T) {
	out := `{"Action":"start","Package":"` + m + `"}
{"Action":"run","Package":"` + m + `","Test":"Test"}
{"Action":"run","Package":"` + m + `","Test":"Test/a/b.txt"}
{"Action":"pass","Package":"` + m + `","Test":"Test/a/b.txt"}
{"Action":"run","Package":"` + m + `","Test":"Test/c.txt"}
{"Action":"skip","Package":"` + m + `","Test":"Test/d.txt"}
{"Action":"fail","Package":"` + m + `","Test":"Test"}
not JSON
`
	got, err := parseResults(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	want := results{
		{m, "Test"}:         "fail",
		{m, "Test/a/b.txt"}: "pass",
		{m, "Test/c.txt"}:   "fail", // never ended
		{m, "Test/d.txt"}:   "skip",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseResults: got %v, want %v", got, want)
	}

	_, err = parseResults(strings.NewReader(`{"Action":"output","Package":"p","Output":"FAIL\tp [build failed]\n"}`))
	if err == nil {
		t.Error("parseResults of a package that does not build: no error")
	}
}

func TestCompare(t *testing.T) {
	gopls := results{
		{m, "Test"}:            "fail",
		{m, "Test/same.txt"}:   "pass",
		{m, "Test/diff.txt"}:   "pass",
		{m, "Test/known.txt"}:  "pass",
		{m, "Test/k/1.txt"}:    "pass",
		{m, "Test/k/2.txt"}:    "pass",
		{m, "Test/broken.txt"}: "fail",
		{m, "Test/flaky.txt"}:  "pass",
	}
	goty := results{
		{m, "Test"}:            "fail",
		{m, "Test/same.txt"}:   "pass",
		{m, "Test/diff.txt"}:   "fail",
		{m, "Test/known.txt"}:  "fail",
		{m, "Test/k/1.txt"}:    "fail",
		{m, "Test/broken.txt"}: "fail",
		{m, "Test/flaky.txt"}:  "fail",
		// Test/k/2.txt did not run.
	}
	known, err := parseKnown("known.txt", `
# comment
internal/test/marker Test/known.txt # reason one
internal/test/marker Test/k/... # reason two
internal/test/marker Test/gone.txt # stale
`)
	if err != nil {
		t.Fatal(err)
	}
	c := compare(gopls, goty, known)
	if c.compared != 6 || c.same != 1 || c.notPassing != 1 {
		t.Errorf("compared %d, same %d, not passing %d; want 6, 1, 1", c.compared, c.same, c.notPassing)
	}
	want := []testID{{m, "Test/diff.txt"}, {m, "Test/flaky.txt"}}
	if !reflect.DeepEqual(c.unexpected, want) {
		t.Errorf("unexpected: %v, want %v", c.unexpected, want)
	}
	if len(c.known[known[0]]) != 1 || len(c.known[known[1]]) != 2 || known[2].used {
		t.Errorf("known: %v", c.known)
	}
	c.retry(results{{m, "Test/flaky.txt"}: "pass", {m, "Test/diff.txt"}: "fail"})
	if len(c.unexpected) != 1 || len(c.flaky) != 1 {
		t.Errorf("after retry: unexpected %v, flaky %v", c.unexpected, c.flaky)
	}
	report := c.report()
	for _, s := range []string{"| **Unexpected differences** | **1** |", "`internal/test/marker Test/diff.txt`", "reason two", "known.txt:5"} {
		if !strings.Contains(report, s) {
			t.Errorf("report lacks %q:\n%s", s, report)
		}
	}

	if _, err := parseKnown("known.txt", "pkg Test\n"); err == nil {
		t.Error("parseKnown of an entry without a reason: no error")
	}
}

func TestRerunPattern(t *testing.T) {
	const p = "example.com/p"
	for _, tc := range []struct {
		ids  []testID
		want string
	}{
		{[]testID{{p, "TestA/default"}, {p, "TestB/default"}}, `^(TestA|TestB)$/^(default)$`},
		{[]testID{{m, "Test/a/b.txt"}, {m, "Test/c(1).txt"}}, `^(Test)$/^(a|c\(1\)\.txt)$`},
		{[]testID{{p, "TestA/default"}, {p, "TestC"}}, `^(TestA|TestC)$`},
	} {
		if got := rerunPattern(tc.ids); got != tc.want {
			t.Errorf("rerunPattern(%v) = %s, want %s", tc.ids, got, tc.want)
		}
	}
}
