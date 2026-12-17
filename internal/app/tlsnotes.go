// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// tlsNotesEvery is how often a node writes what its outgoing TLS negotiated (spec 112, D19).
// Every node makes its own connections, so every node runs it, not one worker.
const tlsNotesEvery = time.Minute

// NoteTLS notes the TLS of this node's database connection and writes the notes that are due.
func (a *App) NoteTLS(ctx context.Context) error {
	state, host, encrypted, err := db.TLSState(ctx, a.pools.For(ctx))
	if err != nil {
		return err
	}
	if encrypted {
		a.tlsNotes.Note(tlsnote.Postgres, host, state)
	}
	return a.tlsNotes.Flush(ctx, a.pools)
}

// runTLSNotes runs NoteTLS every minute until ctx ends.
func (a *App) runTLSNotes(ctx context.Context) {
	for {
		if err := a.NoteTLS(ctx); err != nil && ctx.Err() == nil {
			a.log.Warn("writing the notes of outgoing TLS failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tlsNotesEvery):
		}
	}
}
