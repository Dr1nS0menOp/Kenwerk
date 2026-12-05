// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"crypto/tls"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// hardenTLS offers the hybrid key exchanges of ML-KEM by name on every TLS connection to the
// database, the fallbacks of the URL included (spec 112, D17). Whether one is used is the
// server's choice: PostgreSQL 18 with ssl_groups can, older servers cannot.
func hardenTLS(cfg *pgx.ConnConfig) {
	if cfg.TLSConfig != nil {
		cfg.TLSConfig = tlsnote.Harden(cfg.TLSConfig)
	}
	for _, f := range cfg.Fallbacks {
		if f.TLSConfig != nil {
			f.TLSConfig = tlsnote.Harden(f.TLSConfig)
		}
	}
}

// TLSState is what one connection of the pool negotiated, with the host it went to, and false
// when it uses no TLS, as on a private network or a Unix socket.
func TLSState(ctx context.Context, pool *pgxpool.Pool) (tls.ConnectionState, string, bool, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return tls.ConnectionState{}, "", false, err
	}
	defer conn.Release()
	pc := conn.Conn().PgConn()
	host := pc.Conn().RemoteAddr().String()
	if cfg := conn.Conn().Config(); cfg != nil && cfg.Host != "" {
		host = cfg.Host
	}
	t, ok := pc.Conn().(*tls.Conn)
	if !ok {
		return tls.ConnectionState{}, host, false, nil
	}
	return t.ConnectionState(), host, true, nil
}
