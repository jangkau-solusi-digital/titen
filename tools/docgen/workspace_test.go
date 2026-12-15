package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReadWorkspace(t *testing.T) {
	t.Parallel()

	type args struct {
		root string
	}
	tests := []struct {
		name    string
		args    args
		want    []module
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "given a go.work with a use block when read then every module is listed with its path",
			args: args{root: "testdata/ws"},
			want: []module{
				{Dir: ".", Path: "example.com/ws"},
				{Dir: "examples/demo", Path: "example.com/ws/examples/demo"},
				{Dir: "http/server", Path: "example.com/ws/http/server"},
			},
			wantErr: assert.NoError,
		},
		{
			name:    "given a single use line when read then the module is listed",
			args:    args{root: "testdata/broken"},
			want:    []module{{Dir: ".", Path: "example.com/broken"}},
			wantErr: assert.NoError,
		},
		{
			name:    "given no go.work when read then it fails",
			args:    args{root: "testdata/missing"},
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := readWorkspace(tt.args.root)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPackageDirs(t *testing.T) {
	t.Parallel()

	type args struct {
		m module
	}
	tests := []struct {
		name    string
		args    args
		want    []string
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "given the root module when walked then internal dirs and nested modules are skipped",
			args:    args{m: module{Dir: ".", Path: "example.com/ws"}},
			want:    []string{".", "assets", "cmd", "cmd/tool", "http", "log"},
			wantErr: assert.NoError,
		},
		{
			name:    "given a nested module when walked then its own dir is listed",
			args:    args{m: module{Dir: "http/server", Path: "example.com/ws/http/server"}},
			want:    []string{"http/server"},
			wantErr: assert.NoError,
		},
		{
			name:    "given a module under examples when walked then nothing is listed",
			args:    args{m: module{Dir: "examples/demo", Path: "example.com/ws/examples/demo"}},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := packageDirs("testdata/ws", tt.args.m)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestImportPath(t *testing.T) {
	t.Parallel()

	type args struct {
		m   module
		dir string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given the module dir when mapped then the module path is returned",
			args: args{m: module{Dir: "http/server", Path: "example.com/ws/http/server"}, dir: "http/server"},
			want: "example.com/ws/http/server",
		},
		{
			name: "given a dir in the root module when mapped then it is appended to the module path",
			args: args{m: module{Dir: ".", Path: "example.com/ws"}, dir: "log"},
			want: "example.com/ws/log",
		},
		{
			name: "given a dir in a nested module when mapped then the module dir is trimmed",
			args: args{m: module{Dir: "resilience", Path: "example.com/ws/resilience"}, dir: "resilience/retry"},
			want: "example.com/ws/resilience/retry",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, importPath(tt.args.m, tt.args.dir))
		})
	}
}
