// Package gofmt formats goty and Go files as gofmt does: it is the part of
// cmd/gofmt of Go 1.27.5 (see LICENSE) that `goty fmt` needs, on goty's own
// parser and printer. On Go code its output is gofmt's, byte for byte.
//
// rewrite.go and simplify.go are copies of the files of the same names, with
// goty's changes marked as the fork in internal/syntax marks them; readFile,
// writeFile and backupFile come from gofmt.go.
package gofmt

import (
	"bytes"
	"errors"
	"fmt"
	goparser "go/parser"
	goscanner "go/scanner"
	"go/token"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/diff"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// Options are gofmt's flags.
type Options struct {
	List      bool   // -l: print the names of the files whose format changes
	Write     bool   // -w: write the result to the file
	Diff      bool   // -d: print the changes as diffs
	AllErrors bool   // -e: report all errors, not just the first 10 on different lines
	Simplify  bool   // -s: simplify the code
	Rewrite   string // -r: a rewrite rule, 'pattern -> replacement'
}

// Args returns the options as command-line arguments.
func (o *Options) Args() []string {
	var args []string
	for _, f := range []struct {
		set  bool
		name string
	}{{o.List, "-l"}, {o.Write, "-w"}, {o.Diff, "-d"}, {o.AllErrors, "-e"}, {o.Simplify, "-s"}} {
		if f.set {
			args = append(args, f.name)
		}
	}
	if o.Rewrite != "" {
		args = append(args, "-r", "'"+o.Rewrite+"'")
	}
	return args
}

// Stdin is the file name that stands for the standard input.
const Stdin = "-"

// stdinName is the name of the standard input in the errors.
const stdinName = "<standard input>"

// A Formatter formats files as its options say. With none of List, Write and
// Diff it prints the formatted source.
type Formatter struct {
	// Types returns src, the contents of a file that is not the standard input,
	// with the types that goty infers and it does not say. It may be nil.
	Types func(filename string, src []byte) []byte

	opts    Options
	rewrite func(*token.FileSet, *ast.File) (*ast.File, error) // nil without -r
}

// New returns a formatter. It fails if the rewrite rule is not valid.
func New(opts Options) (*Formatter, error) {
	f := &Formatter{opts: opts}
	if opts.Rewrite != "" {
		var err error
		if f.rewrite, err = parseRewrite(opts.Rewrite); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// Status says how a run went.
type Status struct {
	Failed  bool // some file could not be read, parsed or written
	Differs bool // with Diff: the format of some file changes
}

// errDiffers is process's result for a file whose diff it printed.
var errDiffers = errors.New("formatting differs from gofmt's")

// Run formats files, several at once, and prints what they give in order.
// Stdin among them stands for stdin.
func (f *Formatter) Run(files []string, stdin io.Reader, stdout, stderr io.Writer) Status {
	type result struct {
		out, warnings bytes.Buffer
		err           error
	}
	results := make([]chan *result, len(files))
	for i := range results {
		results[i] = make(chan *result, 1)
	}
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	go func() {
		for i, name := range files {
			slots <- struct{}{}
			go func() {
				defer func() { <-slots }()
				r := new(result)
				r.err = f.process(name, stdin, &r.out, &r.warnings)
				results[i] <- r
			}()
		}
	}()

	var st Status
	for _, c := range results {
		r := <-c
		stdout.Write(r.out.Bytes())
		stderr.Write(r.warnings.Bytes())
		switch {
		case r.err == errDiffers:
			st.Differs = true
		case r.err != nil:
			scanner.PrintError(stderr, r.err)
			st.Failed = true
		}
	}
	return st
}

// process formats one file.
func (f *Formatter) process(filename string, stdin io.Reader, out, warnings io.Writer) error {
	var (
		info fs.FileInfo // nil for stdin
		in   io.Reader
		err  error
	)
	if filename == Stdin {
		if f.opts.Write {
			return errors.New("error: cannot use -w with standard input")
		}
		filename, in = stdinName, stdin
	} else if info, err = os.Lstat(filename); err != nil {
		return err
	}
	src, err := readFile(filename, info, in)
	if err != nil {
		return err
	}
	text := src
	if f.Types != nil && info != nil {
		text = f.Types(filename, src)
	}
	// Like gofmt, accept a fragment of a program on stdin only.
	res, warning, err := f.format(filename, text, info == nil)
	if err != nil {
		return err
	}
	if warning != "" {
		fmt.Fprintf(warnings, "warning: %s\n", warning)
	}

	if !bytes.Equal(src, res) {
		if f.opts.List {
			fmt.Fprintln(out, filename)
		}
		if f.opts.Write {
			if err := writeFile(filename, src, res, info.Mode().Perm()); err != nil {
				return err
			}
		}
		if f.opts.Diff {
			name := filepath.ToSlash(filename)
			out.Write(diff.Diff(name+".orig", src, name, res))
			return errDiffers
		}
	}
	if !f.opts.List && !f.opts.Write && !f.opts.Diff {
		out.Write(res)
	}
	return nil
}

// format returns the formatted source.
func (f *Formatter) format(filename string, src []byte, fragmentOk bool) (res []byte, warning string, err error) {
	var file *format.File
	var goErr error
	if filename == stdinName {
		// It has no name. If it is Go, where goty's keywords are names, it is what gofmt
		// writes, also with them: assert(x) is a call there.
		var goFile *format.File
		if goFile, goErr = format.Parse(stdinName+".go", src, fragmentOk, f.opts.AllErrors); goErr == nil && !goFile.AST.Goty {
			file = goFile
		}
	}
	if file == nil {
		file, err = format.Parse(filename, src, fragmentOk, f.opts.AllErrors)
		if err != nil && goErr != nil && further(goErr, err) {
			err = asStdin(goErr) // Go that has an error: those of gofmt
		}
	}
	if strings.HasSuffix(filename, ".go") && (err != nil || file.AST.Goty) {
		// goty's syntax is only for .gty files.
		err = f.goErrors(filename, src)
	}
	if err != nil {
		return nil, "", err
	}
	if f.rewrite != nil {
		if file.Complete() {
			if file.AST, err = f.rewrite(file.Fset, file.AST); err != nil {
				return nil, "", fmt.Errorf("%s: %v", filename, err)
			}
		} else {
			warning = "rewrite ignored for incomplete programs"
		}
	}
	file.SetEnumTypes()
	ast.SortImports(file.Fset, file.AST)
	if f.opts.Simplify {
		simplify(file.AST)
	}
	res, err = file.Bytes()
	return res, warning, err
}

// further reports whether the first error of a is after that of b.
func further(a, b error) bool {
	la, okA := a.(scanner.ErrorList)
	lb, okB := b.(scanner.ErrorList)
	if !okA || !okB || len(la) == 0 || len(lb) == 0 {
		return false
	}
	pa, pb := la[0].Pos, lb[0].Pos
	return pa.Line > pb.Line || pa.Line == pb.Line && pa.Column > pb.Column
}

// asStdin returns err, the errors of the standard input read as Go, with the name of
// the standard input.
func asStdin(err error) error {
	list, ok := err.(scanner.ErrorList)
	if !ok {
		return err
	}
	var errs scanner.ErrorList
	for _, e := range list {
		pos := e.Pos
		if pos.Filename == stdinName+".go" {
			pos.Filename = stdinName
		}
		errs.Add(pos, e.Msg)
	}
	return errs
}

// goErrors returns the errors of go's parser in src.
func (f *Formatter) goErrors(filename string, src []byte) error {
	mode := goparser.SkipObjectResolution
	if f.opts.AllErrors {
		mode |= goparser.AllErrors
	}
	_, err := goparser.ParseFile(token.NewFileSet(), filename, src, mode)
	if list, ok := err.(goscanner.ErrorList); ok {
		var errs scanner.ErrorList
		for _, e := range list {
			errs.Add(e.Pos, e.Msg)
		}
		return errs
	}
	return err
}

// readFile reads the contents of filename, described by info.
// If in is non-nil, readFile reads directly from it.
func readFile(filename string, info fs.FileInfo, in io.Reader) ([]byte, error) {
	if in == nil {
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	if info == nil || !info.Mode().IsRegular() {
		return io.ReadAll(in)
	}

	// We try to read size+1 bytes so that we can detect modifications: if we
	// read more than size bytes, then the file was modified concurrently.
	// (If that happens, we could, say, append to src to finish the read, or
	// proceed with a truncated buffer — but the fact that it changed at all
	// indicates a possible race with someone editing the file, so we prefer to
	// stop to avoid corrupting it.)
	size := int(info.Size())
	src := make([]byte, size+1)
	n, err := io.ReadFull(in, src)
	switch err {
	case nil, io.EOF, io.ErrUnexpectedEOF:
		// io.ReadFull returns io.EOF (for an empty file) or io.ErrUnexpectedEOF
		// (for a non-empty file) if the file was changed unexpectedly. Continue
		// with comparing file sizes in those cases.
	default:
		return nil, err
	}
	if n < size {
		return nil, fmt.Errorf("error: size of %s changed during reading (from %d to %d bytes)", filename, size, n)
	} else if n > size {
		return nil, fmt.Errorf("error: size of %s changed during reading (from %d to >=%d bytes)", filename, size, len(src))
	}
	return src[:n], nil
}

// writeFile updates a file with the new formatted data.
func writeFile(filename string, orig, formatted []byte, perm fs.FileMode) error {
	// Make a temporary backup file before rewriting the original file.
	bakname, err := backupFile(filename, orig, perm)
	if err != nil {
		return err
	}

	fout, err := os.OpenFile(filename, os.O_WRONLY, perm)
	if err != nil {
		// We couldn't even open the file, so it should
		// not have changed.
		os.Remove(bakname)
		return err
	}
	defer fout.Close() // for error paths

	restoreFail := func(err error) {
		fmt.Fprintf(os.Stderr, "goty fmt: %s: error restoring file to original: %v; backup in %s\n", filename, err, bakname)
	}

	n, err := fout.Write(formatted)
	if err == nil {
		err = fout.Truncate(int64(n))
	}

	if err != nil {
		// Rewriting the file failed.

		if n == 0 {
			// Original file unchanged.
			os.Remove(bakname)
			return err
		}

		// Try to restore the original contents.

		no, erro := fout.WriteAt(orig, 0)
		if erro != nil {
			// That failed too.
			restoreFail(erro)
			return err
		}

		if no < n {
			// Original file is shorter. Truncate.
			if erro = fout.Truncate(int64(no)); erro != nil {
				restoreFail(erro)
				return err
			}
		}

		if erro := fout.Close(); erro != nil {
			restoreFail(erro)
			return err
		}

		// Original contents restored.
		os.Remove(bakname)
		return err
	}

	if err := fout.Close(); err != nil {
		restoreFail(err)
		return err
	}

	// File updated.
	os.Remove(bakname)
	return nil
}

// backupFile writes data to a new file named filename<number> with permissions perm,
// with <number> randomly chosen such that the file name is unique. backupFile returns
// the chosen file name.
func backupFile(filename string, data []byte, perm fs.FileMode) (string, error) {
	dir, base := filepath.Split(filename)
	var (
		bakname string
		f       *os.File
	)
	for {
		bakname = filepath.Join(dir, base+"."+strconv.Itoa(rand.Int()))
		var err error
		f, err = os.OpenFile(bakname, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return "", err
		}
	}

	// write data to backup file
	_, err := f.Write(data)
	if err1 := f.Close(); err == nil {
		err = err1
	}

	return bakname, err
}
