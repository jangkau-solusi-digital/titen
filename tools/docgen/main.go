package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
)

const defaultEditBase = "https://github.com/jangkau-solusi-digital/titen/edit/main"

// config holds the command-line flags.
type config struct {
	Root     string // workspace root holding go.work
	Out      string // output directory for the generated pages
	EditBase string // prefix of each page's editURL; empty omits it
}

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "docgen:", err)
		}
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}

	files, err := generate(cfg)
	if err != nil {
		return err
	}

	if err := removeGenerated(cfg.Out); err != nil {
		return err
	}

	return writeFiles(cfg.Out, files)
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("docgen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.Root, "root", ".", "workspace root holding go.work")
	fs.StringVar(&cfg.Out, "out", "docs/content/docs/packages", "directory to write the Hugo pages to")
	fs.StringVar(&cfg.EditBase, "edit-url", defaultEditBase, "URL prefix of each page's editURL (empty omits it)")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	return cfg, nil
}

// generate loads every public package in the workspace and returns the pages to write, keyed by their path
// relative to the output directory.
func generate(cfg config) (map[string][]byte, error) {
	mods, err := readWorkspace(cfg.Root)
	if err != nil {
		return nil, err
	}

	pkgs, err := loadPackages(cfg.Root, mods)
	if err != nil {
		return nil, err
	}
	if len(pkgs) == 0 {
		return nil, errors.New("no public packages found")
	}

	areas := layout(rootModule(mods), pkgs)
	files := map[string][]byte{"_index.md": renderRootIndex(areas)}
	for _, a := range areas {
		files[path.Join(a.Name, "_index.md")] = renderAreaIndex(a)
		for _, pg := range a.Pages {
			files[path.Join(a.Name, pg.Name+".md")] = renderPage(pg, cfg.EditBase)
		}
	}

	return files, nil
}

func loadPackages(root string, mods []module) ([]*pkg, error) {
	var pkgs []*pkg
	for _, m := range mods {
		dirs, err := packageDirs(root, m)
		if err != nil {
			return nil, err
		}

		for _, dir := range dirs {
			p, err := loadPackage(root, dir, importPath(m, dir))
			if err != nil {
				return nil, err
			}
			if p != nil {
				pkgs = append(pkgs, p)
			}
		}
	}

	return pkgs, nil
}

// rootModule is the module at the workspace root, or the first one listed when the root has none.
func rootModule(mods []module) string {
	for _, m := range mods {
		if m.Dir == "." {
			return m.Path
		}
	}

	return mods[0].Path
}
