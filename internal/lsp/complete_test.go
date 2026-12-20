package lsp

import (
	"encoding/json"
	"strings"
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
		other = `{"additionalTextEdits":[{"newText":"import \"o\"\n"}],"label":"o","preselect":true,"sortText":"00001"}`
		word  = `{"label":"w","sortText":"@3"}`
		ifGo  = `{"kind":14,"label":"if","sortText":"00002"}`
	)
	for _, test := range []struct{ result, items, want string }{
		{`null`, `[]`, `null`},
		{`null`, `[` + last + `]`, `{"isIncomplete":false,"items":[` + last + `]}`},
		{`[` + value + `]`, `[` + last + `]`, `[` + value + `,` + last + `]`},
		{`{"isIncomplete":true,"items":[` + value + `]}`, `[` + last + `]`, `{"isIncomplete":true,"items":[` + value + `,` + last + `]}`},
		{`{"items":[` + value + `]}`, `[` + last + `,` + first + `]`, `{"items":[` + first + `,{"label":"v","sortText":"00000"},` + last + `]}`},
		{`null`, `[` + word + `]`, `{"isIncomplete":false,"items":[{"label":"w","sortText":"!~3"}]}`},
		{`[` + value + `]`, `[` + word + `]`, `[` + value + `,{"label":"w","sortText":"00000~3"}]`},
		{`[` + value + `,` + other + `]`, `[` + word + `]`, `[` + value + `,{"label":"w","sortText":"00000~3"},` + other + `]`},
		{`[` + other + `]`, `[` + word + `]`, `[{"label":"w","sortText":"!~3"},` + strings.Replace(other, `"preselect":true,`, "", 1) + `]`},
		// gopls has the "if" too.
		{`[` + value + `,` + ifGo + `]`, `[{"kind":14,"label":"if","sortText":"@3"}]`, `[` + value + `,` + ifGo + `]`},
		{`[` + ifGo + `]`, `[{"kind":14,"label":"if","sortText":"!3"}]`, `[{"kind":14,"label":"if","sortText":"!3"}]`},
	} {
		items, _ := decoded(test.items).([]any)
		if got, _ := json.Marshal(addCompletions(decoded(test.result), items)); string(got) != test.want {
			t.Errorf("%s with %s:\ngot  %s\nwant %s", test.result, test.items, got, test.want)
		}
	}

	// The edits of an import can be those that goty-lsp writes.
	list := []any{map[string]any{"label": "o", "sortText": "0", "additionalTextEdits": []any{textEdit{NewText: "import \"o\"\n"}}}}
	got, _ := addCompletions(list, []any{map[string]any{"label": "w", "sortText": "@3"}}).([]any)
	if len(got) != 2 || object(got[0])["label"] != "w" {
		t.Errorf("after a completion with an import of goty-lsp: %v", got)
	}
}
