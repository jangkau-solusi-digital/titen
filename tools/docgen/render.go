package main

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/doc"
	"go/doc/comment"
	"go/printer"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	pkgGoDev  = "https://pkg.go.dev"
	marker    = "generated: docgen"
	maxTitled = 3 // names shown in a const/var group heading before "…"
)

// outputComment matches the "// Output:" comment that go test checks, which the Output block already shows.
var outputComment = regexp.MustCompile(`(?i)^[[:space:]]*(unordered )?output:`)

var (
	shellLine = regexp.MustCompile(`^(\$ |(make|go|docker|curl|kubectl|export) |[A-Z][A-Z0-9_]*=)`)
	sqlLine   = regexp.MustCompile(`(?i)^(-- |(select|insert|update|delete|create|alter|with) )`)
	yamlLine  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*:( [^=]|$)`) // "readinessProbe:", never Go's "x := ..."
	tabIndent = regexp.MustCompile(`(?m)^\t`)
)

// renderer turns one package into a Hugo page.
type renderer struct {
	groupOf map[string]string // const/var name -> first name of its group, which carries the anchor
	p       *pkg
	buf     bytes.Buffer
}

// renderPage returns the Markdown page for pg. editBase is the URL prefix of "Edit this page" links; empty
// omits them.
func renderPage(pg page, editBase string) []byte {
	d := pg.Pkg.Doc
	r := &renderer{p: pg.Pkg, groupOf: valueGroups(d)}

	r.frontMatter(pg, editBase)
	fmt.Fprintf(&r.buf, "`import %q` · [pkg.go.dev](%s/%s)\n\n", pg.Pkg.ImportPath, pkgGoDev, pg.Pkg.ImportPath)
	r.markdown(d.Doc, 2)

	r.buf.WriteString("## API\n\n")
	r.values(d.Consts)
	r.values(d.Vars)
	r.funcs("", d.Funcs)
	for _, t := range d.Types {
		r.typ(t)
	}

	r.examples()

	return bytes.TrimRight(r.buf.Bytes(), "\n")
}

func (r *renderer) frontMatter(pg page, editBase string) {
	r.buf.WriteString("---\n")
	fmt.Fprintf(&r.buf, "title: %s\n", strconv.Quote(pg.Title))
	fmt.Fprintf(&r.buf, "linkTitle: %s\n", strconv.Quote(pg.Name))
	fmt.Fprintf(&r.buf, "weight: %d\n", pg.Weight)
	fmt.Fprintf(&r.buf, "description: %s\n", strconv.Quote(r.p.Doc.Synopsis(r.p.Doc.Doc)))
	if editBase != "" && r.p.HasDocFile {
		fmt.Fprintf(&r.buf, "editURL: %s\n", strconv.Quote(editURL(editBase, r.p.Dir)))
	}
	r.buf.WriteString(marker + "\n---\n\n")
}

func (r *renderer) values(vals []*doc.Value) {
	for _, v := range vals {
		names := v.Names
		if len(names) > maxTitled {
			names = append(names[:maxTitled:maxTitled], "…")
		}

		r.heading(v.Decl.Tok.String()+" "+strings.Join(names, ", "), v.Names[0])
		r.code(v.Decl)
		r.markdown(v.Doc, 4)
	}
}

func (r *renderer) funcs(typeName string, fns []*doc.Func) {
	for _, fn := range fns {
		id, title := fn.Name, "func "+fn.Name
		if fn.Decl.Recv != nil {
			id = typeName + "." + fn.Name
			title = "func (" + r.receiver(fn.Decl.Recv.List[0]) + ") " + fn.Name
		}

		r.heading(title, id)
		r.code(fn.Decl)
		r.markdown(fn.Doc, 4)
	}
}

func (r *renderer) typ(t *doc.Type) {
	r.heading("type "+t.Name, t.Name)
	r.code(t.Decl)
	r.markdown(t.Doc, 4)

	r.values(t.Consts)
	r.values(t.Vars)
	r.funcs(t.Name, t.Funcs)
	r.funcs(t.Name, t.Methods)
}

func (r *renderer) examples() {
	exs := collectExamples(r.p.Doc)
	if len(exs) == 0 {
		return
	}

	r.buf.WriteString("## Examples\n\n")
	for _, e := range exs {
		name := exampleName(e)
		r.heading("Example"+name, "example-"+cmp.Or(name, "package"))
		r.markdown(e.Doc, 4)
		r.fence("go", exampleCode(r.p.Fset, e))
		if e.Output != "" {
			r.buf.WriteString("Output:\n\n")
			r.fence("text", strings.TrimRight(e.Output, "\n"))
		}
	}
}

// heading writes an h3 with a Hugo heading ID matching pkg.go.dev's anchor.
func (r *renderer) heading(title, id string) {
	fmt.Fprintf(&r.buf, "### %s {#%s}\n\n", strings.ReplaceAll(title, "*", `\*`), id)
}

func (r *renderer) code(node ast.Node) {
	r.fence("go", r.print(node))
}

func (r *renderer) fence(lang, code string) {
	fmt.Fprintf(&r.buf, "```%s\n%s\n```\n\n", lang, code)
}

// markdown renders a doc comment with its headings at level and [Name] links resolved to this page or
// pkg.go.dev. Code blocks become fenced Go blocks (the printer would indent them, which Hugo can't highlight),
// and a "Deprecated:" paragraph becomes a blockquote.
func (r *renderer) markdown(text string, level int) {
	if strings.TrimSpace(text) == "" {
		return
	}

	pr := r.p.Doc.Printer()
	pr.HeadingLevel = level
	pr.DocLinkURL = r.docLinkURL
	d := r.p.Doc.Parser().Parse(text)

	var prose []comment.Block
	for _, b := range d.Content {
		code, ok := b.(*comment.Code)
		if !ok {
			prose = append(prose, b)
			continue
		}

		r.prose(pr, prose)
		prose = nil
		text := strings.TrimRight(code.Text, "\n")
		r.fence(codeLang(text), text)
	}
	r.prose(pr, prose)
}

// codeLang guesses the language of a doc comment code block, which go/doc doesn't record: package docs also show
// JSON log lines, shell commands, SQL and Kubernetes YAML next to Go.
func codeLang(text string) string {
	first := strings.TrimSpace(text)

	switch {
	case strings.HasPrefix(first, "{") || strings.HasPrefix(first, "["):
		return "json"
	case shellLine.MatchString(first):
		return "sh"
	case sqlLine.MatchString(first):
		return "sql"
	case yamlLine.MatchString(firstLine(first)) && !tabIndent.MatchString(text): // YAML indents with spaces, Go with tabs
		return "yaml"
	default:
		return "go"
	}
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

func (r *renderer) prose(pr *comment.Printer, blocks []comment.Block) {
	if len(blocks) == 0 {
		return
	}

	md := pr.Markdown(&comment.Doc{Content: blocks})
	for line := range strings.Lines(string(md)) {
		if strings.HasPrefix(line, "Deprecated:") {
			r.buf.WriteString("> ")
		}
		r.buf.WriteString(line)
	}
	r.buf.WriteString("\n")
}

func (r *renderer) docLinkURL(link *comment.DocLink) string {
	if link.ImportPath == "" || link.ImportPath == r.p.ImportPath {
		local := *link
		local.ImportPath = ""
		if first, ok := r.groupOf[local.Name]; ok && local.Recv == "" {
			local.Name = first
		}
		return local.DefaultURL("")
	}

	return link.DefaultURL(pkgGoDev)
}

func (r *renderer) receiver(f *ast.Field) string {
	typ := r.print(f.Type)
	if len(f.Names) == 0 {
		return typ
	}

	return f.Names[0].Name + " " + typ
}

func (r *renderer) print(node ast.Node) string {
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&buf, r.p.Fset, node); err != nil {
		return "// " + err.Error()
	}

	return buf.String()
}

func editURL(base, dir string) string {
	if dir == "." {
		return base + "/doc.go"
	}

	return base + "/" + dir + "/doc.go"
}

func valueGroups(d *doc.Package) map[string]string {
	vals := slices.Concat(d.Consts, d.Vars)
	for _, t := range d.Types {
		vals = slices.Concat(vals, t.Consts, t.Vars)
	}

	groupOf := map[string]string{}
	for _, v := range vals {
		for _, name := range v.Names {
			groupOf[name] = v.Names[0]
		}
	}

	return groupOf
}

func collectExamples(d *doc.Package) []*doc.Example {
	exs := slices.Clone(d.Examples)
	for _, fn := range d.Funcs {
		exs = append(exs, fn.Examples...)
	}
	for _, t := range d.Types {
		exs = append(exs, t.Examples...)
		for _, fn := range slices.Concat(t.Funcs, t.Methods) {
			exs = append(exs, fn.Examples...)
		}
	}

	slices.SortFunc(exs, func(a, b *doc.Example) int { return cmp.Compare(exampleName(a), exampleName(b)) })

	return exs
}

// exampleName is the example function's name without the "Example" prefix: "", "New", "Server_Run_tls".
func exampleName(e *doc.Example) string {
	if e.Suffix == "" || strings.HasSuffix(e.Name, "_"+e.Suffix) {
		return e.Name
	}
	if e.Name == "" {
		return "_" + e.Suffix
	}

	return e.Name + "_" + e.Suffix
}

// exampleCode prints an example as the complete program go/doc derives from it (package main, the imports
// with their names, func main), so readers see what to import. Examples that can't stand alone (they use
// unexported test helpers) fall back to the body without its braces, the way pkg.go.dev shows them.
func exampleCode(fset *token.FileSet, e *doc.Example) string {
	if e.Play != nil {
		return printPlay(fset, e.Play)
	}

	var comments []*ast.CommentGroup
	for _, c := range e.Comments {
		if !outputComment.MatchString(c.Text()) {
			comments = append(comments, c)
		}
	}

	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&buf, fset, &printer.CommentedNode{Node: e.Code, Comments: comments}); err != nil {
		return "// " + err.Error()
	}

	code := buf.String()
	if _, ok := e.Code.(*ast.BlockStmt); !ok {
		return code
	}

	lines := strings.Split(code, "\n")
	if len(lines) < 3 {
		return ""
	}
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, "\t")
	}

	return strings.TrimRight(strings.Join(lines[1:len(lines)-1], "\n"), "\n")
}

// printPlay prints a playable example program without its "// Output:" comment, which the Output block shows.
func printPlay(fset *token.FileSet, play *ast.File) string {
	file := *play
	file.Comments = nil
	for _, c := range play.Comments {
		if !outputComment.MatchString(c.Text()) {
			file.Comments = append(file.Comments, c)
		}
	}

	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&buf, fset, &file); err != nil {
		return "// " + err.Error()
	}

	return strings.TrimRight(buf.String(), "\n")
}
