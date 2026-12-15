package titensqlx

import (
	"context"
	"errors"

	"github.com/jmoiron/sqlx"

	titenpgx "github.com/jangkau-solusi-digital/titen/db/pgx"
	"github.com/jangkau-solusi-digital/titen/errs"
)

// Shutdown closes db and then the pool behind it, bounded.
//
// It closes the *sql.DB first, so new queries fail at once ("sql: database is closed") while queries and
// transactions already running finish. For a database from Open it then runs titenpgx.Shutdown on the pool,
// which waits for those connections to come back for at most the shutdown timeout (WithShutdownTimeout at Open,
// default 5s) or ctx's deadline, whichever is sooner. On timeout the error wraps context.DeadlineExceeded and says
// how many connections were still acquired. The pool's metric callbacks are unregistered.
//
// A database from FromPool only gets its *sql.DB closed: the pool belongs to the caller. Any other database is
// just closed. Shutdown is idempotent.
func Shutdown(ctx context.Context, db *sqlx.DB) error {
	if db == nil || db.DB == nil {
		return nil
	}

	closeErr := errs.Wrap(db.Close(), "titensqlx: shutdown")

	st, ok := dbs.Load(db.DB)
	if !ok || !st.owned {
		return closeErr
	}

	return errors.Join(closeErr, titenpgx.Shutdown(ctx, st.pool))
}
