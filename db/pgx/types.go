package titenpgx

import (
	"time"

	"github.com/jangkau-solusi-digital/titen/internal/otelx"
)

// ScopeName is the instrumentation scope of titenpgx's own metrics.
const ScopeName = "github.com/jangkau-solusi-digital/titen/db/pgx"

// Defaults used when neither an option nor the DSN sets a value.
const (
	// DefaultMaxConnsPerCPU sizes the pool per GOMAXPROCS: enough connections to keep the CPUs busy while queries
	// wait on the network.
	DefaultMaxConnsPerCPU = 4
	// DefaultMaxConnsCap caps the default pool size, so many replicas don't exhaust the server's max_connections.
	DefaultMaxConnsCap = 32
	// DefaultMinConns keeps no idle connections open: an idle replica costs the server nothing.
	DefaultMinConns = 0
	// DefaultMaxConnLifetime recycles connections, so they rebalance onto a new primary or replica after a failover.
	DefaultMaxConnLifetime = 30 * time.Minute
	// DefaultMaxConnLifetimeJitter spreads those recycles out, so connections don't all reconnect at once.
	DefaultMaxConnLifetimeJitter = 5 * time.Minute
	// DefaultMaxConnIdleTime closes connections left over from a traffic spike.
	DefaultMaxConnIdleTime = 5 * time.Minute
	// DefaultHealthCheckPeriod is how often idle connections are checked, so a dead one is dropped before a query
	// borrows it.
	DefaultHealthCheckPeriod = 30 * time.Second
	// DefaultConnectTimeout bounds dialing, TLS and authentication, so an unreachable server fails fast.
	DefaultConnectTimeout = 5 * time.Second
	// DefaultStatementTimeout is the statement_timeout session parameter: a runaway query can't hold a connection
	// (and its locks) forever.
	DefaultStatementTimeout = 30 * time.Second
	// DefaultSlowQuery is the slow-query log threshold: far above a healthy indexed query, well below a timeout.
	DefaultSlowQuery = 200 * time.Millisecond
	// DefaultShutdownTimeout bounds how long Shutdown waits for acquired connections to be released, so a leaked
	// connection can't hang the process.
	DefaultShutdownTimeout = 5 * time.Second
)

// Bounds that keep metric attributes from growing without limit.
const (
	// otherValue replaces an attribute value once a pool has seen maxSeries distinct query summaries.
	otherValue = otelx.OtherValue
	// maxSeries caps the distinct (operation, table, summary) combinations per pool on operation metrics.
	maxSeries = 1000
	// maxQueryNameLen is the longest query name kept (WithQueryName or a "-- name:" comment).
	maxQueryNameLen = 128
	// maxLeadingComments is how many comments before a statement are searched for a name.
	maxLeadingComments = 4
	// namePrefix starts a query name comment, as in sqlc.
	namePrefix = "name:"
)

// Option overrides a default. Options win over the DSN, which wins over titen's defaults.
type Option func(*config)

// config holds what the options chose. Pointer fields are nil when the option wasn't given, so the DSN or the
// default applies.
type config struct {
	statementTimeout      *time.Duration
	connectTimeout        *time.Duration
	maxConns              *int32
	minConns              *int32
	maxConnLifetime       *time.Duration
	maxConnLifetimeJitter *time.Duration
	maxConnIdleTime       *time.Duration
	healthCheckPeriod     *time.Duration
	poolName              string        // "" means "host:port/database"
	slowQuery             time.Duration // <= 0 turns the slow-query log off
	shutdownTimeout       time.Duration // always > 0 after newConfig
	statement             bool          // record the raw db.query.text on spans
	noQueryText           bool          // record no db.query.text at all
	acquireSpans          bool          // add pool.acquire spans
}
