package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func setupRenderTest(t *testing.T) page {
	t.Helper()

	p, err := loadPackage("testdata/ws", ".", "example.com/ws")
	assert.NoError(t, err)

	return page{Pkg: p, Area: "core", Name: "ws", Title: "ws", Weight: 1, Root: true}
}

func TestRenderPage(t *testing.T) {
	t.Parallel()

	type args struct {
		editBase string
	}
	tests := []struct {
		name        string
		args        args
		wantParts   []string
		wantMissing []string
	}{
		{
			name: "given a package when rendered then front matter, docs, API and examples are written",
			args: args{editBase: "https://example.com/edit/main"},
			wantParts: []string{
				"---\ntitle: \"ws\"\nlinkTitle: \"ws\"\nweight: 1\ndescription: \"Package ws is a fixture workspace for docgen.\"\n" +
					"editURL: \"https://example.com/edit/main/doc.go\"\ngenerated: docgen\n---\n\n",
				"`import \"example.com/ws\"` · [pkg.go.dev](https://pkg.go.dev/example.com/ws)",
				"## Quick start {#hdr-Quick_start}",
				"Call [Run](#Run) with a [Limit](#Max):",
				"```go\nws.Run(ws.Limit)\n```",
				"See [log.Info](https://pkg.go.dev/example.com/ws/log#Info) for logging.",
				"## API\n\n### const Max, Limit {#Max}\n\n```go\nconst (\n\tMax   = 10\n\tLimit = 5\n)\n```\n\nLimits.",
				"### func Old {#Old}\n\n```go\nfunc Old()\n```\n\nOld is the previous Run.\n\n> Deprecated: use Run.",
				"### type Server {#Server}\n\n```go\ntype Server struct {\n\t// Addr is the listen address.\n\tAddr string\n\t// contains filtered or unexported fields\n}\n```",
				"### func NewServer {#NewServer}",
				"### func (s \\*Server) Start {#Server.Start}\n\n```go\nfunc (s *Server) Start() error\n```",
				"## Examples\n\n### ExampleNewServer {#example-NewServer}\n\n```go\n_ = newTestServer().Start()\n```",
				"### ExampleRun {#example-Run}\n\nRun doubles nothing.\n\n```go\npackage main\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/ws\"\n)\n\nfunc main() {\n\tfmt.Println(ws.Run(2))\n}\n```\n\nOutput:\n\n```text\n2\n```",
				"### ExampleServer_Start {#example-Server_Start}",
			},
			wantMissing: []string{"OnlyWindows", "// Output", "port int", "log.Info(\"run\")"},
		},
		{
			name:        "given no edit base when rendered then editURL is omitted",
			wantMissing: []string{"editURL"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pg := setupRenderTest(t)

			got := string(renderPage(pg, tt.args.editBase))

			for _, part := range tt.wantParts {
				assert.Contains(t, got, part)
			}
			for _, part := range tt.wantMissing {
				assert.NotContains(t, got, part)
			}
		})
	}
}

func TestRenderAreaIndex(t *testing.T) {
	t.Parallel()

	type args struct {
		subtitleDoc string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given an area when rendered then each package becomes a card with its synopsis",
			args: args{subtitleDoc: "Package ws serves `things`."},
			want: "---\ntitle: \"Core\"\nweight: 1\ngenerated: docgen\n---\n\n{{< cards >}}\n" +
				"  {{< card link=\"ws\" title=\"ws\" subtitle=`Package ws serves 'things'.` >}}\n{{< /cards >}}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pg := setupRenderTest(t)
			pg.Pkg.Doc.Doc = tt.args.subtitleDoc

			got := renderAreaIndex(area{Name: "core", Title: "Core", Weight: 1, Pages: []page{pg}})

			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestCodeLang(t *testing.T) {
	t.Parallel()

	type args struct {
		text string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a JSON object when guessed then json", args: args{text: "{\n  \"level\": \"info\"\n}"}, want: "json"},
		{name: "given a make command when guessed then sh", args: args{text: "make test PKG=./..."}, want: "sh"},
		{name: "given an env assignment when guessed then sh", args: args{text: "OTEL_EXPORTER_OTLP_ENDPOINT=http://x go run ."}, want: "sh"},
		{name: "given a named query when guessed then sql", args: args{text: "-- name: Order/Get\nSELECT 1"}, want: "sql"},
		{name: "given a Kubernetes probe when guessed then yaml", args: args{text: "readinessProbe:\n  grpc:\n    port: 50051"}, want: "yaml"},
		{name: "given Go code when guessed then go", args: args{text: "tel, err := titen.Setup(ctx)"}, want: "go"},
		{name: "given a Go label when guessed then go", args: args{text: "loop:\n\tfor {"}, want: "go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, codeLang(tt.args.text))
		})
	}
}
