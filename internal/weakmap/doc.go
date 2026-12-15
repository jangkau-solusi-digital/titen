// Package weakmap associates state with objects without keeping them alive. It is not public API.
//
// titen remembers per-object settings (a pool's shutdown timeout, the pgx pool behind a *sql.DB) in a Map keyed by
// weak pointers. When the object is garbage collected, its entry goes away on its own, so objects closed the plain
// way (pool.Close, db.Close) instead of through titen never leak.
package weakmap
