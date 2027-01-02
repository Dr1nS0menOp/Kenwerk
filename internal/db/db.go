// SPDX-License-Identifier: Apache-2.0

// Package db owns the PostgreSQL connection pool and the migration runner.
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/metrics"
	"github.com/kenwerk/kenwerk/internal/tracing"
)

// Querier is satisfied by *pgxpool.Pool, *pgxpool.Conn and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Conn is one session of the database: queries, and transactions that run on that same session.
// *pgxpool.Conn and *pgxpool.Pool satisfy it.
type Conn interface {
	Querier
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Open creates a connection pool and checks that the database answers.
// Pool size can be tuned in the URL (pool_max_conns=...); in HA setups put
// PgBouncer in front of PostgreSQL.
// defaultMaxConns replaces the driver's default of the larger of four and the
// number of CPUs, which is too small for a node that serves people (ARC-175).
const defaultMaxConns = 20

// Open creates a connection pool and checks that the database answers.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return openChecked(ctx, url, nil)
}

// openChecked creates a pool as newPool does and checks that the database answers.
func openChecked(ctx context.Context, url string, tune func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	pool, err := newPool(ctx, url, tune)
	if err != nil {
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: cannot reach database: %w", err)
	}
	return pool, nil
}

// SidePool says what a small pool beside the pool of work is for.
type SidePool struct {
	// Name is the application_name its connections show in pg_stat_activity.
	Name string
	// Conns is the most connections it holds.
	Conns int32
}

// Side pools of every node. Each connects at its first use, not before, and holds a
// connection only while it is used and five minutes after.
var (
	// ReadinessPool checks the database for readiness, so the check never waits behind the
	// work of a node whose own pool is full (ARC-235). Two connections let a check that hangs
	// leave room for the next.
	ReadinessPool = SidePool{Name: "kenwerk-readiness", Conns: 2}
	// RenewalPool renews the leases of periodic tasks and the heartbeats of jobs, and says the
	// node lives and looks for a restore, so a full pool of work does not end work that is alive
	// or make a node that runs look gone.
	RenewalPool = SidePool{Name: "kenwerk-renewals", Conns: 2}
	// FileCopyPool remembers each file a copy stores before the transaction that refers to it
	// commits. The mark must outlive a rollback of that transaction, so it needs a connection of
	// its own, which it takes here and not from the pool of the copy (TPL-821, spec 122).
	FileCopyPool = SidePool{Name: "kenwerk-file-copies", Conns: 2}
)

// OpenSide creates a side pool, without connecting.
func OpenSide(ctx context.Context, url string, side SidePool) (*pgxpool.Pool, error) {
	return openSide(ctx, url, side, nil)
}

// openSide creates a side pool as OpenSide does, and then lets tune change its settings.
func openSide(ctx context.Context, url string, side SidePool, tune func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	return newPool(ctx, url, func(cfg *pgxpool.Config) {
		cfg.MaxConns = side.Conns
		cfg.MinConns = 0
		cfg.ConnConfig.RuntimeParams["application_name"] = side.Name
		if tune != nil {
			tune(cfg)
		}
	})
}

// newPool creates a pool with the settings of every pool of Kenwerk, changed by tune, without
// connecting.
func newPool(ctx context.Context, url string, tune func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// Never echo the URL: it contains the password.
		return nil, errors.New("db: invalid DATABASE_URL")
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "kenwerk"
	// pgx prepares each statement once, and after five runs PostgreSQL may switch to a
	// generic plan that cannot see which optional filters are empty. On real data such
	// plans of the feed took over two minutes against 233 ms (spec 061), so every query
	// is planned with its values. Planning costs about a millisecond a query.
	cfg.ConnConfig.RuntimeParams["plan_cache_mode"] = "force_custom_plan"
	// JIT compiles a plan whose estimate looks expensive, which costs half a second or
	// more each time; the feed's "for you" took 700 ms with it and 47 ms without on real
	// data (spec 061). The queries of a request are short, so it never pays here.
	cfg.ConnConfig.RuntimeParams["jit"] = "off"
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = defaultMaxConns
	}
	cfg.ConnConfig.Tracer = &queryCounter{trace: tracing.QueryTracer()}
	hardenTLS(cfg.ConnConfig)
	if tune != nil {
		tune(cfg)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	return pool, nil
}

// queryCounter counts the queries of a pool, for the query budgets of the main screens
// (ARC-239) and for /metrics, and how many of them were allowed to lag (ARC-228).
type queryCounter struct {
	n   atomic.Int64
	lag atomic.Int64
	// trace makes a span of every query while tracing is on (spec 060); nil when it is off.
	trace pgx.QueryTracer
	// waits times every wait for a connection under the name of this pool in pool; nil = not
	// timed (spec 122, PF2a).
	waits *metrics.Histogram
	pool  string
}

func (q *queryCounter) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	if FreshnessOf(ctx) == MayLag {
		q.lag.Add(1)
	}
	if q.trace != nil {
		ctx = q.trace.TraceQueryStart(ctx, conn, d)
	}
	// pgx runs the query under the context returned here, so a request's limit on one
	// query applies here; a deadline makes pgx cancel the statement on the server.
	watch, ok := ctx.Value(queryLimitKey{}).(*limitWatch)
	if !ok {
		return ctx
	}
	bounded, cancel := context.WithTimeoutCause(ctx, watch.limit, errQueryLimit)
	return context.WithValue(bounded, queryCancelKey{}, cancel)
}

// TraceQueryEnd ends the span of the query, notes a query that ran out, and frees the
// timer of the query.
func (q *queryCounter) TraceQueryEnd(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryEndData) {
	noteCancel(ctx, data.Err)
	if q.trace != nil {
		q.trace.TraceQueryEnd(ctx, conn, data)
	}
	cancel, ok := ctx.Value(queryCancelKey{}).(context.CancelFunc)
	if !ok {
		return
	}
	if data.Err != nil && errors.Is(context.Cause(ctx), errQueryLimit) {
		if watch, ok := ctx.Value(queryLimitKey{}).(*limitWatch); ok {
			watch.ranOut.Store(true)
		}
	}
	cancel()
}

// errQueryLimit is the cause of a query of a request that took too long.
var errQueryLimit = errors.New("db: query took too long")

type queryLimitKey struct{}

type queryCancelKey struct{}

// WithQueryLimit makes every query under ctx stop after limit. Reads of requests get one,
// so no single read can hold a connection and a core of the database for minutes;
// background work has no limit, because a long export or check is expected there.
func WithQueryLimit(ctx context.Context, limit time.Duration) context.Context {
	return context.WithValue(ctx, queryLimitKey{}, &limitWatch{limit: limit})
}

// QueryLimitOf returns the limit WithQueryLimit set on ctx, or zero when there is none.
func QueryLimitOf(ctx context.Context) time.Duration {
	if watch, ok := ctx.Value(queryLimitKey{}).(*limitWatch); ok {
		return watch.limit
	}
	return 0
}

// QueryRanOut reports whether a query under ctx stopped at its limit.
func QueryRanOut(ctx context.Context) bool {
	watch, ok := ctx.Value(queryLimitKey{}).(*limitWatch)
	return ok && watch.ranOut.Load()
}

// The pool calls the two methods below around every wait for a connection, and uses
// the context TraceAcquireStart returns for that wait. That is where a request's limit
// on waiting applies, so no code path can hang on a full pool (spec 050).

// TraceAcquireStart starts the clock of the wait, when this pool is timed, and bounds the wait
// when the context carries a limit.
func (q *queryCounter) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	if q.waits != nil {
		ctx = context.WithValue(ctx, acquireStartedKey{}, time.Now())
	}
	watch, ok := ctx.Value(acquireLimitKey{}).(*limitWatch)
	if !ok {
		return ctx
	}
	bounded, cancel := context.WithTimeoutCause(ctx, watch.limit, errAcquireLimit)
	return context.WithValue(bounded, acquireCancelKey{}, cancel)
}

// TraceAcquireEnd times the wait, also one that gave up: it is the longest kind, and a count
// without it would look better the worse the pool is. It notes a wait that ran out, and frees
// the timer of the wait.
func (q *queryCounter) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	noteCancel(ctx, data.Err)
	if started, ok := ctx.Value(acquireStartedKey{}).(time.Time); ok {
		q.waits.Observe(q.pool, time.Since(started))
	}
	cancel, ok := ctx.Value(acquireCancelKey{}).(context.CancelFunc)
	if !ok {
		return
	}
	if data.Err != nil && errors.Is(context.Cause(ctx), errAcquireLimit) {
		if watch, ok := ctx.Value(acquireLimitKey{}).(*limitWatch); ok {
			watch.ranOut.Store(true)
		}
	}
	cancel()
}

// errAcquireLimit is the cause of a wait for a connection that took too long.
var errAcquireLimit = errors.New("db: no connection free in time")

type acquireLimitKey struct{}

type acquireStartedKey struct{}

type acquireCancelKey struct{}

// limitWatch is one limit of a request, and whether something ran into it.
type limitWatch struct {
	limit  time.Duration
	ranOut atomic.Bool
}

// WithAcquireLimit makes every wait for a connection under ctx give up after limit.
// Requests get one, so a full pool answers "busy" instead of hanging; background work
// keeps waiting, because it has nobody to answer.
func WithAcquireLimit(ctx context.Context, limit time.Duration) context.Context {
	return context.WithValue(ctx, acquireLimitKey{}, &limitWatch{limit: limit})
}

// AcquireRanOut reports whether a wait for a connection under ctx gave up at its limit.
func AcquireRanOut(ctx context.Context) bool {
	watch, ok := ctx.Value(acquireLimitKey{}).(*limitWatch)
	return ok && watch.ranOut.Load()
}

type cancelWatchKey struct{}

// WithCancelWatch notes on ctx whether a query under it, or a wait for its connection, ended
// because the context was cancelled. Modules keep errors of the database to themselves (they wrap
// them with %v), so the cancel is not in the chain that reaches a caller; this says it happened
// without making the errors of the driver a part of their interface.
func WithCancelWatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, cancelWatchKey{}, new(atomic.Bool))
}

// QueryCanceled reports whether something of the database under ctx ended by a cancel.
func QueryCanceled(ctx context.Context) bool {
	canceled, ok := ctx.Value(cancelWatchKey{}).(*atomic.Bool)
	return ok && canceled.Load()
}

func noteCancel(ctx context.Context, err error) {
	if canceled, ok := ctx.Value(cancelWatchKey{}).(*atomic.Bool); ok && errors.Is(err, context.Canceled) {
		canceled.Store(true)
	}
}

// Queries returns how many queries a pool made by Open has sent since it started.
// A pool made another way counts nothing.
func Queries(pool *pgxpool.Pool) int64 {
	if counter, ok := pool.Config().ConnConfig.Tracer.(*queryCounter); ok {
		return counter.n.Load()
	}
	return 0
}

// LagQueries returns how many of those queries were marked as allowed to lag.
func LagQueries(pool *pgxpool.Pool) int64 {
	if counter, ok := pool.Config().ConnConfig.Tracer.(*queryCounter); ok {
		return counter.lag.Load()
	}
	return 0
}

// GrantApp gives the application role exactly what it needs, after migrations ran
// as the owner of the tables. The role can read and write content but cannot
// change or delete audit events: a blueprint 06 requirement. Because it owns
// nothing, it cannot disable the triggers either.
//
// A role name cannot be a query parameter, so it is quoted as an identifier.
func GrantApp(ctx context.Context, owner *pgxpool.Pool, role string) error {
	ident := pgx.Identifier{role}.Sanitize()
	return pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		// GRANT rewrites catalog rows, so two nodes doing it at once would fail with
		// "tuple concurrently updated". The migration lock makes them take turns, and
		// makes this wait for a migration that is still running, without blocking an index
		// that is being built alongside (pollLock).
		if err := pollLock(ctx, tx, "SELECT pg_try_advisory_xact_lock($1)"); err != nil {
			return fmt.Errorf("db: take migration lock: %w", err)
		}
		for _, stmt := range []string{
			"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO " + ident,
			"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO " + ident,
			"REVOKE UPDATE, DELETE, TRUNCATE ON audit_events FROM " + ident,
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON schema_migrations FROM " + ident,
			"REVOKE UPDATE, DELETE, TRUNCATE ON audit_checkpoints FROM " + ident,
			// Verification starts at an anchor, so the application may only read it.
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON audit_anchors FROM " + ident,
			// The keys that sign checkpoints after the installation's own are added by the
			// backup service, as the owner (spec 070).
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON audit_signing_keys FROM " + ident,
			// The switch to SLH-DSA is one row for ever. The application role may add it where no
			// backup service signs, which the trigger of migration 0092 checks (spec 112, D9).
			"REVOKE UPDATE, DELETE, TRUNCATE ON audit_key_switch FROM " + ident,
			// A witness report is read here and recorded by the owner of the tables, with
			// "audit verify --witness --report" where that role is (specs 075 and 077).
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON audit_witness_checks FROM " + ident,
			// A personal part can be erased, and never changed.
			"REVOKE UPDATE, TRUNCATE ON audit_personal FROM " + ident,
			// The parts erased before erasures were counted are fixed at the upgrade.
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON audit_erasure_baseline FROM " + ident,
			// A waiting event is sealed and then removed, or its personal part is erased;
			// the trigger of audit_pending allows nothing else (ADR-041).
			"REVOKE TRUNCATE ON audit_pending FROM " + ident,
			// Grants are what roles add up to. Only the role triggers, which run as the
			// owner, write them, so no code path can grant past a role (spec 036).
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON space_grants FROM " + ident,
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON global_grants FROM " + ident,
			// The console asks for a restore and every node says what it does (spec 059);
			// the worker, as the owner, moves a restore along.
			"GRANT USAGE ON SCHEMA ops TO " + ident,
			"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA ops TO " + ident,
			// Only the worker says what it is and what it can do, as the owner, so a
			// compromised app process cannot make the console offer what no worker can do
			// (spec 118, D3).
			"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON ops.workers FROM " + ident,
			// A request is added, its code entered and its cancelling asked for here, and the
			// worker does the rest as the owner (spec 118, D28). The trigger of the table holds
			// the same rule for a release whose GrantApp grants more than this one.
			"REVOKE UPDATE, DELETE, TRUNCATE ON ops.tasks FROM " + ident,
			"GRANT UPDATE (code_entered, state) ON ops.tasks TO " + ident,
		} {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("db: grant to application role: %w", err)
			}
		}
		return nil
	})
}

// LacksRights reports whether role misses the right to read any table, which GrantApp gives on
// all of them at once. It is so when the process that migrates stopped before GrantApp.
func LacksRights(ctx context.Context, owner Querier, role string) (bool, error) {
	var lacks bool
	err := owner.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_class
		WHERE relnamespace IN (SELECT oid FROM pg_namespace WHERE nspname IN ('public', 'ops'))
		AND relkind IN ('r', 'p', 'v', 'm', 'f') AND NOT has_table_privilege($1::name, oid, 'SELECT'))`, role).Scan(&lacks)
	if err != nil {
		return false, fmt.Errorf("db: read the rights of the application role: %w", err)
	}
	return lacks, nil
}

// RoleOf returns the user name in a connection URL.
func RoleOf(url string) (string, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return "", errors.New("db: invalid DATABASE_URL")
	}
	return cfg.ConnConfig.User, nil
}

// IsForeignKeyViolation reports whether err is a row that points at one that is not there.
func IsForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// IsUniqueViolation reports whether err is a unique-constraint violation.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// IsManagedSpace reports whether the database refused a write into the published space of a
// pair (migration 0061, spec 073 PUB-224).
func IsManagedSpace(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "DF073"
}

// isLockTimeout reports whether err was caused by lock_timeout.
func isLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}

// isDeadlock reports whether err ended a transaction that waited for one that waited for it.
func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}
