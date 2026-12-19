// Package cover instruments the source files of a package for `go test -cover`
// and `go build -cover`, as go's cover tool does, when some of them are
// translations of .gty files.
//
// go runs its cover tool on the paths of the source files, and the tool reads
// them from disk: it knows nothing of -overlay, where the translations are.
// goty has go run this package instead (see the toolexec mode of package
// driver). Coverage data then names the .gty files and has positions in them,
// not in their translations.
//
// It also does what `go tool cover -func` does, for files in goty.
//
// cover.go, func.go, profile.go, the directories coverage and edit, and
// covcmd.go are copies of cmd/cover, golang.org/x/tools/cover,
// internal/coverage, cmd/internal/edit and cmd/internal/cov/covcmd of Go 1.27.4
// (see LICENSE), without what goty does not need: the modes of cmd/cover that
// instrument a single file or print HTML, and the code that reads coverage
// data. Every other change goty makes to them carries a
// "goty:" comment or follows from the globals of cmd/cover being fields of
// Package here.
package cover

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/MARCROCK22/goty/internal/cover/coverage"
	"github.com/MARCROCK22/goty/internal/cover/coverage/encodemeta"
)

// A Source is a source file to instrument.
type Source struct {
	// Name is the path of the file, as coverage data should have it.
	Name string
	// LineName is the path the compiler should report for the file. It is
	// Name, except for a file that comes from an overlay.
	LineName string
	// Content is the source, in Go or in goty.
	Content []byte
	// Translation is the Go code for Content, if it is in goty.
	Translation *Translation
}

// A Translation is the Go code for a file in goty, which is what Main
// instruments. The coverage data is about the source.
type Translation struct {
	Content []byte
	// Insertions returns the offsets in Content where to write what goes
	// before an offset of the source. It can be what follows "{", ":" or
	// "else", the start of a statement after them or after another one, or
	// the end of something. For an if expression outside functions, it is the
	// beginning of the function that stands for it.
	Insertions func(offset int) []int
	// Broken is set if Content is there only for the errors it has. It is not
	// instrumented.
	Broken bool
}

// ReadSource returns the .go file called name on disk.
func ReadSource(name string) (*Source, error) {
	content, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &Source{Name: name, LineName: name, Content: content}, nil
}

// Main runs the cover tool with args, the arguments go gives it to instrument
// a package: -pkgcfg, -mode, -var, -outfilelist and the source files, which it
// gets from source.
func Main(args []string, source func(name string) (*Source, error)) error {
	p := &Package{seenPos2: map[pos2]bool{}}
	flags := flag.NewFlagSet("cover", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&p.mode, "mode", "", "")
	flags.StringVar(&p.varVar, "var", "GoCover", "")
	pkgcfg := flags.String("pkgcfg", "", "")
	outfilelist := flags.String("outfilelist", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *pkgcfg == "" || flags.NArg() == 0 {
		return errors.New("goty's cover tool only instruments the files of a package")
	}

	switch p.mode {
	case "set":
		p.counterStmt = setCounterStmt
		p.cmode = coverage.CtrModeSet
	case "count":
		p.counterStmt = incCounterStmt
		p.cmode = coverage.CtrModeCount
	case "atomic":
		p.counterStmt = atomicCounterStmt
		p.cmode = coverage.CtrModeAtomic
	case "regonly":
		p.cmode = coverage.CtrModeRegOnly
	case "testmain":
		p.cmode = coverage.CtrModeTestMain
	default:
		return fmt.Errorf("unknown -mode %v", p.mode)
	}
	if err := p.readConfig(*pkgcfg); err != nil {
		return err
	}
	// The first output file is for the counter and meta-data variables.
	outputs, err := readOutFileList(*outfilelist)
	if err != nil {
		return err
	}
	if len(outputs)-1 != flags.NArg() {
		return fmt.Errorf("number of output files (%d) not equal to number of input files (%d)", len(outputs)-1, flags.NArg())
	}

	p.mdb, err = encodemeta.NewCoverageMetaDataBuilder(p.config.PkgPath, p.config.PkgName, p.config.ModulePath)
	if err != nil {
		return fmt.Errorf("creating coverage meta-data builder: %v", err)
	}
	if err := p.annotate(flags.Args(), outputs[1:], source); err != nil {
		return err
	}
	var vars strings.Builder
	if err := p.emitMetaData(&vars); err != nil {
		return err
	}
	return os.WriteFile(outputs[0], []byte(vars.String()), 0666)
}

func readOutFileList(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("error reading -outfilelist file %q: %v", path, err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n"), nil
}

func (p *Package) readConfig(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("error reading pkgconfig file %q: %v", path, err)
	}
	if err := json.Unmarshal(data, &p.config); err != nil {
		return fmt.Errorf("error reading pkgconfig file %q: %v", path, err)
	}
	switch p.config.Granularity {
	case "perblock":
		p.cgran = coverage.CtrGranularityPerBlock
	case "perfunc":
		p.cgran = coverage.CtrGranularityPerFunc
	default:
		return fmt.Errorf(`%s: pkgconfig requires perblock/perfunc value`, path)
	}
	return nil
}
