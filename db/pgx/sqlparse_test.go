// TestParseSQLAllocations isn't parallel: testing.AllocsPerRun counts every allocation in the process, so it must
// run alone.
package titenpgx

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseSQL(t *testing.T) {
	t.Parallel()

	type args struct {
		sql string
	}
	tests := []struct {
		name      string
		args      args
		wantOp    string
		wantTable string
	}{
		{
			name:      "given SELECT id FROM orders WHERE id = $1 when parsing then the operation is SELECT and the table orders",
			args:      args{sql: "SELECT id FROM orders WHERE id = $1"},
			wantOp:    "SELECT",
			wantTable: "orders",
		},
		{
			name:      "given select * from public.orders o join items i on i.order_id ... when parsing then the operation is SELECT and the table public.orders",
			args:      args{sql: "select * from public.orders o join items i on i.order_id = o.id"},
			wantOp:    "SELECT",
			wantTable: "public.orders",
		},
		{
			name:      "given SELECT * FROM \"Order Items\" when parsing then the operation is SELECT and the table \"Order Items\"",
			args:      args{sql: `SELECT * FROM "Order Items"`},
			wantOp:    "SELECT",
			wantTable: `"Order Items"`,
		},
		{
			name:      "given SELECT * FROM \"public\".\"orders\" when parsing then the operation is SELECT and the table \"public\".\"orders\"",
			args:      args{sql: `SELECT * FROM "public"."orders"`},
			wantOp:    "SELECT",
			wantTable: `"public"."orders"`,
		},
		{
			name:   "given SELECT 1 when parsing then the operation is SELECT and there is no table",
			args:   args{sql: "SELECT 1"},
			wantOp: "SELECT",
		},
		{
			name:   "given SELECT now() when parsing then the operation is SELECT and there is no table",
			args:   args{sql: "SELECT now()"},
			wantOp: "SELECT",
		},
		{
			name:      "given SELECT extract(year FROM created_at) FROM orders when parsing then the operation is SELECT and the table orders",
			args:      args{sql: "SELECT extract(year FROM created_at) FROM orders"},
			wantOp:    "SELECT",
			wantTable: "orders",
		},
		{
			name:      "given SELECT (SELECT max(id) FROM a) FROM b when parsing then the operation is SELECT and the table b",
			args:      args{sql: "SELECT (SELECT max(id) FROM a) FROM b"},
			wantOp:    "SELECT",
			wantTable: "b",
		},
		{
			name:      "given SELECT * FROM (SELECT * FROM inner_t) s when parsing then the operation is SELECT and the table inner_t",
			args:      args{sql: "SELECT * FROM (SELECT * FROM inner_t) s"},
			wantOp:    "SELECT",
			wantTable: "inner_t",
		},
		{
			name:   "given SELECT * FROM generate_series(1, 10) when parsing then the operation is SELECT and there is no table",
			args:   args{sql: "SELECT * FROM generate_series(1, 10)"},
			wantOp: "SELECT",
		},
		{
			name:      "given SELECT * FROM ONLY parent_t when parsing then the operation is SELECT and the table parent_t",
			args:      args{sql: "SELECT * FROM ONLY parent_t"},
			wantOp:    "SELECT",
			wantTable: "parent_t",
		},
		{
			name:      "given SELECT 'from x' AS s, $1 FROM real_t when parsing then the operation is SELECT and the table real_t",
			args:      args{sql: "SELECT 'from x' AS s, $1 FROM real_t"},
			wantOp:    "SELECT",
			wantTable: "real_t",
		},
		{
			name:      "given SELECT E'it's FROM fake' FROM real_t when parsing then the operation is SELECT and the table real_t",
			args:      args{sql: "SELECT E'it\\'s FROM fake' FROM real_t"},
			wantOp:    "SELECT",
			wantTable: "real_t",
		},
		{
			name:      "given SELECT $$ FROM fake $$ FROM real_t when parsing then the operation is SELECT and the table real_t",
			args:      args{sql: "SELECT $$ FROM fake $$ FROM real_t"},
			wantOp:    "SELECT",
			wantTable: "real_t",
		},
		{
			name:      "given SELECT $tag$ FROM fake $tag$ FROM real_t when parsing then the operation is SELECT and the table real_t",
			args:      args{sql: "SELECT $tag$ FROM fake $tag$ FROM real_t"},
			wantOp:    "SELECT",
			wantTable: "real_t",
		},
		{
			name:      "given -- name: GetOrder :one SELECT * FROM orders when parsing then the operation is SELECT and the table orders",
			args:      args{sql: "-- name: GetOrder :one\nSELECT * FROM orders"},
			wantOp:    "SELECT",
			wantTable: "orders",
		},
		{
			name:      "given /* a /* nested */ comment */ SELECT * FROM orders when parsing then the operation is SELECT and the table orders",
			args:      args{sql: "/* a /* nested */ comment */ SELECT * FROM orders"},
			wantOp:    "SELECT",
			wantTable: "orders",
		},
		{
			name:      "given INSERT INTO orders (id) VALUES ($1) when parsing then the operation is INSERT and the table orders",
			args:      args{sql: "INSERT INTO orders (id) VALUES ($1)"},
			wantOp:    "INSERT",
			wantTable: "orders",
		},
		{
			name:      "given insert into s.orders values (1) when parsing then the operation is INSERT and the table s.orders",
			args:      args{sql: "insert into s.orders values (1)"},
			wantOp:    "INSERT",
			wantTable: "s.orders",
		},
		{
			name:      "given UPDATE orders SET x = 1 when parsing then the operation is UPDATE and the table orders",
			args:      args{sql: "UPDATE orders SET x = 1"},
			wantOp:    "UPDATE",
			wantTable: "orders",
		},
		{
			name:      "given UPDATE ONLY orders SET x = 1 when parsing then the operation is UPDATE and the table orders",
			args:      args{sql: "UPDATE ONLY orders SET x = 1"},
			wantOp:    "UPDATE",
			wantTable: "orders",
		},
		{
			name:      "given DELETE FROM orders WHERE id = $1 when parsing then the operation is DELETE and the table orders",
			args:      args{sql: "DELETE FROM orders WHERE id = $1"},
			wantOp:    "DELETE",
			wantTable: "orders",
		},
		{
			name:      "given MERGE INTO orders o USING src s ON o.id = s.id WHEN MATCH... when parsing then the operation is MERGE and the table orders",
			args:      args{sql: "MERGE INTO orders o USING src s ON o.id = s.id WHEN MATCHED THEN DO NOTHING"},
			wantOp:    "MERGE",
			wantTable: "orders",
		},
		{
			name:      "given WITH x AS (SELECT * FROM a) SELECT * FROM x when parsing then the operation is SELECT and the table x",
			args:      args{sql: "WITH x AS (SELECT * FROM a) SELECT * FROM x"},
			wantOp:    "SELECT",
			wantTable: "x",
		},
		{
			name:      "given WITH RECURSIVE x AS (SELECT 1) INSERT INTO orders SELECT ... when parsing then the operation is INSERT and the table orders",
			args:      args{sql: "WITH RECURSIVE x AS (SELECT 1) INSERT INTO orders SELECT * FROM x"},
			wantOp:    "INSERT",
			wantTable: "orders",
		},
		{
			name:      "given WITH x AS (DELETE FROM a RETURNING *) UPDATE b SET y = 1 when parsing then the operation is UPDATE and the table b",
			args:      args{sql: "WITH x AS (DELETE FROM a RETURNING *) UPDATE b SET y = 1"},
			wantOp:    "UPDATE",
			wantTable: "b",
		},
		{
			name:      "given COPY orders (id) FROM STDIN when parsing then the operation is COPY and the table orders",
			args:      args{sql: "COPY orders (id) FROM STDIN"},
			wantOp:    "COPY",
			wantTable: "orders",
		},
		{
			name:   "given COPY (SELECT 1) TO STDOUT when parsing then the operation is COPY and there is no table",
			args:   args{sql: "COPY (SELECT 1) TO STDOUT"},
			wantOp: "COPY",
		},
		{
			name:      "given TRUNCATE TABLE ONLY orders when parsing then the operation is TRUNCATE and the table orders",
			args:      args{sql: "TRUNCATE TABLE ONLY orders"},
			wantOp:    "TRUNCATE",
			wantTable: "orders",
		},
		{
			name:      "given CREATE TABLE IF NOT EXISTS orders (id int) when parsing then the operation is CREATE and the table orders",
			args:      args{sql: "CREATE TABLE IF NOT EXISTS orders (id int)"},
			wantOp:    "CREATE",
			wantTable: "orders",
		},
		{
			name:      "given CREATE UNLOGGED TABLE orders (id int) when parsing then the operation is CREATE and the table orders",
			args:      args{sql: "CREATE UNLOGGED TABLE orders (id int)"},
			wantOp:    "CREATE",
			wantTable: "orders",
		},
		{
			name:   "given CREATE INDEX i ON orders (id) when parsing then the operation is CREATE and there is no table",
			args:   args{sql: "CREATE INDEX i ON orders (id)"},
			wantOp: "CREATE",
		},
		{
			name:      "given DROP TABLE IF EXISTS orders when parsing then the operation is DROP and the table orders",
			args:      args{sql: "DROP TABLE IF EXISTS orders"},
			wantOp:    "DROP",
			wantTable: "orders",
		},
		{
			name:      "given ALTER TABLE orders ADD COLUMN x int when parsing then the operation is ALTER and the table orders",
			args:      args{sql: "ALTER TABLE orders ADD COLUMN x int"},
			wantOp:    "ALTER",
			wantTable: "orders",
		},
		{
			name:   "given BEGIN when parsing then the operation is BEGIN and there is no table",
			args:   args{sql: "BEGIN"},
			wantOp: "BEGIN",
		},
		{
			name:   "given SET statement_timeout = 0 when parsing then the operation is SET and there is no table",
			args:   args{sql: "SET statement_timeout = 0"},
			wantOp: "SET",
		},
		{
			name: "given FROBNICATE everything when parsing then nothing is recognised",
			args: args{sql: "FROBNICATE everything"},
		},
		{
			name: "given blank input when parsing then nothing is recognised",
			args: args{sql: ""},
		},
		{
			name: "given blank input when parsing then nothing is recognised",
			args: args{sql: "   "},
		},
		{
			name: "given -- only a comment when parsing then nothing is recognised",
			args: args{sql: "-- only a comment"},
		},
		{
			name: "given (SELECT 1) when parsing then nothing is recognised",
			args: args{sql: "(SELECT 1)"},
		},
		{
			name:   "given SELECT * FROM when parsing then the operation is SELECT and there is no table",
			args:   args{sql: "SELECT * FROM"},
			wantOp: "SELECT",
		},
		{
			name:   "given SELECT 'unterminated when parsing then the operation is SELECT and there is no table",
			args:   args{sql: "SELECT 'unterminated"},
			wantOp: "SELECT",
		},
		{
			name:      "given SELECT * FROM \"unterminated when parsing then the operation is SELECT and the table \"unterminated",
			args:      args{sql: `SELECT * FROM "unterminated`},
			wantOp:    "SELECT",
			wantTable: `"unterminated`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			op, table := parseSQL(tt.args.sql)

			assert.Equal(t, tt.wantOp, op)
			assert.Equal(t, tt.wantTable, table)
		})
	}
}

func TestParseSQLAllocations(t *testing.T) {
	allocs := testing.AllocsPerRun(100, func() { parseSQL("select o.id from public.orders o where o.id = $1") })

	assert.Zero(t, allocs)
}

func FuzzParseSQL(f *testing.F) {
	f.Add("SELECT * FROM orders")
	f.Add("WITH x AS (SELECT 1) SELECT $tag$ $tag$ FROM (SELECT * FROM t")
	f.Fuzz(func(_ *testing.T, sql string) { parseSQL(sql) })
}
