// Copyright 2011 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package importer reads the export data that the gc compiler writes, into the
// packages of goty's fork of go/types: it is go/internal/gcimporter of Go
// 1.27.5 without the parts that look for the files.
package importer

import (
	"bufio"
	"fmt"
	"go/token"
	"io"

	"github.com/MARCROCK22/goty/internal/syntax/importer/pkgbits"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// goty: Import reads from r; the original finds the file from the path.

// Import reads the export data of the package called path from r, adds the
// package to the packages map, and returns it. The map must hold all the
// packages already imported.
func Import(fset *token.FileSet, packages map[string]*types.Package, path string, r io.Reader) (pkg *types.Package, err error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	// No need to re-import if the package was imported completely before.
	if pkg = packages[path]; pkg != nil && pkg.Complete() {
		return pkg, nil
	}
	data, err := ReadUnified(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("import %q: %v", path, err)
	}
	input := pkgbits.NewPkgDecoder(path, string(data))
	return readUnifiedPackage(fset, nil, packages, input), nil
}
