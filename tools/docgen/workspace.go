package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// skippedDirs are path segments whose packages users never import.
var skippedDirs = []string{"internal", "examples", "test", "tools", "mocks", "testdata", "vendor"}

// module is one `use` entry of go.work.
type module struct {
	Dir  string // slash-separated, relative to the workspace root ("." for the root module)
	Path string // module path from go.mod
}

// readWorkspace returns the modules listed in root/go.work, in file order.
func readWorkspace(root string) ([]module, error) {
	dirs, err := workUses(filepath.Join(root, "go.work"))
	if err != nil {
		return nil, err
	}

	mods := make([]module, 0, len(dirs))
	for _, dir := range dirs {
		modPath, err := modulePath(filepath.Join(root, filepath.FromSlash(dir), "go.mod"))
		if err != nil {
			return nil, err
		}
		mods = append(mods, module{Dir: dir, Path: modPath})
	}

	return mods, nil
}

// packageDirs walks a module and returns the directories (relative to root, slash-separated) that may hold
// public packages, skipping nested modules and the directories in skippedDirs.
func packageDirs(root string, m module) ([]string, error) {
	if isSkipped(m.Dir) {
		return nil, nil
	}

	modRoot := filepath.Join(root, filepath.FromSlash(m.Dir))
	var dirs []string
	err := filepath.WalkDir(modRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if p != modRoot && (isSkipped(rel) || isModule(p)) {
			return filepath.SkipDir
		}

		dirs = append(dirs, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", m.Dir, err)
	}

	return dirs, nil
}

// importPath maps a package directory to its import path within module m.
func importPath(m module, dir string) string {
	if dir == m.Dir {
		return m.Path
	}
	if m.Dir == "." {
		return m.Path + "/" + dir
	}

	return m.Path + "/" + strings.TrimPrefix(dir, m.Dir+"/")
}

func workUses(file string) ([]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("read go.work: %w", err)
	}
	defer func() { _ = f.Close() }()

	var dirs []string
	inBlock := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "//")
		line = strings.TrimSpace(line)

		switch {
		case line == "use (":
			inBlock = true
		case inBlock && line == ")":
			inBlock = false
		case inBlock && line != "":
			dirs = append(dirs, path.Clean(unquote(line)))
		case strings.HasPrefix(line, "use "):
			dirs = append(dirs, path.Clean(unquote(strings.TrimPrefix(line, "use "))))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read go.work: %w", err)
	}
	if len(dirs) == 0 {
		return nil, errors.New("go.work lists no modules")
	}

	return dirs, nil
}

func modulePath(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}

	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return unquote(rest), nil
		}
	}

	return "", fmt.Errorf("%s: no module line", file)
}

func isSkipped(dir string) bool {
	for seg := range strings.SplitSeq(dir, "/") {
		if slices.Contains(skippedDirs, seg) || (seg != "." && (strings.HasPrefix(seg, ".") || strings.HasPrefix(seg, "_"))) {
			return true
		}
	}

	return false
}

func isModule(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil
}

func unquote(s string) string {
	return strings.Trim(strings.TrimSpace(s), "\"`")
}
