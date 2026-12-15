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

// removeGenerated deletes the .md files under out whose front matter carries the docgen marker, then the
// directories that left empty. Hand-written pages stay. A missing out directory is not an error.
func removeGenerated(out string) error {
	root, err := os.OpenRoot(out)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("clean %s: %w", out, err)
	}
	defer func() { _ = root.Close() }()

	var dirs []string
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			dirs = append(dirs, p)
			return nil
		case path.Ext(p) != ".md":
			return nil
		}

		generated, err := isGenerated(root, p)
		if err != nil || !generated {
			return err
		}

		return root.Remove(p)
	})
	if err != nil {
		return fmt.Errorf("clean %s: %w", out, err)
	}

	slices.Reverse(dirs) // children before parents
	for _, dir := range dirs[:len(dirs)-1] {
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return fmt.Errorf("clean %s: %w", out, err)
		}
		if len(entries) == 0 {
			if err := root.Remove(dir); err != nil {
				return fmt.Errorf("clean %s: %w", out, err)
			}
		}
	}

	return nil
}

// writeFiles writes each file (path relative to out, slash-separated) under out.
func writeFiles(out string, files map[string][]byte) error {
	for name, data := range files {
		p := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
		if err := os.WriteFile(p, append(data, '\n'), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}

	return nil
}

// isGenerated reports whether the file's front matter (between the leading --- lines) holds the marker.
func isGenerated(root *os.Root, file string) (bool, error) {
	f, err := root.Open(file)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return false, sc.Err()
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "---" {
			return false, nil
		}
		if line == marker {
			return true, nil
		}
	}

	return false, sc.Err()
}
