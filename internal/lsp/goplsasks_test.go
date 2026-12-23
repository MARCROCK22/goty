package lsp

import (
	"slices"
	"strings"
	"testing"
)

const asksSource = `package main

import "fmt"

enum Shape { Circle(r int), Square(side int), Empty }

enum Fail error { Missing(name string) = $"no {name}", Closed = "closed" }

type Address struct {
	City string
	Zip  int
}

type User struct {
	Name    string
	Age     int
	Shape   Shape
	Address *Address
	Data    any
	next    *User
}

type Limit struct{ Max int }

func (l Limit) Error() string { return "limit" }

func kind(v any, err error) string {
	if v is User{Age: 30, Name: name} {
		return name
	} else if v is Shape.Circle(r) && r > 1 {
		return fmt.Sprint(r)
	} else if v is $"/users/{id int}" {
		return fmt.Sprint(id)
	}
	if err is Limit{Max: top} {
		return fmt.Sprint(top)
	}
	return match v {
		User{Address: Address{City: city}} => city
		User{Data: Shape.Square(side)} => fmt.Sprint(side)
		Limit{Max: 1} => "one"
		_ => ""
	}
}

func of(p *User) string {
	if p is User{Name: name, next: User{Age: age}} && age > 1 {
		return name
	}
	return match p {
		nil => "nobody"
		User{Age: 1, Name: name} => name
		User{Address: nil} => "homeless"
		_ => p.Name
	}
}

func main() { fmt.Println(kind(nil, nil), of(nil)) }
`

// TestGoplsAsks checks what an editor gets for the patterns that say their type, for a value of
// an interface or a pointer.
func TestGoplsAsks(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: asksSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
	}{
		{"v is Us|er{", "```go\ntype User struct {", "x.gty:14:User"},
		{"v is User{A|ge", "```go\nfield Age int\n```", "x.gty:16:Age"},
		{"30, Name: na|me", "```go\nvar name string\n```", "x.gty:28:name"},
		{"v is Sha|pe.Circle(r)", "```goty\nenum Shape", "x.gty:5:Shape"},
		{"v is Shape.Cir|cle(r)", "```goty\nShape.Circle(r int)\n```", "x.gty:5:Circle"},
		{"Circle(|r) &&", "```go\nvar r int\n```", "x.gty:30:r"},
		{"{i|d int}", "```go\nvar id int\n```", "x.gty:32:id"},
		{"err is Lim|it{", "```go\ntype Limit struct", "x.gty:23:Limit"},
		{"Max: to|p}", "```go\nvar top int\n```", "x.gty:35:top"},
		{"\t\tUser{Addr|ess: Address{", "```go\nfield Address *Address\n```", "x.gty:18:Address"},
		{"Address: Addr|ess{City", "```go\ntype Address struct {", "x.gty:9:Address"},
		{"Address{Ci|ty", "```go\nfield City string\n```", "x.gty:10:City"},
		{"Data: Shape.Squ|are(side)", "```goty\nShape.Square(side int)\n```", "x.gty:5:Square"},
		{"Square(si|de)} =>", "```go\nvar side int\n```", "x.gty:40:side"},
		{"p is Us|er{", "```go\ntype User struct {", "x.gty:14:User"},
		{"ne|xt: User", "```go\nfield next *User\n```", "x.gty:20:next"},
		{"next: User{Age: a|ge", "```go\nvar age int\n```", "x.gty:47:age"},
		{"|p is User", "```go\nvar p *User\n```", "x.gty:46:p"},
		{"1, Na|me: name", "```go\nfield Name string\n```", "x.gty:15:Name"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"\tA|ge     int", "Years", []string{"x.gty:16:Age=Years", "x.gty:28:Age=Years", "x.gty:47:Age=Years", "x.gty:52:Age=Years"}},
		{"type Li|mit struct", "Bound", []string{"x.gty:23:Limit=Bound", "x.gty:25:Limit=Bound", "x.gty:35:Limit=Bound", "x.gty:41:Limit=Bound"}},
		{"Squ|are(side int)", "Box", []string{"x.gty:40:Square=Box", "x.gty:5:Square=Box"}},
		{"Name: na|me} {", "who", []string{"x.gty:28:name=who", "x.gty:29:name=who"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"28": {"28:v:parameter", "28:User:type", "28:Age:property", "28:30:number", "28:Name:property", "28:name:variable"},
		"47": {"47:p:parameter", "47:User:type", "47:Name:property", "47:name:variable", "47:next:property", "47:User:type", "47:Age:property", "47:age:variable", "47:age:variable", "47:>:operator", "47:1:number"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// What can be in each place.
	edit := func(from, to, mark string, want ...string) {
		t.Helper()
		s.edit(name, from, to)
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		}
		s.edit(name, to, from)
	}
	all := []string{"Name: Name: ", "Age: Age: ", "Shape: Shape: ", "Address: Address: ", "Data: Data: ", "next: next: "}
	shapes := []string{"Shape.Circle: Shape.Circle(${1:r})", "Shape.Square: Shape.Square(${1:side})", "Shape.Empty: Shape.Empty"}
	const is = "v is User{Age: 30, Name: name}"
	edit(is, "v is User{}", "v is User{|}", all...)
	edit(is, "v is User{A}", "v is User{A|}", all...)
	edit(is, "v is User{Age: 1, }", "v is User{Age: 1, |}", append([]string{all[0]}, all[2:]...)...)
	edit(is, "v is User{Shape: }", "v is User{Shape: |}", shapes...)
	edit(is, "v is User{Address: }", "v is User{Address: |}", "Address{}: Address{$1}")
	edit(is, "v is User{Address: Address{}}", "v is User{Address: Address{|}}", "City: City: ", "Zip: Zip: ")
	edit(is, "v is User{Address: Address{Z}}", "v is User{Address: Address{Z|}}", "City: City: ", "Zip: Zip: ")
	edit(is, "v is User{next: User{Shape: }}", "v is User{next: User{Shape: |}}", shapes...)
	edit(is, "v is User{Data: Address{}}", "v is User{Data: Address{|}}", "City: City: ", "Zip: Zip: ")
	edit("v is Shape.Circle(r) &&", "v is Shape. &&", "v is Shape.| &&", "Circle: Circle(${1:r})", "Square: Square(${1:side})", "Empty: Empty")
	edit("err is Limit{Max: top}", "err is Limit{}", "err is Limit{|}", "Max: Max: ")
	edit("\t\tLimit{Max: 1} => \"one\"\n", "\t\tLimit{} => \"one\"\n", "\t\tLimit{|}", "Max: Max: ")
	edit("\t\tLimit{Max: 1} => \"one\"\n", "\t\tLimit{\n", "\t\tLimit{|\n", "Max: Max: ")
	edit("\t\tLimit{Max: 1} => \"one\"\n", "\t\tAddress{Zip: 1, } => \"one\"\n", "\t\tAddress{Zip: 1, |}", "City: City: ")
	const ptr = "p is User{Name: name, next: User{Age: age}}"
	edit(ptr, "p is ", "p is | &&", "User{}: User{$1}")
	edit(ptr, "p is U", "p is U| &&", "User{}: User{$1}")
	edit(ptr, "p is User{}", "p is User{|}", all...)
	edit(ptr, "p is User{next: }", "p is User{next: |}", "User{}: User{$1}")
	edit(ptr, "p is User{next: User{next: User{}}}", "p is User{next: User{next: User{|}}}", all...)
	edit("\t\tUser{Address: nil} =>", "\t\tUser{} =>", "\t\tUser{|} =>", all...)
	edit("\t\tUser{Address: nil} =>", "\t\tUser{Shape: S} =>", "\t\tUser{Shape: S|} =>", shapes...)
	edit("\t\tUser{Address: nil} =>", "\t\tU =>", "\t\tU| =>", "User{}: User{$1}")
	// With and without the block.
	edit("if "+is+" {", "if v is User{} {", "if v is User{|} {", all...)
	edit("\tif err is", "\tif v is User{}\n\tif err is", "\tif v is User{|}\n", all...)
	edit("\tif err is", "\tif v is User{N}\n\tif err is", "\tif v is User{N|}\n", all...)
	edit("\tif err is", "\tif v is User {}\n\tif err is", "\tif v is User {|}\n")
	s.wait(name)

	// Errors, once each.
	for _, c := range []struct{ from, to, want string }{
		{"v is User{Age: 30,", "v is User{Agee: 30,", "x.gty:28:Agee: unknown field Agee in struct literal of type User"},
		{"v is User{Age: 30,", "v is Nope{Age: 30,", "x.gty:28:Nope: undefined: Nope"},
		{"v is User{Age: 30,", "v is User{Age: \"a\",", "x.gty:28:\"a\": cannot convert \"a\" (untyped string constant) to type int"},
		{"p is User{Name: name, next", "p is Limit{Max: 1} && p is User{Name: name, next", "x.gty:47:Limit{Max: 1}: this is a pattern for Limit, but p has type *User"},
	} {
		s.edit(name, c.from, c.to)
		s.wait(name, c.want)
		s.edit(name, c.to, c.from)
		s.wait(name)
	}
	const title = "Add the missing cases"
	s.edit(name, "\t\tnil => \"nobody\"\n", "")
	s.edit(name, "\t\t_ => p.Name\n", "")
	s.wait(name, "x.gty:50:match p: match is not exhaustive: missing nil, User{}")
	action := s.actions(name, "match |p", "match |p")[title]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	if text, want := s.texts[name], "\t\tUser{Address: nil} => \"homeless\"\n\t\tnil => panic(\"unimplemented\"),\n\t\tUser{} => panic(\"unimplemented\"),\n\t}"; !strings.Contains(text, want) {
		t.Errorf("no %q in\n%s", want, text)
	}
	s.stop(served)
}

const pointersSource = `package main

import "fmt"

enum Shape { Circle(r int), Empty }

type Address struct {
	City string
	Zip  int
}

type User struct {
	Name  string
	Age   int
	Shape Shape
	Home  *Address
	Data  any
	next  *User
}

type Lost struct{ Path string }

type Box[T any] struct{ Item T }

func (l *Lost) Error() string { return l.Path }

func kind(v any, err error) string {
	if v is *User{Age: 40, next: User{Name: other}} && other != "" {
		return other
	} else if err is *Lost{Path: path} {
		return path
	}
	return match v {
		*User{Age: age, Data: *Address{City: town}} if age > 1 => town
		*User{Home: Address{Zip: 1}} => "one"
		User{Name: own} => own
		_ => ""
	}
}

func main() { fmt.Println(kind(nil, nil)) }
`

// TestGoplsPointers checks what an editor gets for *User{...}, for a value of an interface.
func TestGoplsPointers(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: pointersSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
	}{
		{"v is *Us|er{", "```go\ntype User struct {", "x.gty:12:User"},
		{"v is *User{A|ge", "```go\nfield Age int\n```", "x.gty:14:Age"},
		{"40, ne|xt: User", "```go\nfield next *User\n```", "x.gty:18:next"},
		{"next: Us|er{Name", "```go\ntype User struct {", "x.gty:12:User"},
		{"{Name: oth|er}", "```go\nvar other string\n```", "x.gty:28:other"},
		{"err is *Lo|st{", "```go\ntype Lost struct", "x.gty:21:Lost"},
		{"Lost{Pa|th: path}", "```go\nfield Path string\n```", "x.gty:21:Path"},
		{"Lost{Path: pa|th}", "```go\nvar path string\n```", "x.gty:30:path"},
		{"\t\t*Us|er{Age: age", "```go\ntype User struct {", "x.gty:12:User"},
		{"Data: *Add|ress{City", "```go\ntype Address struct {", "x.gty:7:Address"},
		{"Address{Ci|ty: town", "```go\nfield City string\n```", "x.gty:8:City"},
		{"City: to|wn}", "```go\nvar town string\n```", "x.gty:34:town"},
		{"\t\t*User{Ho|me: Address", "```go\nfield Home *Address\n```", "x.gty:16:Home"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"\tA|ge   int", "Years", []string{"x.gty:14:Age=Years", "x.gty:28:Age=Years", "x.gty:34:Age=Years"}},
		{"type Lo|st struct", "Gone", []string{"x.gty:21:Lost=Gone", "x.gty:25:Lost=Gone", "x.gty:30:Lost=Gone"}},
		{"type Add|ress struct", "Place", []string{"x.gty:16:Address=Place", "x.gty:34:Address=Place", "x.gty:35:Address=Place", "x.gty:7:Address=Place"}},
		{"City: to|wn}", "place", []string{"x.gty:34:town=place", "x.gty:34:town=place"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"28": {"28:v:parameter", "28:*:operator", "28:User:type", "28:Age:property", "28:40:number", "28:next:property", "28:User:type", "28:Name:property", "28:other:variable", "28:other:variable", "28:!=:operator", "28:\"\":string"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// What can be in each place.
	edit := func(from, to, mark string, want ...string) {
		t.Helper()
		s.edit(name, from, to)
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		}
		s.edit(name, to, from)
	}
	all := []string{"Name: Name: ", "Age: Age: ", "Shape: Shape: ", "Home: Home: ", "Data: Data: ", "next: next: "}
	const is = "v is *User{Age: 40, next: User{Name: other}}"
	edit(is, "v is *User{}", "v is *User{|}", all...)
	edit(is, "v is *User{A}", "v is *User{A|}", all...)
	edit(is, "v is *User{Age: 1, }", "v is *User{Age: 1, |}", append([]string{all[0]}, all[2:]...)...)
	edit(is, "v is *User{Shape: }", "v is *User{Shape: |}", "Shape.Circle: Shape.Circle(${1:r})", "Shape.Empty: Shape.Empty")
	edit(is, "v is *Box{}", "v is *Box{|}", "Item: Item: ")
	edit(is, "v is *Box[int]{}", "v is *Box[int]{|}", "Item: Item: ")
	edit(is, "v is *User{Home: }", "v is *User{Home: |}", "Address{}: Address{$1}")
	edit(is, "v is *User{Data: *Address{}}", "v is *User{Data: *Address{|}}", "City: City: ", "Zip: Zip: ")
	edit(is, "v is *User{next: User{}}", "v is *User{next: User{|}}", all...)
	edit("err is *Lost{Path: path}", "err is *Lost{}", "err is *Lost{|}", "Path: Path: ")
	edit("\t\t*User{Home: Address{Zip: 1}} =>", "\t\t*User{} =>", "\t\t*User{|} =>", all...)
	edit("\t\t*User{Home: Address{Zip: 1}} =>", "\t\t*Address{Zip: 1, } =>", "\t\t*Address{Zip: 1, |} =>", "City: City: ")
	// What the arms for a *User have is not what those for a User have.
	const arm = "\t\t*User{Home: Address{Zip: 1}} => \"one\"\n"
	const shapes = "\t\t*User{Shape: Shape.Circle(_)} => \"a\"\n\t\tUser{Shape: Shape.Empty} => \"b\"\n"
	edit(arm, shapes+"\t\t*User{Shape: } => \"c\"\n", "\t\t*User{Shape: |}", "Shape.Empty: Shape.Empty")
	edit(arm, shapes+"\t\tUser{Shape: } => \"c\"\n", "\t\tUser{Shape: |}", "Shape.Circle: Shape.Circle(${1:r})")
	// With the block, and without it.
	edit("if "+is+" && other != \"\" {", "if v is *User{} {", "if v is *User{|} {", all...)
	edit("\treturn match v", "\tif v is *User{}\n\treturn match v", "\tif v is *User{|}\n", all...)
	edit("\treturn match v", "\tif v is *User{N}\n\treturn match v", "\tif v is *User{N|}\n", all...)
	s.wait(name)

	// Errors, once each.
	for _, c := range []struct{ from, to, want string }{
		{"v is *User{Age: 40", "v is *User{Agee: 40", "x.gty:28:Agee: unknown field Agee in struct literal of type User"},
		{"v is *User{Age: 40", "v is *Nope{Age: 40", "x.gty:28:Nope: undefined: Nope"},
		{"v is *User{Age: 40", "v is **User{Age: 40", "x.gty:28:**User: a pattern with fields has one * at most: *User{Name: name}"},
		{"next: User{Name: other}", "next: *User{Name: other}", "x.gty:28:*User: a pattern with fields has no *, also for a pointer: User{Name: name}"},
		{"err is *Lost{", "err is Lost{", "x.gty:30:Lost{Path: path}: Lost is not an error, so errors.As cannot look for it in err, but *Lost is: *Lost{Path: path}"},
	} {
		s.edit(name, c.from, c.to)
		s.wait(name, c.want)
		s.edit(name, c.to, c.from)
		s.wait(name)
	}
	s.stop(served)
}
