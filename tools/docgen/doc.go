// Docgen writes the Hugo pages of the package reference from the doc comments in each package's doc.go, so the
// docs site never carries a hand-written copy that drifts from the code.
//
// # Quick start
//
// From the repository root:
//
//	make go ARGS="run ./tools/docgen -out docs/content/docs/packages"
//
// # Flags
//
//   - -root: workspace root holding go.work (default ".").
//   - -out: directory for the pages (default docs/content/docs/packages).
//   - -edit-url: prefix of each page's editURL front matter, which points Hextra's "Edit this page" link at the
//     package's doc.go (default https://github.com/jangkau-solusi-digital/titen/edit/main; empty omits it).
//
// # What gets documented
//
// Every module listed in go.work, and every package in it that users can import. Directories named internal,
// examples, test, tools, mocks, testdata or vendor are skipped, as are package main, directories without
// non-test Go files and nested modules (they are documented from their own go.work entry). Files are selected as
// a linux/amd64 build would select them.
//
// # Layout
//
// The root package and the root module's single-segment packages (log, errs, group, titentest) go to core/;
// every other package goes to the area named by its first path segment (http/server.md, db/pgx.md). Each area
// and the output directory get an _index.md listing their contents. Areas are ordered core, http, grpc, db,
// queue, resilience, then any other alphabetically; inside an area the root package comes first, then the rest
// alphabetically.
//
// A page holds the import path, the package doc, an API section (constants, variables, functions, then each type
// with its constructors and methods) whose headings carry pkg.go.dev's anchors ({#Name}, {#Type.Method}), and the
// examples with their output.
//
// # Regenerating
//
// Every page written carries "generated: docgen" in its front matter. Each run first deletes the files under -out
// that carry it, so renamed or removed packages leave nothing behind, and hand-written pages are never touched.
// Output is sorted and has no timestamps, so an unchanged tree regenerates byte for byte.
//
// # Gotchas
//
//   - A const or var group gets one heading anchored at its first name; [Name] links to the other names in the
//     group land on the page but not on the group.
//   - Links to other packages ([pkg.Name]) go to pkg.go.dev, not to the generated page.
package main
