package types_test

import (
	"strings"
	"testing"
)

const queryDecls = `; type DB struct{}; func (DB) Query(query string, args ...any) error { return nil }; func (*DB) Exec(ctx int, sql string, args ...interface{}) (int, error) { return 0, nil }; ` +
	`type text string; func own(a, query string, args ...any) int { return 0 }; func notLast(query string, n int, args ...any) {}; func notAny(query string, args ...int) {}; func one(query string) {}; ` +
	`func typed(query text, args ...any) {}; func other(q string, args ...any) {}; type runner interface { Run(query string, args ...any); Bare(string, ...any) }; ` +
	`const columns, quote = "id, name", "'"; enum Kind { Big, Small }; var db DB; var id int; var name string; var ids []int; var r runner; var c bool`

// TestQueries tests what can be in a query of SQL.
func TestQueries(t *testing.T) {
	for _, code := range []string{
		`db.Query($"select {columns} from t where id = {id:?} and name = {name:?} order by {name:s} limit {id:d}")`,
		`db.Exec(1, $"insert into t values ({id:$}, {name:$}, {nil:$}, {ids:$}, {1:$}, {"a":$})")`,
		`db.Exec(sql: $"delete from t where id = {id:$}", ctx: id)`,
		`own("a", ($"{id:?}")); (*DB).Exec(&db, 1, $"{id:?}"); DB.Query(db, $"{id:?}")`,
		`r.Run($"{id:?}"); f := db.Query; f($"{id:s}")`,
		`func(sql string, args ...any) {}($"{id:?}")`,
		`defer db.Query($"{id:?}"); go db.Exec(1, $"{id:$}")`,
		`db.Query($"{columns} {1 + 2} {Kind.Big} {"a"} {len(columns)} {id:v} {name:q}", id)`,
		`db.Query($"where a = $1 and b = ? order by {name:s}", id, name)`,
		// These are not queries.
		`notAny($"{id}", 1); one($"{id}"); other($"{id}", 1); r.Bare($"{id}"); println($"{id}")`,
		`notLast($"{id}", 1)`,
		`db.Query("a" + $"{id}"); s := $"{id}"; db.Query(s)`,
		// What is in quotes.
		`db.Query($"like '%' || {name:?} || '%' and a = 'it''s' and b = {id:?} -- {name:s} is '\n and c = {id:?}")`,
		`db.Query($"/* it's */ {id:?} \"a'b\" {id:?} 'a\"b' {id:?}")`,
		`db.Query($"'?' /* ? */ {id:?} -- ?")`,
		`db.Exec(1, $"'$1' a$1 {id:$} \"$1\" $a$ $1 ' $a$ {id:$} $$ $1 $a$ $$ {id:$} b -> '$.a' ?")`,
		`db.Query($"'a\\' {id:?}"); db.Query($"'a\\' {id:?} ', {id:?}")`, // in MySQL, the first ones are in quotes
		"db.Query($`\n\tselect {columns}\n\tfrom t -- it's all\n\twhere id = {id:?}`)",
		`db.Query($"{{ {id:?} }}")`,
		`db.Query($"{quote} it is {quote} {id:?} {name:s}'{name:s}'")`,
		// What is so in some databases, and not in the others.
		"db.Query($`select name # it's an error here\n from t where id = {id:?}`)",
		"db.Query($`select name # really?\n from t where id = {id:?}`)",
		`db.Query($"note = \"5\\\" pipe\" and id = {id:?}")`,
		`db.Query($"select [it's] from t where id = {id:?}"); db.Query($"a[{id:?}] = 1")`,
		`db.Query($"select 5--{id:?}"); db.Query($"/*!40000 {id:?} */")`,
		`db.Query($"select 1 /* a /* b */ it's */ where id = {id:$}"); db.Query($"select 1 /* a /* b */ it's */ where id = {id:?}")`,
		`db.Query($"-- it's\r{id:$}"); db.Query($"e'it\\'s' || {id:$} || E'\\\\' || {id:$} || name'\\' || {id:$}")`,
		`db.Query($"{id:$}{name:$} $$ {name:s} $$ {id:$}::int, -{id:$}a")`,
	} {
		if _, errs := checkGotySrc(t, "package p\nfunc _() { "+code+" }"+queryDecls+"\n"); errs != nil {
			t.Errorf("%s:\n\t%v", code, errs)
		}
	}
}

func TestQueryErrors(t *testing.T) {
	const (
		noQuery = "is only for a query of SQL: a string that is the whole argument of a parameter called query or sql, before a last one ...any"
		text    = "as such, and not as an argument"
	)
	for _, test := range []struct{ code, want string }{
		{`db.Query($"id = {id} {name + "a"} {id:s}")`, `1:18: a value in a query needs a format: {id:?}, or {id:$} for Postgres, makes it an argument, and {id:s} writes it in the text; ` +
			`1:23: a value in a query needs a format: {name + "a":?}, or {name + "a":$} for Postgres, makes it an argument, and {name + "a":s} writes it in the text`},
		{`db.Exec(sql: ($"{len(name) + len(columns) * 2}"), ctx: 1)`, `1:18: a value in a query needs a format: {x:?}, or {x:$} for Postgres, makes it an argument, and {x:s} writes it in the text`},
		{`println($"{id:?} {id:$}")`, `1:15: the format ? ` + noQuery + `; 1:22: the format $ ` + noQuery},
		{`one($"{id:?}")`, `1:11: the format ? ` + noQuery},
		{`r.Bare($"{id:?}")`, `1:14: the format ? ` + noQuery},
		{`db.Query("a" + $"{id:?}")`, `1:22: the format ? ` + noQuery},
		{`db.Query($"{x:?} {db.Query:$} {println():?}")`, `1:13: undefined: x; 1:32: println() (no value) used as value; 1:28: the arguments of a query have the same format: {db.Query:?}, as the ones before`},
		{`db.Query($"{id:$}, {id:?}", 1)`, `1:24: the arguments of a query have the same format: {id:$}, as the ones before`},
		{`db.Query($"{id:?}, ?", 1)`, `1:16: a query with {id:?} cannot have other arguments after it: write them in the query too`},
		{`var list []any; db.Query($"{id:?}", list...)`, `1:32: a query with {id:?} cannot have other arguments after it: write them in the query too`},
		{`db.Query($"like '%{name:?}%'")`, `1:20: name is in a text of the query, where the database takes ? ` + text + `: write it outside, as in '%' || {name:?} || '%'`},
		{`db.Query($"a = '{name:?}'")`, `1:18: name is in a text of the query, where the database takes ? ` + text + `: write it without the quotes`},
		{`db.Query($"\"{name:$}\"")`, `1:15: name is in a name in quotes of the query, where the database takes $1 ` + text},
		{`db.Query($"-- {name:?}\n/* ' */ {id:?}")`, `1:16: name is in a comment of the query, where the database takes ? ` + text},
		{`db.Query($"$a$ $$ {name:$} $a$")`, `1:20: name is in a text of the query, where the database takes $1 ` + text + `: write it outside, as in '%' || {name:$} || '%'`},
		{`db.Query($"it''s {quote} {name:?} {quote}")`, `1:27: name is in a text of the query, where the database takes ? ` + text + `: write it outside, as in '%' || {name:?} || '%'`},
		{`db.Query($"/* a /* b */ {id:$} */")`, `1:26: id is in a comment of the query, where the database takes $1 ` + text},
		{`db.Query($"{id:$} $$ {id:$}{name:$} $$")`, `1:23: id is in a text of the query, where the database takes $2 ` + text + `: write it outside, as in '%' || {id:$} || '%'`},
		{`db.Query($"like '{name:?}")`, `1:19: name is in a text of the query, where the database takes ? ` + text + `: write it outside, as in '%' || {name:?} || '%'`},
		{`db.Query($"limit {id:$} offset {id:$}0")`, `1:33: the 0 after {id:$} would be a part of its $2: write a space between them`},
		{`db.Query($"{id:?}, {id:?}{1 + 1}")`, `1:21: the 2 after {id:?} would be a part of its ?: write a space between them`},
		{`db.Query($"[it's] = {id:?} and b[{id:?}]")`, `1:35: id is in a name in quotes of the query, where the database takes ? ` + text}, // or in a text
		{`db.Query($"x{id:$}")`, `1:14: the $1 of {id:$} would be a part of the word before it: write a space between them`},
		{`db.Query($"{id:?} and a = ?")`, `1:10: the text of the query has a ? too: write the value that it stands for there, as in {id:?}`},
		{`db.Query($"{id:$} and a = $12")`, `1:10: the text of the query has a $12 too: write the value that it stands for there, as in {id:$}`},
	} {
		_, errs := checkGotySrc(t, "package p\nfunc _() {\n//line f:1:1\n"+test.code+" }"+queryDecls+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}
