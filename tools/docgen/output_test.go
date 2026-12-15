package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func setupOutputTest(t *testing.T, files map[string]string) string {
	t.Helper()

	out := t.TempDir()
	for name, content := range files {
		p := filepath.Join(out, filepath.FromSlash(name))
		assert.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		assert.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}

	return out
}

func TestRemoveGenerated(t *testing.T) {
	t.Parallel()

	const generated = "---\ntitle: x\ngenerated: docgen\n---\n\nbody\n"
	type args struct {
		files map[string]string
	}
	tests := []struct {
		name    string
		args    args
		want    []string
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "given generated and hand-written pages when cleaned then only the generated ones and empty dirs go",
			args: args{files: map[string]string{
				"_index.md":       generated,
				"http/server.md":  generated,
				"http/_index.md":  generated,
				"core/guide.md":   "---\ntitle: guide\n---\n\ngenerated: docgen\n",
				"core/titen.md":   generated,
				"core/notes.txt":  generated,
				"plain/readme.md": "no front matter\n",
			}},
			want:    []string{"core/guide.md", "core/notes.txt", "plain/readme.md"},
			wantErr: assert.NoError,
		},
		{
			name:    "given an empty out dir when cleaned then nothing happens",
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := setupOutputTest(t, tt.args.files)

			err := removeGenerated(out)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, listFiles(t, out))
			assert.DirExists(t, out)
		})
	}
}

func TestRemoveGenerated_MissingDir(t *testing.T) {
	t.Parallel()

	assert.NoError(t, removeGenerated(filepath.Join(t.TempDir(), "missing")))
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()

	var files []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		rel, err := filepath.Rel(root, p)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	assert.NoError(t, err)

	return files
}
