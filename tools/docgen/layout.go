package main

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

const coreArea = "core"

// knownAreas fixes the sidebar order and titles; any other area follows them, alphabetically.
var knownAreas = []struct{ name, title string }{
	{coreArea, "Core"},
	{"http", "HTTP"},
	{"grpc", "gRPC"},
	{"db", "Databases"},
	{"queue", "Queues"},
	{"resilience", "Resilience"},
}

// page is where one package lands in the site.
type page struct {
	Pkg    *pkg
	Area   string // first directory under -out
	Name   string // file name without .md, also the sidebar label
	Title  string // import path relative to the root module ("http/server"), or the root package name
	Weight int
	Root   bool // the root module's own package
}

// area is one sidebar section and its packages, in sidebar order.
type area struct {
	Name   string
	Title  string
	Pages  []page
	Weight int
}

// layout groups packages into areas. Single-segment packages of the root module (log, errs, titentest) and the
// root package itself go to core; everything else goes to the area named by its first path segment.
func layout(rootModule string, pkgs []*pkg) []area {
	byArea := map[string][]page{}
	for _, p := range pkgs {
		pg := place(rootModule, p)
		byArea[pg.Area] = append(byArea[pg.Area], pg)
	}

	areas := make([]area, 0, len(byArea))
	for name, pages := range byArea {
		slices.SortFunc(pages, func(a, b page) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name))
		})
		for i := range pages {
			pages[i].Weight = i + 1
		}
		areas = append(areas, area{Name: name, Title: areaTitle(name), Pages: pages})
	}

	slices.SortFunc(areas, func(a, b area) int {
		return cmp.Or(cmp.Compare(areaRank(a.Name), areaRank(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	for i := range areas {
		areas[i].Weight = i + 1
	}

	return areas
}

func place(rootModule string, p *pkg) page {
	if p.ImportPath == rootModule {
		name := path.Base(rootModule)
		return page{Pkg: p, Area: coreArea, Name: name, Title: name, Root: true}
	}

	rel := strings.TrimPrefix(p.ImportPath, rootModule+"/")
	first, rest, nested := strings.Cut(rel, "/")
	if !nested {
		return page{Pkg: p, Area: coreArea, Name: first, Title: rel}
	}

	return page{Pkg: p, Area: first, Name: strings.ReplaceAll(rest, "/", "-"), Title: rel}
}

// rank puts the root package first in core.
func rank(pg page) int {
	if pg.Root {
		return 0
	}

	return 1
}

func areaRank(name string) int {
	for i, a := range knownAreas {
		if a.name == name {
			return i
		}
	}

	return len(knownAreas)
}

func areaTitle(name string) string {
	for _, a := range knownAreas {
		if a.name == name {
			return a.title
		}
	}

	return strings.ToUpper(name[:1]) + name[1:]
}
