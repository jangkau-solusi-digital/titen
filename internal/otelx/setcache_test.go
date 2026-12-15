package otelx_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

func TestSetCache_Get(t *testing.T) {
	t.Parallel()

	type args struct {
		preload []string
		key     string
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantLen int
	}{
		{
			name:    "given an empty cache when a key arrives then returns its own set",
			args:    args{key: "a"},
			want:    "a",
			wantLen: 1,
		},
		{
			name:    "given a cached key when it arrives again then returns the same set without a new slot",
			args:    args{preload: []string{"a"}, key: "a"},
			want:    "a",
			wantLen: 1,
		},
		{
			name: "given a key build rejects when it arrives then returns the fallback and takes no slot",
			args: args{key: "bad"},
			want: "_OTHER",
		},
		{
			name:    "given a full cache when a new key arrives then returns the fallback",
			args:    args{preload: []string{"a", "b"}, key: "c"},
			want:    "_OTHER",
			wantLen: 2,
		},
		{
			name:    "given a full cache when a known key arrives then returns its own set",
			args:    args{preload: []string{"a", "b"}, key: "b"},
			want:    "b",
			wantLen: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cache, build := setupSetCacheTest(t)
			for _, k := range tt.args.preload {
				cache.Get(k, build)
			}

			set := cache.Get(tt.args.key, build)
			got, _ := set.Value("k")

			assert.Equal(t, tt.want, got.AsString())
			assert.Equal(t, tt.wantLen, cache.Len())
		})
	}
}

func setupSetCacheTest(t *testing.T) (*otelx.SetCache[string], func(string) (attribute.Set, bool)) {
	t.Helper()

	cache := otelx.NewSetCache(2, attribute.NewSet(attribute.String("k", "_OTHER")), strings.Clone)
	build := func(k string) (attribute.Set, bool) {
		if k == "bad" {
			return attribute.Set{}, false
		}

		return attribute.NewSet(attribute.String("k", k)), true
	}

	return cache, build
}
