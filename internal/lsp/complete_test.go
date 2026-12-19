package lsp

import (
	"encoding/json"
	"testing"
)

func TestAddCompletions(t *testing.T) {
	decoded := func(text string) any {
		var v any
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	const (
		first = `{"label":"a","sortText":"!0"}`
		last  = `{"label":"b","sortText":"~0"}`
		value = `{"label":"v","preselect":true,"sortText":"00000"}`
	)
	for _, test := range []struct{ result, items, want string }{
		{`null`, `[]`, `null`},
		{`null`, `[` + last + `]`, `{"isIncomplete":false,"items":[` + last + `]}`},
		{`[` + value + `]`, `[` + last + `]`, `[` + value + `,` + last + `]`},
		{`{"isIncomplete":true,"items":[` + value + `]}`, `[` + last + `]`, `{"isIncomplete":true,"items":[` + value + `,` + last + `]}`},
		{`{"items":[` + value + `]}`, `[` + last + `,` + first + `]`, `{"items":[` + first + `,{"label":"v","sortText":"00000"},` + last + `]}`},
	} {
		items, _ := decoded(test.items).([]any)
		if got, _ := json.Marshal(addCompletions(decoded(test.result), items)); string(got) != test.want {
			t.Errorf("%s with %s:\ngot  %s\nwant %s", test.result, test.items, got, test.want)
		}
	}
}
