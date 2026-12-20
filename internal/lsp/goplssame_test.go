package lsp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/diff"
)

// deeper matches the label of something inside of what the code names, as in
// p.Next.
var deeper = regexp.MustCompile(`^&?\w+\.`)

// TestGoplsSame checks that the syntax of goty does not change what the editor
// says about the Go code around it. It asks the same about a file with Go alone
// and about the same file with each feature before the cursor, after it, and
// around it, and compares the answers: what there is in a completion, what each
// one does when the user accepts it, hovers and signatures.
func TestGoplsSame(t *testing.T) {
	// The names of the features begin with zz, so that the test knows them.
	features := []struct{ name, decl, stmt string }{
		{"enum", "enum zzShape {\n\tZZCircle(r float64)\n\tZZEmpty\n}\n", "zzv := zzShape.ZZEmpty\n\t_ = zzv"},
		{"plain enum", "enum zzLevel { ZZDebug, ZZInfo }\n", "zzv := zzLevel.ZZInfo\n\t_ = zzv"},
		{"match", "enum zzLevel { ZZDebug, ZZInfo }\n\nfunc zzf(l zzLevel) int { return match l { zzLevel.ZZDebug => 1, zzLevel.ZZInfo => 2 } }\n",
			"zzv := match zzLevel.ZZInfo { zzLevel.ZZDebug => \"a\", _ => \"b\" }\n\t_ = zzv"},
		{"match with blocks", "enum zzShape {\n\tZZCircle(r float64)\n\tZZEmpty\n}\n",
			"var zzx float64 = match zzShape.ZZEmpty {\n\t\tzzShape.ZZCircle(zzr) => zzr,\n\t\tzzShape.ZZEmpty => {\n\t\t\treturn 1\n\t\t},\n\t}\n\t_ = zzx"},
		{"match statement", "enum zzShape {\n\tZZCircle(r float64)\n\tZZEmpty\n}\n",
			"match zzShape.ZZEmpty {\n\t\tzzShape.ZZCircle(zzr) => show(zzr),\n\t\tzzShape.ZZEmpty => {},\n\t}"},
		{"if", "var zzn = if len(\"a\") > 1 { 1 } else { 2 }\n", "zzv := if n > 1 { \"a\" } else { \"b\" }\n\t_ = zzv"},
		{"lambda", "var zzf func(int) int = (zza) => zza + 1\n", "var zzg func(string) bool = (zza) => zza == \"\"\n\t_ = zzg"},
		{"lambda with block", "var zzf func(int) int = (zza) => {\n\treturn zza + 1\n}\n", "var zzg func(string) bool = (zza) => {\n\t\tzzb := zza\n\t\treturn zzb == \"\"\n\t}\n\t_ = zzg"},
		{"try", "func zzopen() (int, error) { return 1, nil }\n\nfunc zzuse() error {\n\tzza := zzopen()?\n\t_ = zza\n\treturn nil\n}\n", "zzv := zzopen()?\n\t_ = zzv"},
		{"try with message", "func zzopen() (int, error) { return 1, nil }\n", "zzv := zzopen()? \"opening\"\n\t_ = zzv"},
		{"nil", "type zzUser struct{ Age *int; Next *zzUser }\n\nvar zzu *zzUser\n", "zzv := zzu?.Next?.Age ?? 3\n\t_ = zzv"},
		{"coalesce", "type zzUser struct{ Age *int }\n", "zzv := zzUser{}.Age ?? 0\n\t_ = zzv"},
		{"coalesce of a call", "func zzopen() (int, error) { return 1, nil }\n", "zzv := zzopen() ?? 0\n\t_ = zzv"},
		{"coalesce without a value", "func zzopen() (int, error) { return 1, nil }\n", "zzv := zzopen() ?? \n\t_ = zzv"},
		{"string", "func zzname(a int) string { return $\"a {a} b\" }\n", "zzv := $\"n {n}\"\n\t_ = zzv"},
		{"string without values", "var zzs = $\"a\"\n", "zzv := $\"n\"\n\t_ = zzv"},
		{"string in a call", "func zzname(a int) { show($\"a {a} b\") }\n", "show($\"xd: {n}\\n\")"},
		{"defaults", "func zzconnect(host string, port int = 80) {}\n", "zzconnect(\"a\")"},
		{"names", "func zzconnect(host string, port int = 80, tls bool = false) {}\n", "zzconnect(tls: n > 1, host: \"a\")"},
		{"names of Go", "", "_, _ = p.Move(dy: n, dx: 1)"},
		{"names of data", "enum zzShape { ZZRect(zzw, zzh float64), ZZEmpty }\n", "zzv := zzShape.ZZRect(zzh: 1, zzw: 2)\n\t_ = zzv"},
		// Unfinished code.
		{"match without a value", "enum zzLevel { ZZDebug, ZZInfo }\n", "zzv := match zzLevel.ZZInfo {\n\t\tzzLevel.ZZDebug => ,\n\t}\n\t_ = zzv"},
		{"match without arms", "enum zzLevel { ZZDebug, ZZInfo }\n", "zzv := match zzLevel.ZZInfo {}\n\t_ = zzv"},
		{"if without else", "", "zzv := if n > 0 { 1 }\n\t_ = zzv"},
		{"if without a value", "", "zzv := if n > 0 { 1 } else {}\n\t_ = zzv"},
		{"string without a value", "", "zzv := $\"a {} b\"\n\t_ = zzv"},
		{"string without its end", "", "zzv := $\"a {n\n\t_ = zzv"},
		{"string with an unfinished value", "", "zzv := $\"a {p.}\"\n\t_ = zzv"},
		{"lambda without body", "func zzf(zzg func(int) int) {}\n", "zzf((zza) => )"},
		{"name without a value", "func zzf(zza, zzb int) {}\n", "zzf(1, zzb: )"},
		{"name that is not there", "func zzf(zza, zzb int) {}\n", "zzf(1, zzc: 2)"},
		{"default without a value", "func zzf(zza int, zzb int = ) {}\n", "zzf(1)"},
		{"enum without variants", "enum zzShape {}\n", ""},
		{"enum without types", "enum zzShape {\n\tZZCircle(zzr)\n\tZZEmpty(\n}\n", ""},
		{"message without its end", "func zzopen() (int, error) { return 1, nil }\n", "zzv := zzopen()? \"opening\n\t_ = zzv"},
	}
	// What goes around the cursor, with Go that means the same for it.
	around := []struct{ name, decl, goty, plain string }{
		{"block of a match", "enum zzLevel { ZZDebug, ZZInfo }\n", "match zzLevel.ZZInfo {\n\t\tzzLevel.ZZDebug => {\n\t\t\tHERE\n\t\t},\n\t\tzzLevel.ZZInfo => {},\n\t}", "{\n\t\t{\n\t\t\tHERE\n\t\t}\n\t}"},
		{"block of a lambda", "", "zzf := func(f func()) {}\n\tzzf(() => {\n\t\t\tHERE\n\t})", "zzf := func(f func()) {}\n\tzzf(func() {\n\t\t\tHERE\n\t})"},
	}
	values := []struct{ name, decl, goty, plain string }{
		{"arm of a match", "enum zzLevel { ZZDebug, ZZInfo }\n", "var zzv any = match zzLevel.ZZInfo {\n\t\tzzLevel.ZZDebug => HERE,\n\t\tzzLevel.ZZInfo => nil,\n\t}\n\t_ = zzv", ""},
		{"last arm of a match", "enum zzShape { ZZCircle(zzr float64), ZZEmpty }\n", "var zzv any = match zzShape.ZZEmpty {\n\t\tzzShape.ZZCircle(zzr) => zzr,\n\t\tzzShape.ZZEmpty => HERE\n\t}\n\t_ = zzv", ""},
		{"value of a match", "enum zzLevel { ZZDebug, ZZInfo }\n", "zzv := match HERE {\n\t\tzzLevel.ZZDebug => 1,\n\t\t_ => 2,\n\t}\n\t_ = zzv", ""},
		{"branch of an if", "", "var zzv any = if n > 0 { HERE } else { nil }\n\t_ = zzv", ""},
		{"else of an if", "", "var zzv any = if n > 0 { nil } else { HERE }\n\t_ = zzv", ""},
		{"condition of an if", "", "var zzv any = if HERE { nil } else { 1 }\n\t_ = zzv", ""},
		{"string", "", "zzv := $\"a {HERE} b\"\n\t_ = zzv", ""},
		{"string with other values", "", "show($\"a {n} {HERE} {err}\")", ""},
		{"string with a format", "", "show($\"a {HERE:v}\")", ""},
		{"lambda", "func zzf(zzg func(int) any) {}\n", "zzf((zza) => HERE)\n\t_ = 0", ""},
		{"right of ??", "", "var zzv any = list ?? HERE\n\t_ = zzv", ""},
		{"left of ??", "", "var zzv any = HERE ?? nil\n\t_ = zzv", ""},
		{"call with ?", "", "zzv := HERE?\n\t_ = zzv", ""},
		{"message of ?", "func zzopen() error { return nil }\n", "zzopen()? HERE\n\t_ = 0", ""},
		{"argument of a call with defaults", "func zzf(zza any, zzb int = 2) {}\n", "zzf(HERE)\n\t_ = 0", ""},
		{"argument with a name", "func zzf(zza any, zzb int = 2) {}\n", "zzf(zza: HERE)\n\t_ = 0", ""},
		{"argument with a name before another", "func zzf(zza, zzb any) {}\n", "zzf(zzb: HERE, zza: n)\n\t_ = 0", ""},
		{"argument with a name after another", "func zzf(zza, zzb any) {}\n", "zzf(zzb: n, zza: HERE)\n\t_ = 0", ""},
		{"data with a name", "enum zzShape { ZZRect(zzw, zzh any), ZZEmpty }\n", "zzv := zzShape.ZZRect(zzh: HERE, zzw: 1)\n\t_ = zzv", ""},
		{"data of a variant", "enum zzShape { ZZCircle(zzr any), ZZEmpty }\n", "zzv := zzShape.ZZCircle(HERE)\n\t_ = zzv", ""},
	}
	valuePlaces := []string{"p.|", "p.N|", "p.Next.|", "p.X|", "p.Next.Mo|", "strings.|", "strings.To|", "other.|", "os.Std|", "fmt.|", "fmt.Spr|", "Poi|", "err.|", "other.Format(|)", "int(p.|)", "list[p.|]", "target(p, |)", "Point{N|}", "slices.So|"}
	places := []string{
		"p.|", "p.X.|", "p.X.pr|", "list.|", "list.ap|", "err.|", "err.Err|", "n.|", "strings.|", "strings.To|", "os.|", "os.Std|", "fmt.|", "fmt.Pr|", "fm|",
		"bytes.|", "slices.So|", "other.|", "|", "re|", "ret|", "fo|", "if p.|", "for _, v := range p.|", "x := |", "x := p.|\n\t_ = x", "var v str|",
		"var b strings.Builder\n\tb.|", "target(|)", "target(p, |)", "target(p, list, |)", "p.Move(|)", "Point{|}", "_ = Point{X: 1, |}", "_ = []Point{{|}}",
		"list = append(list, |)", "list[|]", "show(p.|)", "show(int(p.|))", "switch n {\n\tcase |:\n\t}", "func() { p.| }()", "var f func(*Point) error = |",
		"var w io.Writer = |", "other.Walk(|)", "other.Walk(func(s other.State) error {\n\t\ts.|\n\t})", "var s other.State\n\ts.|", "return |", "return p.X, |", "go p.|", "defer p.|",
		"_ = \"a|\"", "// a p.|", "p.X = n.|", "p.Next.|", "n = p.Next.|", "err = |", "other.Format(|)", "x, err := p.Move(1, 2)\n\tx.|", "errors.|", "time.Sec|", "stri|", "Poi|",
	}
	const base = `package p

import (
IMPORTS	"os"
	"strings"

	"example.com/m/other"
)

// A Point is a place.
type Point struct {
	X, Y int
	Name string
	Next *Point
}

// Move moves p.
func (p *Point) Move(dx, dy int) (int, error) { return p.X, nil }

func show(v ...any) {}

BEFOREfunc target(p *Point, list []string, err error) (int, error) {
	n := len(list)
	_ = n
	BEGIN
	HERE
	if n > 0 {
		END
	}
	return n, err
}

AFTERvar _, _, _ = os.Args, strings.ToUpper, other.Walk
`
	all := slices.Clone(places)
	for _, place := range valuePlaces {
		if !slices.Contains(all, place) {
			all = append(all, place)
		}
	}
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"other/other.go": `package other

import "fmt"

// A State has a name.
type State struct{ Name string }

func (s State) Len() int { return 0 }

// Walk calls f.
func Walk(f func(s State) error) {}

// Format formats s.
func Format(s fmt.State, f fmt.Formatter, v ...fmt.Stringer) fmt.State { return s }
`,
		"p/x.gty": "package p\n\nenum zzShape { ZZCircle(zzr float64) }\n",
	})
	const name = "p/x.gty"
	s.open(name)
	s.waitHover(name, "ZZCir|cle", "zzShape.ZZCircle") // goty-lsp has the types
	type answer struct {
		items            []string
		hover, signature string
	}
	// ask returns what the editor says at the cursor of text, without code.
	ask := func(text string, code [][2]string) answer {
		i := strings.Index(text, "|")
		at := positionOf([]byte(text), i, utf16Enc)
		text = text[:i] + text[i+1:]
		s.texts[name] = text
		s.change(name, nil)
		clean := func(text string) string {
			for _, c := range code {
				if c[0] == "" {
					continue
				}
				if !strings.Contains(text, c[0]) {
					return "CHANGED: " + text
				}
				text = strings.Replace(text, c[0], c[1], 1)
			}
			return text
		}
		params := map[string]any{"textDocument": map[string]any{"uri": s.uri(name)}, "position": at}
		var list struct {
			Items []struct {
				Label           string     `json:"label"`
				Kind            int        `json:"kind"`
				Detail          string     `json:"detail"`
				TextEdit        textEdit   `json:"textEdit"`
				AdditionalEdits []textEdit `json:"additionalTextEdits"`
			} `json:"items"`
		}
		json.Unmarshal(s.call("textDocument/completion", params), &list)
		var a answer
		for _, i := range list.Items {
			if strings.HasPrefix(strings.ToLower(strings.TrimLeft(i.Label, "&*[]")), "zz") {
				continue
			}
			if i.Kind == 7 && strings.HasPrefix(i.Detail, "type (from ") {
				i.Kind = 8 // it knows more about a package that the translation imports
			}
			edits := append(i.AdditionalEdits, i.TextEdit)
			slices.SortStableFunc(edits, func(a, b textEdit) int {
				return cmp.Or(a.Range.Start.Line-b.Range.Start.Line, a.Range.Start.Character-b.Range.Start.Character)
			})
			a.items = append(a.items, fmt.Sprintf("%s (%d) %s\n%s", i.Label, i.Kind, i.Detail, clean(applyTextEdits(t, text, edits, utf16Enc))))
		}
		if i > 0 && text[i-1] == '(' || strings.HasPrefix(text[i:], ")") {
			if signature, _ := decode(s.request("textDocument/signatureHelp", params).Result); signature != nil {
				a.signature = fmt.Sprint(signature)
			}
		}
		at.Character = max(at.Character-2, 0)
		params["position"] = at
		a.hover = hoverText(s.request("textDocument/hover", params).Result)
		for len(s.notes) > 0 {
			<-s.notes
		}
		return a
	}
	only, onlyPlace := regexp.MustCompile(os.Getenv("GOTY_SAME")), os.Getenv("GOTY_PLACE")
	differences := make(map[string][]string) // the titles with each one
	var order []string
	// compare notes what differs. The names of other packages that gopls offers, and
	// what is inside of other values, are a few of many, and what the translation
	// imports and the code declares change which ones.
	isSome := func(i string) bool {
		label, rest, _ := strings.Cut(i, " ")
		rest, _, _ = strings.Cut(rest, "\n")
		_, host, _ := strings.Cut(rest, `(9) "`)
		host, _, isPath := strings.Cut(host, "/")
		return isPath && strings.Contains(host, ".") && host != "example.com" || rest == `(9) "fmt"` || rest == `(9) "strconv"` ||
			strings.HasPrefix(rest, "(14)") || deeper.MatchString(label)
	}
	compare := func(title, place string, got, want answer, inValue bool) {
		var b strings.Builder
		byLabel := func(items []string) (map[string]string, []string) {
			all, order := make(map[string]string), []string{}
			for _, i := range items {
				label, _, _ := strings.Cut(i, "\n")
				if all[label] != "" {
					fmt.Fprintf(&b, "  twice %s\n", label)
				}
				all[label] = i
				if !isSome(i) {
					order = append(order, label)
				}
			}
			return all, order
		}
		gotItems, gotOrder := byLabel(got.items)
		wantItems, wantOrder := byLabel(want.items)
		for _, label := range slices.Sorted(maps.Keys(wantItems)) {
			want := wantItems[label]
			if got, ok := gotItems[label]; ok && got != want {
				fmt.Fprintf(&b, "  %s:\n%s", label, diff.Diff("want", []byte(want), "got", []byte(got)))
			} else if !ok && !isSome(want) {
				fmt.Fprintf(&b, "  missing %s\n", label)
			}
		}
		for _, label := range gotOrder {
			if wantItems[label] == "" {
				fmt.Fprintf(&b, "  added %s\n", label)
			}
		}
		if b.Len() == 0 && !slices.Equal(gotOrder, wantOrder) && !inValue {
			fmt.Fprintf(&b, "  in another order\n")
		}
		if got.hover != want.hover {
			fmt.Fprintf(&b, "  hover: %q\n  want:  %q\n", got.hover, want.hover)
		}
		if inValue && want.signature == "" && strings.Contains(strings.ToLower(got.signature), "zz") {
			got.signature = "" // of the call that goes around the cursor
		}
		if got.signature != want.signature {
			fmt.Fprintf(&b, "  signature: %s\n  want:      %s\n", got.signature, want.signature)
		}
		if b.Len() > 0 {
			key := fmt.Sprintf("%q:\n%s", place, b.String())
			if differences[key] == nil {
				order = append(order, key)
			}
			differences[key] = append(differences[key], title)
		}
	}
	// All of them take many minutes. Without GOTY_CONFORMANCE=full it asks about
	// some, with each feature and with each position of the cursor.
	full, turn := os.Getenv("GOTY_CONFORMANCE") == "full", 0
	for n, imports := range []string{"\t\"fmt\"\n", "", "unused"} {
		for i, place := range all {
			if onlyPlace != "" && place != onlyPlace || !full && onlyPlace == "" && i%3 != n {
				continue
			}
			text := strings.ReplaceAll(base, "IMPORTS", strings.Replace(imports, "unused", "\t\"fmt\"\n", 1))
			if imports == "\t\"fmt\"\n" {
				text += "\nvar _ = fmt.Sprint\n"
			}
			fill := func(before, begin, here, end, after string) string {
				return strings.NewReplacer("BEFORE", before, "BEGIN", begin, "HERE", here, "END", end, "AFTER", after).Replace(text)
			}
			plain := ask(fill("", "", place, "", ""), nil)
			title := fmt.Sprintf("imports %q", imports)
			for _, f := range features {
				if !only.MatchString(f.name) {
					continue
				}
				decl := strings.TrimPrefix(f.decl+"\n", "\n") // none if it has none
				turn++
				for i, where := range []string{"before", "after", "begin", "end"} {
					if !full && turn%16 != 4*i {
						continue
					}
					var got answer
					switch where {
					case "before":
						got = ask(fill(decl, "", place, "", ""), [][2]string{{decl, ""}})
					case "after":
						got = ask(fill("", "", place, "", decl), [][2]string{{decl, ""}})
					case "begin":
						got = ask(fill(decl, f.stmt, place, "", ""), [][2]string{{decl, ""}, {f.stmt, ""}})
					case "end":
						got = ask(fill(decl, "", place, f.stmt, ""), [][2]string{{decl, ""}, {f.stmt, ""}})
					}
					compare(title+", "+f.name+" "+where, place, got, plain, false)
				}
			}
			for _, f := range append(slices.Clone(around), values...) {
				inValue := f.plain == ""
				if inValue {
					if !slices.Contains(valuePlaces, place) || strings.Contains(f.goty, " HERE {") && strings.Contains(place, "{") {
						continue // a composite literal in a header needs parentheses
					}
					f.plain = "zzv := []any{HERE}\n\t_ = zzv"
				}
				if !only.MatchString(f.name) {
					continue
				}
				if turn++; !full && turn%3 != 0 {
					continue
				}
				decl := strings.TrimPrefix(f.decl+"\n", "\n")
				g, p := strings.Replace(f.goty, "HERE", place, 1), strings.Replace(f.plain, "HERE", place, 1)
				want := ask(fill("", "", p, "", ""), nil)
				gb, ga, _ := strings.Cut(f.goty, "HERE")
				pb, pa, _ := strings.Cut(f.plain, "HERE")
				got := ask(fill(decl, "", g, "", ""), [][2]string{{decl, ""}, {gb, pb}, {ga, pa}})
				compare(title+", in the "+f.name, place, got, want, inValue)
			}
		}
	}
	for _, key := range order {
		t.Errorf("%sin %s", key, strings.Join(differences[key], "; "))
	}
	s.stop(served)
}
