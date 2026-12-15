// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"time"
)

// searchTermsEvery is how often the terms of the searches that were counted in memory are written.
// Every process does it for itself, because the terms are in its memory (spec 122, PF2f).
const searchTermsEvery = time.Minute

// searchTermsLastWrite is how long the last write at shutdown may take.
const searchTermsLastWrite = 5 * time.Second

// FlushSearchTerms writes the search terms counted in memory now, for tests and for operators.
func (a *App) FlushSearchTerms(ctx context.Context) error { return a.analytics.FlushSearchTerms(ctx) }

// runSearchTerms writes the counted search terms every minute, and once more when the process stops,
// so a stop loses nothing but what a crash would. Each round also reads whether analytics are on,
// which a search counts by, so the first one runs at the start and a switch made on another node
// reaches this one within a minute.
func (a *App) runSearchTerms(ctx context.Context) {
	for {
		if err := a.analytics.FlushSearchTerms(ctx); err != nil && ctx.Err() == nil {
			a.log.Warn("writing the counted search terms failed", "error", err)
		}
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchTermsLastWrite)
			defer cancel()
			if err := a.analytics.FlushSearchTerms(last); err != nil {
				a.log.Warn("writing the counted search terms at shutdown failed", "error", err)
			}
			return
		case <-time.After(searchTermsEvery):
		}
	}
}
