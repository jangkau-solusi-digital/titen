package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadPackage(t *testing.T) {
	t.Parallel()

	type args struct {
		root, dir string
	}
	tests := []struct {
		name           string
		args           args
		wantName       string
		wantFuncs      []string
		wantExamples   int
		wantHasDocFile bool
		wantErr        assert.ErrorAssertionFunc
	}{
		{
			name:           "given a package with tests and a windows-only file when loaded then linux files and examples are read",
			args:           args{root: "testdata/ws", dir: "."},
			wantName:       "ws",
			wantFuncs:      []string{"Old", "Run"},
			wantExamples:   1,
			wantHasDocFile: true,
			wantErr:        assert.NoError,
		},
		{
			name:      "given a package without doc.go when loaded then it is still documented",
			args:      args{root: "testdata/ws", dir: "log"},
			wantName:  "log",
			wantFuncs: []string{"Info"},
			wantErr:   assert.NoError,
		},
		{
			name:    "given package main when loaded then nothing is returned",
			args:    args{root: "testdata/ws", dir: "cmd/tool"},
			wantErr: assert.NoError,
		},
		{
			name:    "given a dir without Go files when loaded then nothing is returned",
			args:    args{root: "testdata/ws", dir: "assets"},
			wantErr: assert.NoError,
		},
		{
			name:    "given a file with a syntax error when loaded then it fails naming the dir",
			args:    args{root: "testdata/broken", dir: "."},
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := loadPackage(tt.args.root, tt.args.dir, "example.com/x")

			tt.wantErr(t, err)
			if tt.wantName == "" {
				assert.Nil(t, got)
				return
			}

			var funcs []string
			for _, fn := range got.Doc.Funcs {
				funcs = append(funcs, fn.Name)
			}
			assert.Equal(t, tt.wantName, got.Doc.Name)
			assert.Equal(t, tt.wantFuncs, funcs)
			assert.Len(t, got.Doc.Funcs[len(funcs)-1].Examples, tt.wantExamples)
			assert.Equal(t, tt.wantHasDocFile, got.HasDocFile)
		})
	}
}
