package driver

import "strings"

// overlayCommands are the go commands that load packages and accept the
// -overlay flag. goty translates .gty files only for these; every other
// command (env, version, mod edit, ...) is passed to go untouched. Two-word
// commands are mod and work subcommands. fix, generate and clean accept
// -overlay too, but would act on the virtual files: they stay untouched. For
// fmt, see runFmt.
var overlayCommands = set(
	"build", "install", "list", "run", "test", "vet", "get",
	"mod tidy", "mod vendor", "mod why", "work sync", "work vendor",
)

// coverCommands are the overlay commands that accept -cover and the flags
// that imply it (coverFlags): those that build packages.
var (
	coverCommands = set("build", "install", "list", "run", "test")
	coverFlags    = set("cover", "covermode", "coverpkg", "coverprofile")
)

// overlayCommand returns the overlay command args starts with and the
// arguments that follow it, or "" if args start with no overlay command.
func overlayCommand(args []string) (sub string, rest []string) {
	if len(args) > 1 && overlayCommands[args[0]+" "+args[1]] {
		return args[0] + " " + args[1], args[2:]
	}
	if len(args) > 0 && overlayCommands[args[0]] {
		return args[0], args[1:]
	}
	return "", nil
}

// buildValueFlags are the build flags that take a value (see `go help build`).
// Written as "-flag value", they consume the next argument. Any flag not
// listed for a subcommand is treated as a boolean flag.
var buildValueFlags = set(
	"C", "o", "p", "asmflags", "buildmode", "compiler", "covermode", "coverpkg",
	"gccgoflags", "gcflags", "installsuffix", "ldflags", "mod", "modfile",
	"overlay", "pgo", "pkgdir", "tags", "toolexec",
	"debug-actiongraph", "debug-runtime-trace", "debug-trace",
)

// commandValueFlags are value-taking flags specific to one subcommand
// (see `go help run`, `go help list`, `go help vet`, `go help testflag`).
var commandValueFlags = map[string]map[string]bool{
	"run":         set("exec"),
	"list":        set("f", "reuse"),
	"vet":         set("c", "vettool"),
	"mod tidy":    set("go", "compat"),
	"mod vendor":  set("o"),
	"work vendor": set("o"),
	"test": set(
		"exec", "bench", "benchtime", "blockprofile", "blockprofilerate", "count",
		"coverprofile", "cpu", "cpuprofile", "fuzz", "fuzzminimizetime", "fuzztime",
		"list", "memprofile", "memprofilerate", "mutexprofile", "mutexprofilefraction",
		"outputdir", "parallel", "run", "shuffle", "skip", "timeout", "trace", "vet",
	),
}

// invocation is a parsed command line for one of the overlayCommands.
type invocation struct {
	sub         string   // the go command, such as "build" or "mod tidy"
	args        []string // arguments after sub, without any -overlay or -toolexec flag
	chdirLen    int      // number of leading args that form the -C flag (0, 1 or 2)
	chdir       string   // value of -C, or "" if absent
	userOverlay string   // value of a -overlay flag given by the user, or ""
	toolexec    *string  // value of a -toolexec flag given by the user, or nil
	cover       bool     // the flags turn coverage on
	gotyFiles   []int    // indexes into args of the .gty file arguments
}

// parse splits the arguments that follow sub the way the go command reads
// them, and records where the .gty file arguments are.
//
// The rules follow cmd/go:
//   - -C must be the first flag.
//   - build, install, list and run stop reading flags at the first non-flag
//     argument or at "--".
//   - test and vet accept flags after the package arguments; test passes
//     everything after -args to the test binary untouched.
//   - run takes the leading arguments ending in .go as source files and treats
//     the rest as the program's own arguments; goty extends that to .gty.
func parse(sub string, args []string) *invocation {
	inv := &invocation{sub: sub}
	extra := commandValueFlags[sub]
	takesValue := func(name string) bool {
		if sub == "test" {
			name = strings.TrimPrefix(name, "test.")
		}
		return buildValueFlags[name] || extra[name]
	}
	mixed := sub == "test" || sub == "vet" // flags may follow package arguments

	out := make([]string, 0, len(args))
	i := 0
	if len(args) > 0 {
		if name, val, hasVal, ok := splitFlag(args[0]); ok && name == "C" {
			out = append(out, args[0])
			i = 1
			if hasVal {
				inv.chdir = val
			} else if len(args) > 1 {
				inv.chdir = args[1]
				out = append(out, args[1])
				i = 2
			}
			inv.chdirLen = len(out)
		}
	}

	flagsDone := false // no more flags: everything left is positional
	runFiles := true   // run: still inside the leading list of source files
	for ; i < len(args); i++ {
		a := args[i]
		if !flagsDone {
			if a == "--" {
				out = append(out, a)
				flagsDone = true
				continue
			}
			if sub == "test" && (a == "-args" || a == "--args") {
				out = append(out, args[i:]...)
				break
			}
			if name, val, hasVal, ok := splitFlag(a); ok {
				if (name == "overlay" || name == "toolexec") && (hasVal || i+1 < len(args)) {
					if !hasVal {
						i++
						val = args[i]
					}
					if name == "overlay" {
						inv.userOverlay = val
					} else {
						inv.toolexec = &val
					}
					continue
				}
				if coverFlags[strings.TrimPrefix(name, "test.")] && coverCommands[sub] {
					inv.cover = true
				}
				out = append(out, a)
				if !hasVal && takesValue(name) && i+1 < len(args) {
					i++
					out = append(out, args[i])
				}
				continue
			}
			if !mixed {
				flagsDone = true
			}
		}

		// a is a positional argument.
		switch {
		case sub == "run":
			if runFiles && (strings.HasSuffix(a, ".go") || strings.HasSuffix(a, ".gty")) {
				if strings.HasSuffix(a, ".gty") {
					inv.gotyFiles = append(inv.gotyFiles, len(out))
				}
			} else {
				runFiles = false
			}
		case strings.HasSuffix(a, ".gty"):
			inv.gotyFiles = append(inv.gotyFiles, len(out))
		}
		out = append(out, a)
	}
	inv.args = out
	return inv
}

// command returns the arguments for the go command: the subcommand, the -C
// flag if any (it must stay first), -overlay=overlayPath, the -toolexec flag
// if any, and the remaining arguments with each .gty file argument renamed to
// its .go counterpart.
func (inv *invocation) command(overlayPath string) []string {
	cmd := make([]string, 0, len(inv.args)+4)
	cmd = append(cmd, strings.Fields(inv.sub)...)
	cmd = append(cmd, inv.args[:inv.chdirLen]...)
	cmd = append(cmd, "-overlay="+overlayPath)
	if inv.toolexec != nil {
		cmd = append(cmd, "-toolexec="+*inv.toolexec)
	}
	rest := append([]string(nil), inv.args[inv.chdirLen:]...)
	for _, idx := range inv.gotyFiles {
		j := idx - inv.chdirLen
		rest[j] = goName(rest[j])
	}
	return append(cmd, rest...)
}

// fileArgs returns the .gty file arguments as written on the command line.
func (inv *invocation) fileArgs() []string {
	files := make([]string, len(inv.gotyFiles))
	for i, idx := range inv.gotyFiles {
		files[i] = inv.args[idx]
	}
	return files
}

// packages returns the arguments of a command like vet, whose flags may follow
// packages, that name packages or files.
func (inv *invocation) packages() []string {
	var names []string
	for i := inv.chdirLen; i < len(inv.args); i++ {
		a := inv.args[i]
		if a == "--" {
			continue
		}
		if name, _, hasValue, ok := splitFlag(a); !ok {
			names = append(names, a)
		} else if !hasValue && (buildValueFlags[name] || commandValueFlags[inv.sub][name]) {
			i++
		}
	}
	return names
}

// goName maps a .gty file name to the .go name the go command sees. Keeping
// the base name intact preserves the _test, _GOOS and _GOARCH suffixes that
// the go command reads from file names.
func goName(gotyName string) string {
	return strings.TrimSuffix(gotyName, ".gty") + ".go"
}

// splitFlag reports whether a looks like a flag to Go's flag package and, if
// so, returns its name and its "=value" part.
func splitFlag(a string) (name, value string, hasValue, ok bool) {
	if len(a) < 2 || a[0] != '-' || a == "--" {
		return "", "", false, false
	}
	name = a[1:]
	if name[0] == '-' {
		name = name[1:]
	}
	if name, value, hasValue = strings.Cut(name, "="); hasValue {
		return name, value, true, true
	}
	return name, "", false, true
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
