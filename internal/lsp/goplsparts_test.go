package lsp

import (
	"slices"
	"strings"
	"testing"
)

const partsSource = `package main

import "fmt"

enum Status { Paid(total int), Shipped(code string), Pending }

type Meta struct {
	Note string
	At   int
}

type Customer struct {
	Name string
	VIP  bool
}

type Order struct {
	Meta
	ID       int // the number
	Status   Status
	Customer Customer
	Items    []string
}

func describe(o Order) string {
	return match o {
		Order{Items: []} => "empty"
		Order{Status: Status.Paid(total), Customer: Customer{VIP: true, Name: name}} if total > 100 => name
		Order{Note: "x", Items: [only]} => only
		Order{Status: Status.Pending, Items: [first, ...rest]} => fmt.Sprint(first, len(rest))
		Order{ID: id} => fmt.Sprint(id)
	}
}

func route(args []string, list []Status) int {
	if args is ["add", name, ...others] && len(others) > 1 {
		return len(name)
	}
	return match list {
		[Status.Paid(n), ...] => n
		[_, more ...Status] => len(more)
		_ => 0
	}
}

func main() { fmt.Println(describe(Order{}), route(nil, nil)) }
`

// TestGoplsPartsPatterns checks what an editor gets for the patterns of slices and structs.
func TestGoplsPartsPatterns(t *testing.T) {
	const name = "x.gty"
	source := strings.Replace(partsSource, "more ...Status", "...more", 1)
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: source})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"Order{It|ems: []}", "```go\nfield Items []string\n```", "x.gty:22:Items", []string{"x.gty:22:Items", "x.gty:27:Items", "x.gty:29:Items", "x.gty:30:Items"}},
		{"\t\tOr|der{Items: []}", "```go\ntype Order struct {", "x.gty:17:Order", nil},
		{"Order{No|te: \"x\"", "```go\nfield Note string // through Meta\n```", "x.gty:8:Note", []string{"x.gty:29:Note", "x.gty:8:Note"}},
		{"Customer: Cust|omer{VIP", "```go\ntype Customer struct {", "x.gty:12:Customer", nil},
		{"Customer{V|IP: true", "```go\nfield VIP bool\n```", "x.gty:14:VIP", []string{"x.gty:14:VIP", "x.gty:28:VIP"}},
		{"Name: na|me}}", "```go\nvar name string\n```", "x.gty:28:name", []string{"x.gty:28:name", "x.gty:28:name"}},
		{"Status.Pa|id(total)", "```goty\nStatus.Paid(total int)\n```", "x.gty:5:Paid", nil},
		{"Paid(to|tal), C", "```go\nvar total int\n```", "x.gty:28:total", []string{"x.gty:28:total", "x.gty:28:total"}},
		{"[on|ly]", "```go\nvar only string\n```", "x.gty:29:only", []string{"x.gty:29:only", "x.gty:29:only"}},
		{"...re|st]", "```go\nvar rest []string\n```", "x.gty:30:rest", []string{"x.gty:30:rest", "x.gty:30:rest"}},
		{"len(re|st)", "```go\nvar rest []string\n```", "x.gty:30:rest", nil},
		{"\"add\", na|me", "```go\nvar name string\n```", "x.gty:36:name", []string{"x.gty:36:name", "x.gty:37:name"}},
		{"len(oth|ers) > 1", "```go\nvar others []string\n```", "x.gty:36:others", nil},
		{"[Status.Paid(|n), ...]", "```go\nvar n int\n```", "x.gty:40:n", []string{"x.gty:40:n", "x.gty:40:n"}},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"Order{It|ems: []}", "Lines", []string{"x.gty:22:Items=Lines", "x.gty:27:Items=Lines", "x.gty:29:Items=Lines", "x.gty:30:Items=Lines"}},
		{"\tNo|te string", "Text", []string{"x.gty:29:Note=Text", "x.gty:8:Note=Text"}},
		{"...re|st]", "others", []string{"x.gty:30:rest=others", "x.gty:30:rest=others"}},
		{"type Cust|omer struct", "Client", nil},
	} {
		if got := s.rename(name, c.mark, c.to); c.want != nil && !slices.Equal(got, c.want) || len(got) == 0 {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"28": {"28:Order:type", "28:Status:property", "28:Status:type", "28:Paid:type", "28:total:variable", "28:Customer:property", "28:Customer:type", "28:VIP:property", "28:true:variable", "28:Name:property", "28:name:variable", "28:total:variable", "28:>:operator", "28:100:number", "28:name:variable"},
		"30": {"30:Order:type", "30:Status:property", "30:Status:type", "30:Pending:type", "30:Items:property", "30:first:variable", "30:rest:variable", "30:fmt:namespace", "30:Sprint:function", "30:first:variable", "30:len:function", "30:rest:variable"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// What can be in each place.
	check := func(mark string, want ...string) {
		t.Helper()
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		} else if len(want) > 0 {
			label, _, _ := strings.Cut(want[len(want)-1], ":")
			if n := len(slices.DeleteFunc(slices.Clone(all), func(l string) bool { return l != label })); n != 1 {
				t.Errorf("completions at %s have %s %d times: %q", mark, label, n, all)
			}
		}
	}
	edit := func(from, to, mark string, want ...string) {
		t.Helper()
		s.edit(name, from, to)
		check(mark, want...)
		s.edit(name, to, from)
	}
	all := []string{"Meta: Meta: ", "ID: ID: ", "Status: Status: ", "Customer: Customer: ", "Items: Items: ", "Note: Note: ", "At: At: "}
	const line = "\t\tOrder{ID: id} => fmt.Sprint(id)\n"
	check("Customer{VI|P: true", "VIP: VIP")
	edit(line, "\t\tOrder{}\n"+line, "\t\tOrder{|}", all...)
	edit(line, "\t\tOrder{I} => 1\n"+line, "\t\tOrder{I|}", all...)
	edit(line, "\t\tOrder{ID: 1, }\n"+line, "\t\tOrder{ID: 1, |}", append([]string{all[0]}, all[2:]...)...)
	edit(line, "\t\tOrder{ID: 1, \n"+line, "\t\tOrder{ID: 1, |\n", append([]string{all[0]}, all[2:]...)...)
	edit(line, "\t\tOrder{St: Status.Pending} => 1\n"+line, "\t\tOrder{St|: Status.Pending}", "Meta: Meta", "ID: ID", "Status: Status", "Customer: Customer", "Items: Items", "Note: Note", "At: At")
	edit(line, "\t\tOrder{Customer: }\n"+line, "\t\tOrder{Customer: |}", "Customer{}: Customer{$1}")
	edit(line, "\t\tOrder{Customer: Customer{}} => 1\n"+line, "\t\tOrder{Customer: Customer{|}}", "Name: Name: ", "VIP: VIP: ")
	edit(line, "\t\tOrder{Status: }\n"+line, "\t\tOrder{Status: |}", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})", "Status.Pending: Status.Pending")
	edit(line, "\t\tOrder{Status: Status.} => 1\n"+line, "\t\tOrder{Status: Status.|}", "Paid: Paid(${1:total})", "Shipped: Shipped(${1:code})", "Pending: Pending")
	edit(line, "\t\tOrder{Status: Status.Pending} => 1\n\t\tOrder{Status: S} => 1\n"+line, "\t\tOrder{Status: S|}", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})")
	edit(line, "\t\tOrder{ID: }\n"+line, "\t\tOrder{ID: |}")
	edit(line, "\t\tO\n"+line, "\t\tO|\n", "Order{}: Order{$1}")
	edit("\t\t_ => 0\n", "\t\t[_, S]\n\t\t_ => 0\n", "\t\t[_, S|]", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})", "Status.Pending: Status.Pending")
	edit("\t\t_ => 0\n", "\t\t[_, \n\t\t_ => 0\n", "\t\t[_, |\n", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})", "Status.Pending: Status.Pending")
	edit("\t\t_ => 0\n", "\t\t[_, ...r] => 1\n\t\t_ => 0\n", "\t\t[_, ...r|]")
	edit("if args is", "if list is [] {\n\t}\n\tif args is", "if list is [|] {", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})", "Status.Pending: Status.Pending")
	edit("if args is", "if (Order{} is Order{Customer: Customer{V}}) {\n\t}\n\tif args is", "Customer{V|}}) {", "Name: Name: ", "VIP: VIP: ")

	// In a header, with the block and without it.
	const is = "if args is"
	last := []string{"Meta: Meta: ", "ID: ID: ", "Customer: Customer: ", "Items: Items: ", "Note: Note: ", "At: At: "}
	edit(is, "o := Order{}\n\tif o is Order{} {\n\t}\n\t"+is, "if o is Order{|}", all...)
	edit(is, "o := Order{}\n\tif o is Order{I} {\n\t}\n\t"+is, "if o is Order{I|}", all...)
	edit(is, "o := Order{}\n\tif o is Order{Status: Status.Pending, } && len(args) > 1 {\n\t}\n\t"+is, "Pending, |}", last...)
	edit(is, "o := Order{}\n\tif o is Order{}\n\t"+is, "if o is Order{|}", all...)
	edit(is, "o := Order{}\n\tif o is Order{I}\n\t"+is, "if o is Order{I|}", all...)
	edit(is, "o := Order{}\n\tfor o is Order{Status: Status.Pending, }\n\t"+is, "Pending, |}", last...)
	edit(is, "o := Order{}\n\tif o is Order{Status: S}\n\t"+is, "Status: S|}", "Status.Paid: Status.Paid(${1:total})", "Status.Shipped: Status.Shipped(${1:code})", "Status.Pending: Status.Pending")
	edit(is, "o := Order{}\n\tif o is Order {}\n\t"+is, "if o is Order {|}")
	s.wait(name)

	// Errors, once each.
	for _, c := range []struct{ from, to, want string }{
		{"Order{Items: []} =>", "Order{Itms: []} =>", "x.gty:27:Itms: unknown field Itms in struct literal of type Order"},
		{"Order{Items: []} =>", "Order{Items: [1]} =>", "x.gty:27:1: cannot convert 1 (untyped int constant) to type string"},
		{"[only]} => only", "[only]} => \"\"", "x.gty:29:only: declared and not used: only"},
		{"Order{ID: id} =>", "Order{ID: id string} =>", "x.gty:31:string: id has type int, not string"},
	} {
		s.edit(name, c.from, c.to)
		s.wait(name, c.want)
		s.edit(name, c.to, c.from)
		s.wait(name)
	}
	const title = "Add the missing cases"
	s.edit(name, line, "")
	s.wait(name, "x.gty:26:match o: match is not exhaustive: missing Order{Status: Status.Paid, Items: [_, ...]}, Order{Status: Status.Shipped, Items: [_, ...]}")
	action := s.actions(name, "match |o", "match |o")[title]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	s.edit(name, "\t\t_ => 0\n", "")
	s.wait(name, "x.gty:40:match list: match is not exhaustive: missing []")
	s.apply(s.actions(name, "match |list", "match |list")[title])
	s.wait(name)
	text := s.texts[name]
	for _, want := range []string{
		"\t\tOrder{Status: Status.Paid(_), Items: [_, ...]} => panic(\"unimplemented\"),\n\t\tOrder{Status: Status.Shipped(_), Items: [_, ...]} => panic(\"unimplemented\"),\n\t}",
		"\t\t[_, ...more] => len(more)\n\t\t[] => panic(\"unimplemented\"),\n\t}",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	s.stop(served)
}

// TestGoplsPartsPackages checks completions and "Add the missing cases" in the patterns of
// structs that other packages have, which the file can lack the import for.
func TestGoplsPartsPackages(t *testing.T) {
	const name = "main.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod":         enumFiles["go.mod"],
		"shop/shop.gty":  "package shop\n\nenum Status { Paid(total int), Pending }\n\ntype Order struct {\n\tStatus Status\n\tItems  []Item\n\tnote   string\n}\n\ntype Item struct {\n\tName string\n\tcost int\n}\n\ntype hidden struct{ N int }\n\nfunc Hidden() hidden { return hidden{} }\n",
		"shop/other.go":  "package shop\n\nfunc (o Order) Note() string { return o.note }\n",
		"last/last.gty":  "package last\n\nimport \"example.com/m/shop\"\n\nfunc Order() shop.Order { return shop.Order{} }\n",
		name:             "package main\n\nimport (\n\t\"example.com/m/last\"\n)\n\nfunc main() {\n\tmatch last.Order() {\n\t\t_ => {}\n\t}\n}\n",
		"cmd/hidden.gty": "package main\n\nimport \"example.com/m/shop\"\n\nfunc main() {\n\tmatch shop.Hidden() {\n\t\t_ => {}\n\t}\n}\n",
	})
	s.open(name)
	s.wait(name)
	check := func(file, mark string, want ...string) {
		t.Helper()
		if own, _ := s.items(file, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		}
	}
	const last = "\t\t_ => {}\n"
	s.edit(name, last, "\t\ts\n"+last)
	check(name, "\t\ts|\n", "shop.Order{}: shop.Order{$1}")
	s.edit(name, "\t\ts\n", "\t\tshop.\n")
	check(name, "\t\tshop.|\n")
	s.edit(name, "\t\tshop.\n", "\t\tshop.Order{}\n")
	s.edit(name, "last\"\n", "last\"\n\t\"example.com/m/shop\"\n")
	check(name, "Order{|}", "Status: Status: ", "Items: Items: ")
	s.edit(name, "Order{}\n", "Order{Items: [I]}\n")
	check(name, "[I|]", "shop.Item{}: shop.Item{$1}")
	s.edit(name, "[I]}\n", "[shop.Item{}]}\n")
	check(name, "Item{|}", "Name: Name: ")
	s.edit(name, "Items: [shop.Item{}]}\n", "Status: }\n")
	check(name, "Status: |}", "shop.Status.Paid: shop.Status.Paid(${1:total})", "shop.Status.Pending: shop.Status.Pending")

	s.edit(name, "\t\tshop.Order{Status: }\n"+last, "\t\tshop.Order{Status: shop.Status.Pending, Items: [_, ...]} => {}\n")
	s.wait(name, "main.gty:9:match last.Order(): match is not exhaustive: missing shop.Order{Status: shop.Status.Paid}, shop.Order{Status: shop.Status.Pending, Items: []}")
	action := s.actions(name, "match |last", "match |last")["Add the missing cases"]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	if want := "Items: [_, ...]} => {}\n\t\tshop.Order{Status: shop.Status.Paid(_)} => {},\n\t\tshop.Order{Status: shop.Status.Pending, Items: []} => {},\n\t}"; !strings.Contains(s.texts[name], want) {
		t.Errorf("no %q in\n%s", want, s.texts[name])
	}

	s.open("cmd/hidden.gty")
	s.wait("cmd/hidden.gty")
	s.edit("cmd/hidden.gty", last, "\t\th\n"+last)
	check("cmd/hidden.gty", "\t\th|\n")
	s.stop(served)
}
