// Not parallel: titentest swaps the global telemetry providers.
package titenpgx_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
)

func TestPoolMetrics(t *testing.T) {
	t.Run("given inserts and a failing statement when collecting metrics then series are bounded and carry no SQL or arguments", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithPoolName("main"))
		for i := range 20 {
			_, err := p.Exec(context.Background(), "INSERT INTO "+p.table+" (id, name) VALUES ($1, $2)", i, fmt.Sprint("name-", i))
			assert.NoError(t, err)
		}

		_, _ = p.Exec(context.Background(), "FROBNICATE "+p.table)

		dur := tt.Metric("db.client.operation.duration").Exists()
		assert.LessOrEqual(t, dur.SeriesCount(), 8, "bounded series: %v", dur.Points())
		allowed := map[string]bool{
			"db.system.name": true, "db.client.connection.pool.name": true, "db.namespace": true,
			"db.operation.name": true, "db.collection.name": true, "db.query.summary": true,
			"error.type": true, "db.response.status_code": true,
		}
		for _, pt := range dur.Points() {
			for k, v := range pt.Attrs {
				assert.True(t, allowed[k], "unexpected metric attribute %s=%s", k, v)
				assert.NotContains(t, v, "name-")
				assert.NotContains(t, v, "VALUES")
			}
		}
		insert := dur.Where("db.operation.name", "INSERT").Where("db.collection.name", p.table)
		assert.InDelta(t, 20, insert.Where("db.query.summary", "INSERT "+p.table).Where("db.client.connection.pool.name", "main").Total(), 0)
		assert.InDelta(t, 1, dur.Where("error.type", "42601").Where("db.response.status_code", "42601").Total(), 0)
	})

	t.Run("given a used pool when collecting metrics then connection count, max and wait time are reported", func(t *testing.T) {
		tt, p := setupTracerTest(t, titenpgx.WithPoolName("main"))

		_, err := p.Exec(context.Background(), "INSERT INTO "+p.table+" (id, name) VALUES (1, 'a')")

		assert.NoError(t, err)
		count := tt.Metric("db.client.connection.count").Exists()
		assert.Len(t, count.Where("db.client.connection.pool.name", "main").Points(), 2)
		count.Where("db.client.connection.state", "idle").Exists()
		count.Where("db.client.connection.state", "used").Exists()
		assert.InDelta(t, float64(titenpgx.DefaultMaxConns()), tt.Metric("db.client.connection.max").Exists().Total(), 0)
		tt.Metric("db.client.connection.wait_time").Where("db.client.connection.pool.name", "main").Exists()
	})
}
