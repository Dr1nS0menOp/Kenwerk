// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/metrics"
)

// Pool is where a module takes its connections: one *pgxpool.Pool, or *Pools, which takes
// each connection from the pool of the class of work its context carries.
type Pool interface {
	Conn
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
	CopyFrom(ctx context.Context, table pgx.Identifier, columns []string, rows pgx.CopyFromSource) (int64, error)
}

// Class is the kind of work a connection is taken for. Each class has a pool of its own, so
// background work can never take the connections people's requests need (spec 122, M7).
type Class int

const (
	// Requests are people's requests, and anything not marked as another class.
	Requests Class = iota
	// Order is the sequencer and the audit sealer, which keep events and audit in order.
	Order
	// Events are the lanes and the retry loops of the consumers of events.
	Events
	// Work is jobs, mail, periodic tasks and the loops every node runs for itself.
	Work
	classCount
)

// Classes lists every class of work, for a module that keeps something for each.
func Classes() []Class {
	all := make([]Class, 0, classCount)
	for c := Requests; c < classCount; c++ {
		all = append(all, c)
	}
	return all
}

// String names the class, as metrics and the log show it.
func (c Class) String() string {
	switch c {
	case Requests:
		return "requests"
	case Order:
		return "order"
	case Events:
		return "events"
	case Work:
		return "work"
	}
	return fmt.Sprintf("class(%d)", int(c))
}

type classKey struct{}

// WithClass marks the work under ctx as of class c.
func WithClass(ctx context.Context, c Class) context.Context {
	return context.WithValue(ctx, classKey{}, c)
}

// ClassOf returns the class WithClass set on ctx, or Requests when none was set.
func ClassOf(ctx context.Context) Class {
	if c, ok := ctx.Value(classKey{}).(Class); ok {
		return c
	}
	return Requests
}

// PoolSizes are the most connections each background pool holds. The pool of requests is
// sized by pool_max_conns in the address, as before.
type PoolSizes struct {
	Order, Events, Work int
}

// Pools holds a pool for each class of work, and takes every connection from the pool of
// the class of its context.
type Pools struct {
	byClass [classCount]*pgxpool.Pool
	// waits holds how long taking a connection took, a series for each pool.
	waits *metrics.Histogram // acquire time: the wait, the making of a connection and its ping
}

// acquireBounds are the buckets of the time to take a connection, in seconds. 0.002 is the mark of
// a request's wait at the model (spec 122, M7), so it is measured exactly.
var acquireBounds = []float64{0.0001, 0.0005, 0.001, 0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// OpenPools opens the pool of requests, which must reach the database as Open does, and the
// background pools beside it, each of which connects at its first use.
func OpenPools(ctx context.Context, url string, sizes PoolSizes) (*Pools, error) {
	wanted := map[Class]int{Order: sizes.Order, Events: sizes.Events, Work: sizes.Work}
	conns := make(map[Class]int32, len(wanted))
	for class, size := range wanted {
		if size < 1 {
			return nil, fmt.Errorf("db: the %s pool needs at least one connection, got %d", class, size)
		}
		if size > math.MaxInt32 {
			return nil, fmt.Errorf("db: the %s pool cannot hold %d connections", class, size)
		}
		conns[class] = int32(size)
	}
	p := &Pools{waits: metrics.NewHistogram("kenwerk_db_acquire_seconds",
		"Acquire time of a pool: the wait for a free connection, plus the making of a new one and the health ping of an idle one, also when the acquire gave up.",
		"pool", acquireBounds)}
	var err error
	if p.byClass[Requests], err = openChecked(ctx, url, p.timeAcquires(Requests)); err != nil {
		return nil, err
	}
	for class, n := range conns {
		side := SidePool{Name: "kenwerk-" + class.String(), Conns: n}
		if p.byClass[class], err = openSide(ctx, url, side, p.timeAcquires(class)); err != nil {
			p.Close()
			return nil, err
		}
	}
	return p, nil
}

// timeAcquires makes the pool of class c time each wait for a connection under its name.
func (p *Pools) timeAcquires(c Class) func(*pgxpool.Config) {
	return func(cfg *pgxpool.Config) {
		if counter, ok := cfg.ConnConfig.Tracer.(*queryCounter); ok {
			counter.waits, counter.pool = p.waits, c.String()
		}
	}
}

// AcquireWaits is the acquire time of each pool, a series for each class of work, for /metrics.
// It covers the wait for a free connection and also the making of a connection and the ping of
// an idle one, which pgx counts as part of Acquire; the pure wait is in the pool's Stat.
func (p *Pools) AcquireWaits() *metrics.Histogram { return p.waits }

// Of returns the pool of class c.
func (p *Pools) Of(c Class) *pgxpool.Pool { return p.byClass[c] }

// For returns the pool of the class of ctx.
func (p *Pools) For(ctx context.Context) *pgxpool.Pool { return p.byClass[ClassOf(ctx)] }

// Close closes every pool.
func (p *Pools) Close() {
	for _, pool := range p.byClass {
		if pool != nil {
			pool.Close()
		}
	}
}

// Queries returns how many queries the pools sent since they opened, all classes together.
func (p *Pools) Queries() int64 {
	var n int64
	for _, pool := range p.byClass {
		n += Queries(pool)
	}
	return n
}

// LagQueries returns how many of those queries were marked as allowed to lag.
func (p *Pools) LagQueries() int64 {
	var n int64
	for _, pool := range p.byClass {
		n += LagQueries(pool)
	}
	return n
}

// MaxConns is the most connections the pool that p takes work under ctx from may hold: the pool
// of the class of ctx for *Pools, and the pool itself for *pgxpool.Pool.
func MaxConns(ctx context.Context, p Pool) int {
	switch p := p.(type) {
	case *Pools:
		return int(p.For(ctx).Config().MaxConns)
	case *pgxpool.Pool:
		return int(p.Config().MaxConns)
	}
	panic(fmt.Sprintf("db: MaxConns of an unknown pool %T", p))
}

// Exec runs sql on a connection of the pool of the class of ctx.
func (p *Pools) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return p.For(ctx).Exec(ctx, sql, args...)
}

// Query runs sql on a connection of the pool of the class of ctx.
func (p *Pools) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return p.For(ctx).Query(ctx, sql, args...)
}

// QueryRow runs sql on a connection of the pool of the class of ctx.
func (p *Pools) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return p.For(ctx).QueryRow(ctx, sql, args...)
}

// Begin starts a transaction on a connection of the pool of the class of ctx.
func (p *Pools) Begin(ctx context.Context) (pgx.Tx, error) { return p.For(ctx).Begin(ctx) }

// BeginTx starts a transaction with opts on a connection of the pool of the class of ctx.
func (p *Pools) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	return p.For(ctx).BeginTx(ctx, opts)
}

// Acquire takes a connection of the pool of the class of ctx.
func (p *Pools) Acquire(ctx context.Context) (*pgxpool.Conn, error) { return p.For(ctx).Acquire(ctx) }

// SendBatch sends b on a connection of the pool of the class of ctx.
func (p *Pools) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	return p.For(ctx).SendBatch(ctx, b)
}

// CopyFrom copies rows into table on a connection of the pool of the class of ctx.
func (p *Pools) CopyFrom(ctx context.Context, table pgx.Identifier, columns []string, rows pgx.CopyFromSource) (int64, error) {
	return p.For(ctx).CopyFrom(ctx, table, columns, rows)
}

// Both kinds of pool must stay usable wherever a module takes its connections.
var (
	_ Pool = (*Pools)(nil)
	_ Pool = (*pgxpool.Pool)(nil)
)
