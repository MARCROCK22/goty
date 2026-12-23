package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// TestEnumAttributes tests what the attributes of an enum give it.
func TestEnumAttributes(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{"@[flag] enum E { A, B, C }", `
			type E int
			func (E).String() string
			func (E).Has(flags E) bool
			const EA E = 1
			const EB E = 2
			const EC E = 4`},
		{"@[json, flag] enum E uint8 { No = 0, A, B, AB = E.A | E.B, C, D = 1 << 6, F }", `
			type E uint8
			func (E).String() string
			func (E).Has(flags E) bool
			func (E).MarshalText() ([]byte, error)
			func (*E).UnmarshalText(text []byte) error
			const EA E = 1
			const EAB E = 3
			const EB E = 2
			const EC E = 4
			const ED E = 64
			const EF E = 128
			const ENo E = 0`},
		{"@[flag] enum E { B = 1 << iota, A = 1 << iota, C }", `
			type E int
			func (E).String() string
			func (E).Has(flags E) bool
			const EA E = 2
			const EB E = 1
			const EC E = 4`},
		{"@[json] enum E { A @[json: \"a\"], B }; func (e E) String() string { return \"\" }", `
			type E int
			func (E).String() string
			func (E).MarshalText() ([]byte, error)
			func (*E).UnmarshalText(text []byte) error
			const EA E = 0
			const EB E = 1`},
		{"@[sql] enum E { A @[sql: \"a\"], B }", `
			type E int
			func (E).String() string
			func (E).Value() (database/sql/driver.Value, error)
			func (*E).Scan(src any) error
			const EA E = 0
			const EB E = 1`},
		{"@[flag] enum E uint64 { A = 1 << 62, B }; func (e E) String() string { return \"\" }; func (E) And() {}", `
			type E uint64
			func (E).String() string
			func (E).And()
			func (E).Has(flags E) bool
			const EA E = 4611686018427387904
			const EB E = 9223372036854775808`},
		// The last variant is the first that the package uses.
		{"var x = [...]int{E.D: 1}; @[flag] enum E { A, B = 8, C, D }", `
			type E int
			func (E).String() string
			func (E).Has(flags E) bool
			const EA E = 1
			const EB E = 8
			const EC E = 16
			const ED E = 32`},
	} {
		info, errs := checkGotySrc(t, "package p\n"+test.code+"\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		want := strings.ReplaceAll(strings.TrimSpace(test.want), "\t\t\t", "")
		if got := declared(info.pkg); got != want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", test.code, got, want)
		}
	}
}

func TestEnumAttributeErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`@[required] enum E { A }`, `1:3: unknown attribute required: an enum can have flag, json, sql, implements`},
		{`@[jsn] enum E { A @[json: "a"] }`, `1:3: unknown attribute jsn: an enum can have flag, json, sql, implements`},
		{`@[flag, flag] enum E { A }`, `1:9: the attribute flag is there twice`},
		{`enum E { A @[flag] }`, `1:14: unknown attribute flag: a variant can have json, sql`},
		{`type T struct { a int @[json] }`, `1:25: unknown attribute json: a field can have required`},
		{`@[flag: 1, json: "a"] enum E { A }`, `1:9: the attribute flag has no value; 1:18: the attribute json of an enum has no value: its variants can have one`},
		{`@[flag, json] enum E { A(x int) @[json: "a"] }`, `1:3: an enum with data cannot have the attribute flag: in Go, it is an interface; 1:9: an enum with data cannot have the attribute json: in Go, it is an interface; 1:35: a variant of an enum with data cannot have the attribute json: in Go, it is a struct`},
		{`enum E { A @[json: "a"] }`, `1:14: the attribute json of a variant needs another one before the enum: @[json]`},
		{`@[json] enum E { Ab @[json] }`, `1:23: the attribute json of a variant needs its name: @[json: "ab"]`},
		{`@[json] enum E { A @[json: 1], B @[json: x], C @[json: y] }; const x = "x"`, `1:28: the name of a variant in JSON must be a literal of a string, not 1; 1:42: the name of a variant in JSON must be a literal of a string, not x; 1:56: the name of a variant in JSON must be a literal of a string, not y; 1:56: undefined: y`},
		{`@[json] enum E { A @[json: "x"], B, C @[json: "x"], D @[json: "B"] }`, `1:47: variants A and C have the same name in JSON, "x"; 1:63: variants B and D have the same name in JSON, "B"`},
		{`@[json] enum E { A @[json: "B"], B }`, `1:34: variants A and B have the same name in JSON, "B"`},
		{`@[json] enum E { A @[json: "\xff"], B @[json: ""] }`, `1:28: the name of a variant in JSON must be valid UTF-8: "\xff"`},
		{`@[json, flag] enum E { A @[json: "a|b"], B @[json: ""], C = 0 @[json: "c"] }`, `1:34: the name of a flag in JSON cannot have |, which is between the names of several: "a|b"; 1:52: the name of a flag in JSON cannot be empty, unless its value is zero`},
		{`@[json, flag] enum E { No = 0 @[json: ""], A }`, ``},

		// Methods.
		{`@[flag, json] enum E { A }; func (e E) Has(E) bool { return true }; func (*E) UnmarshalText() {}`, `1:40: method E.Has already declared: the attribute flag of the enum gives it one; 1:79: method E.UnmarshalText already declared: the attribute json of the enum gives it one`},
		{`enum E { A }; func (e E) Has(E) bool { return true }; func (E) MarshalText() {}`, ``},
		{`enum E { A }; var x = E.A.Has(E.A)`, `1:27: E.A.Has undefined (type E has no field or method Has)`},
		{`@[flag] enum E { A }; var x int = E.A.Has(flags: 1); var y = E.A.Has("")`, `1:35: cannot use E.A.Has(flags: 1) (value of type bool) as int value in variable declaration; 1:70: cannot use "" (untyped string constant) as E value in argument to E.A.Has`},

		// Names in a database.
		{`@[sql: "a"] enum E { A }`, `1:8: the attribute sql of an enum has no value: its variants can have one`},
		{`@[flag, sql] enum E { A @[sql: "a"], B }`, `1:9: an enum with the attribute flag cannot have the attribute sql: in a database, its values are better as numbers, which need no attribute`},
		{`@[sql] enum E { A(x int) @[sql: "a"], B }`, `1:3: an enum with data cannot have the attribute sql: in Go, it is an interface; 1:28: a variant of an enum with data cannot have the attribute sql: in Go, it is a struct`},
		{`enum E { A @[sql: "a"] }`, `1:14: the attribute sql of a variant needs another one before the enum: @[sql]`},
		{`@[json] enum E { A @[json: "x", sql: "a"] }`, `1:33: the attribute sql of a variant needs another one before the enum: @[sql]`},
		{`@[sql] enum E { A @[json: "a"] }`, `1:21: the attribute json of a variant needs another one before the enum: @[json]`},
		{`@[sq] enum E { A @[sql: "a"] }`, `1:3: unknown attribute sq: an enum can have flag, json, sql, implements`},
		{`@[sql] enum E { Ab @[sql], B @[sql: 1], C @[sql: x], D @[sql: "\xff"], F @[sql: ""] }`, `1:22: the attribute sql of a variant needs its name: @[sql: "ab"]; 1:37: the name of a variant in the database must be a literal of a string, not 1; 1:50: the name of a variant in the database must be a literal of a string, not x; 1:50: undefined: x; 1:63: the name of a variant in the database must be valid UTF-8: "\xff"`},
		{`@[sql] enum E { A @[sql: "x"], B, C @[sql: "x"], D @[sql: "B"] }`, `1:44: variants A and C have the same name in the database, "x"; 1:59: variants B and D have the same name in the database, "B"`},
		{`@[json, sql] enum E { A @[json: "x"], B @[sql: "x"], C @[json: "C", sql: "c"], D @[json: "c", sql: "d"] }`, `1:48: variants A and B have the same name in the database, "x"`},
		{`@[json, sql] enum E { A @[json: "x"], B @[json: "x", sql: "y"] }`, `1:49: variants A and B have the same name in JSON, "x"`},
		{`@[sql] enum E { A }; func (e E) Value() int { return 1 }; func (*E) Scan() {}`, `1:33: method E.Value already declared: the attribute sql of the enum gives it one; 1:69: method E.Scan already declared: the attribute sql of the enum gives it one`},
		{`@[sql] enum E { A }; var _ driver.Valuer = E.A; var _ interface{ Scan(any) error } = new(E); var _ interface{ Scan(any) error } = E.A`, `1:131: cannot use E.A (constant 0 of int type E) as interface{Scan(any) error} value in variable declaration: E does not implement interface{Scan(any) error} (method Scan has pointer receiver)`},
		{`@[implements: any, sql] enum E { A }`, `1:20: undefined: sql: the attribute implements must be the last one, because all that is after it are interfaces`},
		{`enum E { A }; var x, err = E.A.Value()`, `1:32: E.A.Value undefined (type E has no field or method Value)`},

		// Values.
		{`@[flag] enum E int8 { A, B, C, D, F, G, H, I, J }`, `1:44: the flag I does not fit in int8: it is the bit 7`},
		{`@[flag] enum E uint8 { A = 1 << 7, B, C }`, `1:36: the flag B does not fit in uint8: it is the bit 8`},
		{`@[flag] enum E { A, B = -1, C = 3, D = 6 }`, `1:25: the value of B, a flag, cannot be negative; 1:33: the value of C has a bit that no flag is, 2; 1:40: the value of D has a bit that no flag is, 2`},
		{`@[flag] enum E { A, B = 1, C = 0, D = 0 }`, `1:25: variants A and B have the same value, 1; 1:39: variants C and D have the same value, 0`},
		{`@[flag] enum E { A, B = E.A | E.C, C }`, `1:21: initialization cycle for E.B; 1:21: 	E.B refers to E.C; 1:36: 	E.C refers to E.B`},
		{`@[flag] enum E { A = x, B }`, `1:22: undefined: x`},
		{`@[flag] enum E string { A, B }`, `1:16: the type of an enum must be an integer type, not string`},
		{`@[flag] enum E { A, A, B }; var x [E.B]int = 1`, `1:21: variant A of E redeclared; 1:18: 	other declaration of A; 1:46: cannot use 1 (untyped int constant) as [2]int value in variable declaration`},

		// match.
		{`@[flag] enum E { A, B }; func f(e E) int { return match e { E.A => 1, E.B => 2 } }`, `1:51: match is not exhaustive: missing _, since a value of E can have several flags`},
		{`@[flag] enum E { A, B }; func f(e E) int { return match e { E.A => 1, E.B => 2, E.A | E.B => 3, _ => 4 } }`, ``},
		{`@[flag] enum E { A, B }; enum O { S(e E), N }; func f(o O) int { return match o { O.S(E.A) => 1, O.S(E.B) => 2, O.N => 3 } }`, `1:73: match is not exhaustive: missing O.S(_)`},
		{`@[flag] enum E { A, B }; func f(e E, b bool) int { return match (e, b) { (E.A, _) => 1, (E.B, _) => 2 } }`, `1:59: match is not exhaustive: missing (_, _), since a value of E can have several flags`},
		{`@[flag] enum E { A, B }; func f(e E, b bool) int { return match (e, b) { (_, true) => 1 } }`, `1:59: match is not exhaustive: missing (_, false)`},
		{`@[flag] enum E { A, B }; func f(e E) bool { return e is E.A || e.Has(E.A) || e.Has(flags: E.B) }`, ``},
	} {
		header := "package p\n"
		if strings.Contains(test.code, "driver.") {
			header += "import \"database/sql/driver\"\n"
		}
		_, errs := checkGotySrc(t, header+"//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestEnumMethods tests what the translation asks about an enum.
func TestEnumMethods(t *testing.T) {
	info, errs := checkGotySrc(t, `package p
@[flag, json] enum E { No = 0 @[json: "-"], A, B @[json: `+"`b`"+`], AB = 3, C }
func (E) String() string { return "" }

@[json, sql] enum S { A @[json: "a"], B @[json: "b", sql: "bb"], C @[sql: "c"], D }
`)
	if errs != nil {
		t.Fatal(errs)
	}
	enum := types.EnumOf(info.pkg.Scope().Lookup("E").Type())
	var flags, names, gives, zero []string
	for _, v := range enum.Flags() {
		flags = append(flags, v.Name())
	}
	for _, v := range enum.Variants() {
		names = append(names, v.JSON())
		if v.IsZero() {
			zero = append(zero, v.Name())
		}
	}
	for _, name := range []string{"String", "Has", "MarshalText", "UnmarshalText", "Other"} {
		if enum.Gives(name) {
			gives = append(gives, name)
		}
	}
	got := strings.Join(flags, " ") + "; " + strings.Join(names, " ") + "; " + strings.Join(zero, " ") + "; " + strings.Join(gives, " ")
	if want := "A B C; - A b AB C; No; Has MarshalText UnmarshalText"; got != want || !enum.IsFlag() || !enum.IsJSON() {
		t.Errorf("got %s, want %s", got, want)
	}

	enum = types.EnumOf(info.pkg.Scope().Lookup("S").Type())
	names = nil
	for _, v := range enum.Variants() {
		names = append(names, v.JSON()+"="+v.SQL())
	}
	if got, want := strings.Join(names, " "), "a=a b=bb C=c D=D"; got != want || !enum.IsSQL() || !enum.Gives("Value") || !enum.Gives("Scan") {
		t.Errorf("got %s, want %s", got, want)
	}
}
