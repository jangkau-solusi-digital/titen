package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRun(t *testing.T) {
	t.Parallel()

	type args struct {
		root  string
		extra []string
	}
	tests := []struct {
		name      string
		args      args
		wantFiles []string
		wantErr   assert.ErrorAssertionFunc
	}{
		{
			name: "given a workspace when run then one page per public package and an index per area are written",
			args: args{root: "testdata/ws"},
			wantFiles: []string{
				"_index.md",
				"core/_index.md",
				"core/log.md",
				"core/manual.md",
				"core/ws.md",
				"http/_index.md",
				"http/server.md",
			},
			wantErr: assert.NoError,
		},
		{
			name:      "given a package that does not parse when run then it fails and writes nothing",
			args:      args{root: "testdata/broken"},
			wantFiles: []string{"core/manual.md", "core/stale.md"},
			wantErr:   assert.Error,
		},
		{
			name:      "given an unknown flag when run then it fails",
			args:      args{root: "testdata/ws", extra: []string{"-nope"}},
			wantFiles: []string{"core/manual.md", "core/stale.md"},
			wantErr:   assert.Error,
		},
		{
			name:      "given a positional argument when run then it fails",
			args:      args{root: "testdata/ws", extra: []string{"extra"}},
			wantFiles: []string{"core/manual.md", "core/stale.md"},
			wantErr:   assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := setupOutputTest(t, map[string]string{
				"core/manual.md": "---\ntitle: manual\n---\n",
				"core/stale.md":  "---\ngenerated: docgen\n---\n",
			})
			args := append([]string{"-root", tt.args.root, "-out", out}, tt.args.extra...)

			err := run(args, &bytes.Buffer{})

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantFiles, listFiles(t, out))
		})
	}
}

func TestRun_Deterministic(t *testing.T) {
	t.Parallel()

	out := t.TempDir()
	args := []string{"-root", "testdata/ws", "-out", out}

	assert.NoError(t, run(args, &bytes.Buffer{}))
	first, err := os.ReadFile(filepath.Join(out, "core", "ws.md"))
	assert.NoError(t, err)
	assert.NoError(t, run(args, &bytes.Buffer{}))
	second, err := os.ReadFile(filepath.Join(out, "core", "ws.md"))
	assert.NoError(t, err)

	assert.Equal(t, string(first), string(second))
	assert.Contains(t, string(first), "editURL: \"https://github.com/jangkau-solusi-digital/titen/edit/main/doc.go\"")
}
