package driver

import (
	"bytes"
	"fmt"
	gobuild "go/build"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The type of the fields that can be absent, which only one file of a package has.
//
// goty build chooses it for each build: see transpile.OptionalFile. The .go files that goty export writes are for
// all of them, so there has to be one that is in every build that has some file with such a field, or several that
// are never in the same one.

// optionalFiles returns the files, by their .go names, that have the type for the packages of paths. problems has
// those that would have it in some builds and not in others.
func (e *exporter) optionalFiles(paths []string) (files map[string]bool, problems map[string]load.Error, err error) {
	files, problems = make(map[string]bool), make(map[string]load.Error)
	for _, list := range e.optionalPackages(paths, files) {
		if err := e.chooseOptional(list, files, problems); err != nil {
			return nil, nil, err
		}
	}
	return files, problems, nil
}

// optionalPackages returns the files that have some of these fields in the directories of paths, those of each
// package together: first the ones that are not for tests. It adds to files those that are not of a package.
func (e *exporter) optionalPackages(paths []string, files map[string]bool) map[[2]string][]string {
	wanted := make(map[string]bool)
	for _, path := range paths {
		wanted[filepath.Dir(path)] = true
	}
	packages := make(map[[2]string][]string)
	for path := range e.files {
		if !wanted[filepath.Dir(path)] || !e.hasOptional(path) {
			continue
		}
		if slices.Contains(constraintTags(e.files[path].text), "ignore") { // it says that the file is not of the package
			files[path] = true
			continue
		}
		pkg := [2]string{filepath.Dir(path), e.files[path].parse().AST.Name.Name}
		packages[pkg] = append(packages[pkg], path)
	}
	for _, list := range packages {
		slices.SortFunc(list, func(a, b string) int {
			switch {
			case isTestFile(a) == isTestFile(b):
				return strings.Compare(a, b)
			case isTestFile(a):
				return 1
			}
			return -1
		})
	}
	return packages
}

// hasOptional reports whether the file with the .go name path has fields that can be absent.
func (e *exporter) hasOptional(path string) bool {
	src := e.files[path].parse()
	return src.AST != nil && src.AST.Optional.IsValid()
}

func isTestFile(path string) bool { return strings.HasSuffix(path, "_test.go") }

// chooseOptional adds to files those of list, the ones of a package that have some of these fields, that have the
// type, or to problems the one that would have it in some builds and not in others.
func (e *exporter) chooseOptional(list []string, files map[string]bool, problems map[string]load.Error) error {
	if len(list) == 1 {
		files[list[0]] = true
		return nil
	}
	platforms, err := e.platforms()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(path string) bool { return !e.isConstrained(path, platforms) }); i >= 0 && isTestFile(list[i]) == isTestFile(list[0]) {
		files[list[i]] = true
		return nil
	}
	builds := e.buildsOf(list, platforms)
	number := make(map[string]int) // of those with each file
	for _, path := range list {
		for _, b := range builds {
			if e.isIn(b, path) {
				number[path]++
			}
		}
	}
	// Those with more are first, as others can be in no other build.
	slices.SortStableFunc(list, func(a, b string) int {
		if isTestFile(a) != isTestFile(b) {
			return 0
		}
		return number[b] - number[a]
	})
	in := make([]string, len(builds)) // the file that has it in each one
	for _, path := range list {
		var lacking []int
		other := ""
		for i, b := range builds {
			switch {
			case !e.isIn(b, path):
			case in[i] == "":
				lacking = append(lacking, i)
			default:
				other = in[i]
			}
		}
		if len(lacking) == 0 {
			continue
		}
		if other != "" {
			problems[path] = load.Error{Pos: e.fset.Position(e.files[path].parse().AST.Optional), Msg: fmt.Sprintf(
				"in Go, only one file of the package can have the type of the fields that can be absent, but this one would have it in some builds, as %s, and %s in others: declare a struct with one of them in a file without build constraints",
				describe(builds[lacking[0]]), filepath.Base(e.files[other].goty))}
			return nil
		}
		files[path] = true
		for _, i := range lacking {
			in[i] = path
		}
	}
	return nil
}

// withOptional returns paths, those of the files to export, with the others that have to change with them: the one
// that has the type in their packages, and the one that had it.
func (e *exporter) withOptional(paths []string) ([]string, error) {
	paths = slices.Clip(paths)
	changed := slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return e.files[path] == nil || !e.hasOptional(path) })
	files, _, err := e.optionalFiles(changed)
	if err != nil {
		return nil, err
	}
	for _, list := range e.optionalPackages(changed, make(map[string]bool)) {
		if !slices.ContainsFunc(list, func(path string) bool { return slices.Contains(changed, path) }) {
			continue
		}
		for _, path := range list {
			text, _ := os.ReadFile(path)
			if files[path] || transpile.IsExport(path, text) && bytes.Contains(text, []byte("\ntype "+types.OptionalName+"[")) {
				paths = append(paths, path)
			}
		}
	}
	return paths, nil
}

// describe returns what says which build b is.
func describe(b gobuild.Context) string {
	text := b.GOOS + "/" + b.GOARCH
	if len(b.BuildTags) > 0 {
		text += " with the tags " + strings.Join(b.BuildTags, ",")
	}
	return text
}

// isConstrained reports whether some builds do not have the file with the .go name path.
func (e *exporter) isConstrained(path string, platforms []gobuild.Context) bool {
	return constraintTags(e.files[path].text) != nil || e.usesC(path) ||
		slices.ContainsFunc(platforms, func(b gobuild.Context) bool { return !e.matches(b, path) })
}

// isIn reports whether the build b has the file with the .go name path.
func (e *exporter) isIn(b gobuild.Context, path string) bool {
	return e.matches(b, path) && (b.CgoEnabled || !e.usesC(path))
}

// usesC reports whether the file with the .go name path uses cgo.
func (e *exporter) usesC(path string) bool {
	return slices.ContainsFunc(e.files[path].parse().AST.Imports, func(spec *ast.ImportSpec) bool { return spec.Path.Value == `"C"` })
}

// buildsOf returns the builds that can have some of paths and not others: those for each one of platforms, with and
// without cgo and the tags in the constraints of the files, and with the versions of Go that are there.
func (e *exporter) buildsOf(paths []string, platforms []gobuild.Context) []gobuild.Context {
	known := map[string]bool{"unix": true, "cgo": true, "gc": true, "gccgo": true}
	for _, p := range platforms {
		known[p.GOOS], known[p.GOARCH] = true, true
	}
	tags := make([][]string, len(paths)) // of each file
	versions := map[int]bool{len(platforms[0].ReleaseTags): true}
	for i, path := range paths {
		for _, tag := range constraintTags(e.files[path].text) {
			minor, isVersion := strings.CutPrefix(tag, "go1.")
			if n, err := strconv.Atoi(minor); isVersion && err == nil && n > 0 {
				versions[n], versions[n-1] = true, true
			} else if !known[tag] {
				tags[i] = append(tags[i], tag)
			}
		}
	}
	var builds []gobuild.Context
	for _, set := range tagSets(tags) {
		for _, n := range slices.Backward(slices.Sorted(maps.Keys(versions))) {
			for _, b := range platforms {
				b.BuildTags = append(slices.Clone(b.BuildTags), set...)
				b.ReleaseTags = nil
				for i := range n {
					b.ReleaseTags = append(b.ReleaseTags, "go1."+strconv.Itoa(i+1))
				}
				for _, cgo := range []bool{b.CgoEnabled, !b.CgoEnabled} {
					b.CgoEnabled = cgo
					builds = append(builds, b)
				}
			}
		}
	}
	return builds
}

// tagSets returns the sets of tags that tell apart the builds with some files, whose constraints have the ones of
// tags. If they are many, it has those that matter for two of the files.
func tagSets(tags [][]string) [][]string {
	joined := func(lists ...[]string) []string {
		list := slices.Concat(lists...)
		slices.Sort(list)
		return slices.Compact(list)
	}
	sets := subsets(joined(tags...))
	if len(sets[len(sets)-1]) <= maxSubsets {
		return sets
	}
	seen := make(map[string]bool)
	for _, set := range sets {
		seen[strings.Join(set, ",")] = true
	}
	for i := range tags {
		for j := range i {
			for _, set := range subsets(joined(tags[i], tags[j])) {
				if key := strings.Join(set, ","); !seen[key] {
					seen[key] = true
					sets = append(sets, set)
				}
			}
		}
	}
	return sets
}
