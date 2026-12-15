package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// pkg is one parsed public package.
type pkg struct {
	Doc        *doc.Package
	Fset       *token.FileSet
	ImportPath string
	Dir        string // slash-separated, relative to the workspace root
	HasDocFile bool   // the directory has a doc.go
}

// loadPackage parses the package in root/dir. It returns nil without an error when the directory holds no
// importable package: no non-test Go files, or package main.
func loadPackage(root, dir, importPath string) (*pkg, error) {
	abs := filepath.Join(root, filepath.FromSlash(dir))
	names, err := goFiles(abs)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	var files []*ast.File
	hasSource, hasDocFile := false, false
	for _, name := range names {
		f, err := parser.ParseFile(fset, filepath.Join(abs, name), nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", dir, err)
		}

		files = append(files, f)
		if !strings.HasSuffix(name, "_test.go") {
			hasSource = true
			hasDocFile = hasDocFile || name == "doc.go"
		}
	}
	if !hasSource || isMain(files) {
		return nil, nil //nolint:nilnil // nil package means "nothing to document", not a failure
	}

	d, err := doc.NewFromFiles(fset, files, importPath)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", dir, err)
	}

	return &pkg{Doc: d, Fset: fset, ImportPath: importPath, Dir: dir, HasDocFile: hasDocFile}, nil
}

// goFiles lists the Go files in dir that a linux/amd64 build would compile, so files split by build
// constraints (process_linux.go, process_other.go) don't document the same function twice.
func goFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}

	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "linux", "amd64", false

	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}

		ok, err := ctx.MatchFile(dir, e.Name())
		if err != nil {
			return nil, fmt.Errorf("match %s: %w", e.Name(), err)
		}
		if ok {
			names = append(names, e.Name())
		}
	}

	return names, nil
}

func isMain(files []*ast.File) bool {
	for _, f := range files {
		if f.Name.Name == "main" {
			return true
		}
	}

	return false
}
