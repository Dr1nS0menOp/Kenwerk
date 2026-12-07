// SPDX-License-Identifier: Apache-2.0

// Package tlsnote makes the key exchange of outgoing TLS explicit and keeps what each connection
// negotiated, per kind of destination and host, so the Cryptography page can show it (spec 112,
// D17 to D19). It never keeps a person: a host is a server's name.
package tlsnote

import (
	"cmp"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Kind is the kind of an outgoing destination.
type Kind string

// The kinds of destination whose TLS is noted.
const (
	SMTP     Kind = "smtp"
	HTTPS    Kind = "https"
	Postgres Kind = "postgres"
)

const (
	// maxHosts bounds the book: outgoing calls go to hosts an administrator allowed, so a few
	// hundred is plenty, and a host past it is simply not noted.
	maxHosts = 1000
	// maxHostLen is the longest name of a host (RFC 1035).
	maxHostLen = 253
	// rewriteAfter is how often an unchanged note is written again, so the time it was seen
	// stays near the truth.
	rewriteAfter = time.Hour
)

// Curves is the key exchange Kenwerk offers on outgoing TLS, strongest first: the hybrids of
// ML-KEM with X25519 and with the NIST curves, then the classical groups for servers that know
// no hybrid (spec 112, D17). Go sends its key share for X25519MLKEM768 first whatever the order,
// and a server that prefers SecP384r1MLKEM1024 can choose it.
func Curves() []tls.CurveID {
	return []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024,
		tls.X25519, tls.CurveP256, tls.CurveP384}
}

// minVersion is the oldest TLS Harden allows. It is 1.2, not 1.3, because a mail server that
// speaks only 1.2 still gets the mail, with a warning (spec 112, D18).
const minVersion = tls.VersionTLS12

// Harden returns a copy of cfg, or a new config, that offers Curves and no TLS older than 1.2.
// A higher floor that cfg sets is kept.
func Harden(cfg *tls.Config) *tls.Config {
	out := &tls.Config{MinVersion: minVersion}
	if cfg != nil {
		out = cfg.Clone()
	}
	if out.MinVersion < minVersion {
		out.MinVersion = minVersion
	}
	out.CurvePreferences = Curves()
	return out
}

// Seen is what one destination negotiated the last time.
type Seen struct {
	Kind        Kind      `json:"kind"`
	Host        string    `json:"host"`
	Version     string    `json:"version"`
	KeyExchange string    `json:"key_exchange"`
	CipherSuite string    `json:"cipher_suite"`
	ObservedAt  time.Time `json:"observed_at"`
}

// BelowTLS13 says whether the connection used a version older than TLS 1.3.
func (s Seen) BelowTLS13() bool { return s.Version != tls.VersionName(tls.VersionTLS13) }

// PostQuantum says whether the key exchange was a hybrid with ML-KEM.
func (s Seen) PostQuantum() bool {
	switch s.KeyExchange {
	case tls.X25519MLKEM768.String(), tls.SecP256r1MLKEM768.String(), tls.SecP384r1MLKEM1024.String():
		return true
	}
	return false
}

// seenOf reads a connection state.
func seenOf(kind Kind, host string, cs tls.ConnectionState, at time.Time) Seen {
	if len(host) > maxHostLen {
		host = host[:maxHostLen]
	}
	exchange := ""
	if cs.CurveID != 0 {
		exchange = cs.CurveID.String()
	}
	return Seen{Kind: kind, Host: host, Version: tls.VersionName(cs.Version), KeyExchange: exchange,
		CipherSuite: tls.CipherSuiteName(cs.CipherSuite), ObservedAt: at}
}

type bookKey struct {
	kind Kind
	host string
}

type entry struct {
	seen    Seen
	written time.Time
}

// Book keeps the newest note of each destination in memory, and writes them to the database
// when they change or every hour (D19). A nil *Book notes nothing, so code that may run without
// one needs no check.
type Book struct {
	log *slog.Logger
	now func() time.Time

	mu   sync.Mutex
	seen map[bookKey]entry
}

// NewBook makes an empty book. log gets a warning when a mail server speaks only TLS 1.2.
func NewBook(log *slog.Logger) *Book {
	return &Book{log: log, now: time.Now, seen: map[bookKey]entry{}}
}

// Note keeps what a connection to host negotiated.
func (b *Book) Note(kind Kind, host string, cs tls.ConnectionState) {
	if b == nil || host == "" || !cs.HandshakeComplete {
		return
	}
	s := seenOf(kind, host, cs, b.now())
	changed := b.keep(s)
	if changed && kind == SMTP && s.BelowTLS13() && b.log != nil {
		b.log.Warn("the mail server speaks no TLS 1.3; mail still goes, over the older version",
			// The app's log is JSON, which escapes a line break in the host, so a host cannot
			// fake a log line (SEC-840).
			// codeql[go/log-injection]
			"host", s.Host, "version", s.Version)
	}
}

// keep stores s as the newest note of its destination and says whether it differs from the
// note before it. A new host past maxHosts is not kept, and is no change.
func (b *Book) keep(s Seen) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := bookKey{s.Kind, s.Host}
	old, known := b.seen[k]
	if !known && len(b.seen) >= maxHosts {
		return false
	}
	changed := !known || old.seen.Version != s.Version || old.seen.KeyExchange != s.KeyExchange ||
		old.seen.CipherSuite != s.CipherSuite
	e := entry{seen: s, written: old.written}
	if changed {
		e.written = time.Time{} // written at the next flush
	}
	b.seen[k] = e
	return changed
}

// Notes are the notes this process holds, by kind and host.
func (b *Book) Notes() []Seen {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Seen, 0, len(b.seen))
	for _, e := range b.seen {
		out = append(out, e.seen)
	}
	slices.SortFunc(out, func(x, y Seen) int {
		return cmp.Or(cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Host, y.Host))
	})
	return out
}

// due takes the notes to write: changed ones, and those not written for an hour.
func (b *Book) due() []Seen {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Seen
	for _, e := range b.seen {
		if e.written.IsZero() || e.seen.ObservedAt.Sub(e.written) >= rewriteAfter {
			out = append(out, e.seen)
		}
	}
	return out
}

func (b *Book) markWritten(s Seen) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := bookKey{s.Kind, s.Host}
	if e, ok := b.seen[k]; ok && e.seen.ObservedAt.Equal(s.ObservedAt) {
		e.written = s.ObservedAt
		b.seen[k] = e
	}
}

// Querier is the part of a pool or transaction the notes need. db.Querier is one; this package
// cannot name it, because package db hardens its own TLS here.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Flush writes the notes that are due.
func (b *Book) Flush(ctx context.Context, q Querier) error {
	if b == nil {
		return nil
	}
	for _, s := range b.due() {
		if _, err := q.Exec(ctx, `INSERT INTO tls_observations (kind, host, version, key_exchange, cipher_suite, observed_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (kind, host) DO UPDATE SET version = EXCLUDED.version, key_exchange = EXCLUDED.key_exchange,
				cipher_suite = EXCLUDED.cipher_suite, observed_at = EXCLUDED.observed_at`,
			string(s.Kind), s.Host, s.Version, s.KeyExchange, s.CipherSuite, s.ObservedAt); err != nil {
			return fmt.Errorf("tlsnote: write a note: %w", err)
		}
		b.markWritten(s)
	}
	return nil
}

// MailWarnFor is how long a mail server seen below TLS 1.3 keeps its warning. The attention list
// of the administration counts over the same week in SQL.
const MailWarnFor = 7 * 24 * time.Hour

// MailBelowTLS13 counts the mail servers among notes that negotiated less than TLS 1.3 within
// MailWarnFor before now (spec 112, D18).
func MailBelowTLS13(notes []Seen, now time.Time) int {
	n := 0
	for _, s := range notes {
		if s.Kind == SMTP && s.BelowTLS13() && now.Sub(s.ObservedAt) < MailWarnFor {
			n++
		}
	}
	return n
}

// maxRead bounds what the page reads.
const maxRead = 500

// Read gives every note in the database, by kind and host.
func Read(ctx context.Context, q Querier) ([]Seen, error) {
	rows, err := q.Query(ctx, `SELECT kind, host, version, key_exchange, cipher_suite, observed_at
		FROM tls_observations ORDER BY kind, host LIMIT $1`, maxRead)
	if err != nil {
		return nil, fmt.Errorf("tlsnote: read the notes: %w", err)
	}
	defer rows.Close()
	out := []Seen{}
	for rows.Next() {
		var s Seen
		var kind string
		if err := rows.Scan(&kind, &s.Host, &s.Version, &s.KeyExchange, &s.CipherSuite, &s.ObservedAt); err != nil {
			return nil, err
		}
		s.Kind = Kind(kind)
		out = append(out, s)
	}
	return out, rows.Err()
}

// Transport notes the TLS of every response that comes through base.
func (b *Book) Transport(base http.RoundTripper) http.RoundTripper {
	if b == nil {
		return base
	}
	return noting{base: base, book: b}
}

type noting struct {
	base http.RoundTripper
	book *Book
}

func (n noting) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := n.base.RoundTrip(r)
	if err == nil && resp.TLS != nil {
		n.book.Note(HTTPS, r.URL.Hostname(), *resp.TLS)
	}
	return resp, err
}
