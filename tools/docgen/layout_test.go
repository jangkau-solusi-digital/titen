package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLayout(t *testing.T) {
	t.Parallel()

	type args struct {
		importPaths []string
	}
	type wantPage struct {
		Area, Name, Title string
		Weight            int
	}
	tests := []struct {
		name      string
		args      args
		wantAreas []string
		wantPages []wantPage
	}{
		{
			name: "given packages from several areas when laid out then core comes first with the root package on top",
			args: args{importPaths: []string{
				"example.com/ws/resilience/retry",
				"example.com/ws/log",
				"example.com/ws/http/server",
				"example.com/ws",
				"example.com/ws/errs",
			}},
			wantAreas: []string{"core", "http", "resilience"},
			wantPages: []wantPage{
				{Area: "core", Name: "ws", Title: "ws", Weight: 1},
				{Area: "core", Name: "errs", Title: "errs", Weight: 2},
				{Area: "core", Name: "log", Title: "log", Weight: 3},
				{Area: "http", Name: "server", Title: "http/server", Weight: 1},
				{Area: "resilience", Name: "retry", Title: "resilience/retry", Weight: 1},
			},
		},
		{
			name:      "given an unknown area when laid out then it follows the known ones",
			args:      args{importPaths: []string{"example.com/ws/zeta/a", "example.com/ws/alpha/b", "example.com/ws/db/pgx"}},
			wantAreas: []string{"db", "alpha", "zeta"},
			wantPages: []wantPage{
				{Area: "db", Name: "pgx", Title: "db/pgx", Weight: 1},
				{Area: "alpha", Name: "b", Title: "alpha/b", Weight: 1},
				{Area: "zeta", Name: "a", Title: "zeta/a", Weight: 1},
			},
		},
		{
			name:      "given a deeply nested package when laid out then its page name joins the rest with dashes",
			args:      args{importPaths: []string{"example.com/ws/queue/kafka/admin"}},
			wantAreas: []string{"queue"},
			wantPages: []wantPage{{Area: "queue", Name: "kafka-admin", Title: "queue/kafka/admin", Weight: 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pkgs := make([]*pkg, 0, len(tt.args.importPaths))
			for _, p := range tt.args.importPaths {
				pkgs = append(pkgs, &pkg{ImportPath: p})
			}

			areas := layout("example.com/ws", pkgs)

			var gotAreas []string
			var gotPages []wantPage
			for i, a := range areas {
				assert.Equal(t, i+1, a.Weight)
				gotAreas = append(gotAreas, a.Name)
				for _, pg := range a.Pages {
					gotPages = append(gotPages, wantPage{Area: pg.Area, Name: pg.Name, Title: pg.Title, Weight: pg.Weight})
				}
			}
			assert.Equal(t, tt.wantAreas, gotAreas)
			assert.Equal(t, tt.wantPages, gotPages)
		})
	}
}
