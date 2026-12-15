package titensqlx

import (
	"context"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
)

// WithQueryName names the queries run with the returned context, e.g. "Order/Create": the name becomes
// db.query.summary on spans and metrics. A leading "-- name: X" comment in the SQL wins over it. See
// titenpgx.WithQueryName.
func WithQueryName(ctx context.Context, name string) context.Context {
	return titenpgx.WithQueryName(ctx, name)
}
