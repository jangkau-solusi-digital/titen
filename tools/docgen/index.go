package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// rootIndexWeight places the packages section after the hand-written Introduction, Getting started, Guides
// and Operations sections.
const rootIndexWeight = 5

// renderRootIndex returns the _index.md of the output directory: one card per area.
func renderRootIndex(areas []area) []byte {
	var buf bytes.Buffer
	indexFrontMatter(&buf, "Packages", rootIndexWeight)
	buf.WriteString("Reference for every public package, generated from its Go doc comments.\n\n{{< cards >}}\n")
	for _, a := range areas {
		names := make([]string, 0, len(a.Pages))
		for _, pg := range a.Pages {
			names = append(names, pg.Title)
		}
		card(&buf, a.Name, a.Title, strings.Join(names, ", "))
	}
	buf.WriteString("{{< /cards >}}")

	return buf.Bytes()
}

// renderAreaIndex returns an area's _index.md: one card per package with its synopsis.
func renderAreaIndex(a area) []byte {
	var buf bytes.Buffer
	indexFrontMatter(&buf, a.Title, a.Weight)
	buf.WriteString("{{< cards >}}\n")
	for _, pg := range a.Pages {
		card(&buf, pg.Name, pg.Title, pg.Pkg.Doc.Synopsis(pg.Pkg.Doc.Doc))
	}
	buf.WriteString("{{< /cards >}}")

	return buf.Bytes()
}

func indexFrontMatter(buf *bytes.Buffer, title string, weight int) {
	fmt.Fprintf(buf, "---\ntitle: %s\nweight: %d\n%s\n---\n\n", strconv.Quote(title), weight, marker)
}

// card writes a Hextra card. Shortcode parameters are raw strings, which can't hold a backtick.
func card(buf *bytes.Buffer, link, title, subtitle string) {
	fmt.Fprintf(buf, "  {{< card link=%q title=%q subtitle=`%s` >}}\n",
		link, title, strings.ReplaceAll(subtitle, "`", "'"))
}
