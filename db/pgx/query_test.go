package titenpgx

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeSQL(t *testing.T) {
	t.Parallel()

	type args struct {
		sql string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given string and number literals when sanitizing then they become placeholders and $n stays",
			args: args{sql: "SELECT * FROM users WHERE email = 'a@b.c' AND id = $1"},
			want: "SELECT * FROM users WHERE email = ? AND id = $1",
		},
		{
			name: "given integer, float and limit literals when sanitizing then each becomes a placeholder",
			args: args{sql: "SELECT id FROM t WHERE n > 42 AND f < 3.14e-2 LIMIT 10"},
			want: "SELECT id FROM t WHERE n > ? AND f < ? LIMIT ?",
		},
		{
			name: "given an escape string when sanitizing then the whole string is replaced",
			args: args{sql: "UPDATE t SET note = E'it\\'s' WHERE id = $2"},
			want: "UPDATE t SET note = ? WHERE id = $2",
		},
		{
			name: "given dollar-quoted strings when sanitizing then each is replaced",
			args: args{sql: "SELECT $$secret$$, $tag$x$tag$"},
			want: "SELECT ?, ?",
		},
		{
			name: "given comments when sanitizing then they are dropped",
			args: args{sql: "SELECT 'it''s' -- the token is abc\nFROM t /* note: s3cr3t */"},
			want: "SELECT ? FROM t",
		},
		{
			name: "given quoted identifiers when sanitizing then they are kept",
			args: args{sql: `SELECT "col1", t2.x FROM "Order Items" t2`},
			want: `SELECT "col1", t2.x FROM "Order Items" t2`,
		},
		{
			name: "given a name comment when sanitizing then it is dropped",
			args: args{sql: "-- name: User/Find :one\nSELECT 1"},
			want: "SELECT ?",
		},
		{
			name: "given casts and arrays when sanitizing then only literals are replaced",
			args: args{sql: "SELECT '2026-10-11'::date, ARRAY[1,2]"},
			want: "SELECT ?::date, ARRAY[?,?]",
		},
		{
			name: "given positional parameters in a list when sanitizing then they are kept",
			args: args{sql: "SELECT 1 FROM t WHERE id IN ($1, $2, $3)"},
			want: "SELECT ? FROM t WHERE id IN ($1, $2, $3)",
		},
		{
			name: "given a hex literal and digits in identifiers when sanitizing then only the literal is replaced",
			args: args{sql: "SELECT x FROM t9 WHERE a1 = 0x1F"},
			want: "SELECT x FROM t9 WHERE a1 = ?",
		},
		{
			name: "given an unterminated string when sanitizing then the rest is replaced",
			args: args{sql: "SELECT 'unterminated"},
			want: "SELECT ?",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, sanitizeSQL(tt.args.sql))
		})
	}
}

func TestQueryName(t *testing.T) {
	t.Parallel()

	type args struct {
		ctxName string
		sql     string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given a sqlc name comment when reading the name then it is returned",
			args: args{sql: "-- name: User/FindByEmail :one\nSELECT 1"},
			want: "User/FindByEmail",
		},
		{
			name: "given a block name comment when reading the name then it is returned",
			args: args{sql: "  /* name: User.Find */ SELECT 1"},
			want: "User.Find",
		},
		{
			name: "given the name in a later leading comment when reading the name then it is found case-insensitively",
			args: args{sql: "-- generated\n-- NAME: Audit_Log\nINSERT INTO a VALUES (1)"},
			want: "Audit_Log",
		},
		{
			name: "given a name comment after the statement when reading the name then it is ignored",
			args: args{sql: "SELECT 1 -- name: TooLate"},
		},
		{
			name: "given an empty name comment when reading the name then there is none",
			args: args{sql: "-- name:\nSELECT 1"},
		},
		{
			name: "given a name with invalid characters when reading the name then it is rejected",
			args: args{sql: "-- name: bad{name}\nSELECT 1"},
		},
		{
			name: "given a context name when reading the name then it is returned",
			args: args{ctxName: "Order/List", sql: "SELECT 1"},
			want: "Order/List",
		},
		{
			name: "given a context name and a comment when reading the name then the comment wins",
			args: args{ctxName: "Order/List", sql: "-- name: Order/Get\nSELECT 1"},
			want: "Order/Get",
		},
		{
			name: "given a context name over the length limit when reading the name then it is rejected",
			args: args{ctxName: strings.Repeat("x", maxQueryNameLen+1), sql: "SELECT 1"},
		},
		{
			name: "given a context name with a space when reading the name then it is rejected",
			args: args{ctxName: "bad name", sql: "SELECT 1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			if tt.args.ctxName != "" {
				ctx = WithQueryName(ctx, tt.args.ctxName)
			}

			assert.Equal(t, tt.want, queryName(ctx, tt.args.sql))
		})
	}
}

func TestSummary(t *testing.T) {
	t.Parallel()

	type args struct {
		name  string
		op    string
		table string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given a query name when summarizing then the name wins",
			args: args{name: "User/Find", op: "SELECT", table: "users"},
			want: "User/Find",
		},
		{
			name: "given an operation and table when summarizing then both are joined",
			args: args{op: "SELECT", table: "users"},
			want: "SELECT users",
		},
		{
			name: "given only an operation when summarizing then it stands alone",
			args: args{op: "BEGIN"},
			want: "BEGIN",
		},
		{
			name: "given nothing when summarizing then the summary is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, summary(tt.args.name, tt.args.op, tt.args.table))
		})
	}
}

func TestOpMetrics_SetFor(t *testing.T) {
	t.Parallel()

	type args struct {
		table string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given the series cap is reached when a new table arrives then it is recorded as _OTHER",
			args: args{table: "one_more"},
			want: otherValue,
		},
		{
			name: "given the series cap is reached when a known table arrives then it keeps its own summary",
			args: args{table: "t0"},
			want: "SELECT t0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newOpMetrics("main", "app")
			for i := range maxSeries + 50 {
				m.setFor(&queryState{op: "SELECT", table: "t" + strconv.Itoa(i)})
			}

			set := m.setFor(&queryState{op: "SELECT", table: tt.args.table})

			got, _ := set.Value("db.query.summary")
			assert.Equal(t, tt.want, got.AsString())
			assert.Equal(t, maxSeries, m.sets.Len())
		})
	}
}
