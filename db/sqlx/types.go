package titensqlx

import (
	"github.com/jackc/pgx/v5/pgxpool"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
)

// DefaultShutdownTimeout bounds how long Shutdown waits for the pool's connections to come back.
const DefaultShutdownTimeout = titenpgx.DefaultShutdownTimeout

// Option overrides a default. It is titenpgx's Option, because Open builds a titenpgx pool: every titenpgx option
// works here, and options win over the DSN, which wins over titen's defaults.
type Option = titenpgx.Option

// dbState is what titensqlx remembers per database: the pgx pool behind it.
type dbState struct {
	pool  *pgxpool.Pool
	owned bool // Open built the pool, so Shutdown closes it too; FromPool leaves it to the caller
}
