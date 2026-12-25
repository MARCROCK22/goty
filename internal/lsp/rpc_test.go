package lsp

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestParseMessage(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want message
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"m","params":{"a":[1,"}"]}}`, message{ID: raw(`1`), Method: "m", Params: raw(`{"a":[1,"}"]}`)}},
		{` { "method" : "m" , "params" : [ ] } `, message{Method: "m", Params: raw(`[ ]`)}},
		{`{"id":"goty-lsp/1","result":null}`, message{ID: raw(`"goty-lsp/1"`), Result: raw(`null`)}},
		{`{"id":null,"error":{"code":-32700,"message":"a \"b\" \\"}}`, message{ID: raw(`null`), Error: raw(`{"code":-32700,"message":"a \"b\" \\"}`)}},
		{`{"\u006dethod":"x\u00f1","method":null}`, message{}},
		{`{"\u006dethod":"x\u00f1"}`, message{Method: "xñ"}},
		{`{"id":1,"id":2,"Method":"m"}`, message{ID: raw(`2`)}},
		{`{"method":0,"method":"m"}`, message{Method: "m"}},
		{`{"method":"m","method":null}`, message{}},
		{`{}`, message{}},
	} {
		got, err := parseMessage([]byte(tc.in))
		if err != nil {
			t.Errorf("parseMessage(%s): %v", tc.in, err)
			continue
		}
		if !sameMessage(got, tc.want) {
			t.Errorf("parseMessage(%s) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{
		``, `[]`, `"x"`, `{`, `{"id"}`, `{"id":}`, `{"id":1,}`, `{"id":1 "x":2}`,
		`{"id":"1}`, `{"id":[1}`, `{"id":1}x`, `{1:2}`, `{"method":1}`, `{"method":"m","method":1}`,
	} {
		if m, err := parseMessage([]byte(in)); err == nil {
			t.Errorf("parseMessage(%s) = %+v, want an error", in, m)
		}
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func sameMessage(a, b message) bool {
	return bytes.Equal(a.ID, b.ID) && a.Method == b.Method && bytes.Equal(a.Params, b.Params) &&
		bytes.Equal(a.Result, b.Result) && bytes.Equal(a.Error, b.Error)
}

// FuzzParseMessage checks parseMessage against encoding/json on valid JSON
// objects.
func FuzzParseMessage(f *testing.F) {
	for _, s := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"textDocument/hover","params":{"position":{"line":1}}}`,
		`{"id":"a","result":[{"uri":"file:///a.go","x":"\"}]"}]}`,
		`{"id":null,"error":{"code":1}}`,
		`{"method":"m","method":"n","params":true}`,
		`{"me\u0074hod":"\ud83d\ude00"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var fields map[string]json.RawMessage
		if !json.Valid(data) || json.Unmarshal(data, &fields) != nil || fields == nil {
			return // not a JSON object: parseMessage may take it or not
		}
		var want message
		want.ID, want.Params, want.Result, want.Error = fields["id"], fields["params"], fields["result"], fields["error"]
		methodErr := error(nil)
		if v, ok := fields["method"]; ok && string(v) != "null" {
			methodErr = json.Unmarshal(v, &want.Method)
		}
		got, err := parseMessage(data)
		if methodErr != nil {
			if err == nil {
				t.Fatalf("parseMessage(%s) = %+v, want an error for the method", data, got)
			}
			return
		}
		if err != nil {
			t.Fatalf("parseMessage(%s): %v", data, err)
		}
		if !sameMessage(got, want) {
			t.Fatalf("parseMessage(%s) = %+v, want %+v", data, got, want)
		}
	})
}
