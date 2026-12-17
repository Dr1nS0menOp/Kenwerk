// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"

	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/worker"
)

// WorkersArea is the Worker section of the console (spec 118): every worker that reported, and
// a worker of an earlier release that asks what to do without reporting itself.
type WorkersArea struct {
	Workers []worker.Status `json:"workers"`
	// Earlier is the backup worker as backup_worker saw it, when it was seen recently and no
	// worker of this release is live: a worker of a release from before spec 118 (D17).
	Earlier *backups.SeenWorker `json:"earlier"`
	// Live counts the live workers; two or more are warned about (D15).
	Live int `json:"live"`
	// Platform is the platform of the newest live worker, unknown when none is live (D19).
	Platform string `json:"platform"`
}

// ReadWorkers reads the Worker section. On a database whose migration of the worker's table
// waits, the list is empty and only a worker of an earlier release can show.
func ReadWorkers(ctx context.Context, q db.Querier) (WorkersArea, error) {
	out := WorkersArea{Workers: []worker.Status{}, Platform: worker.PlatformUnknown}
	list, err := worker.List(ctx, q)
	switch {
	case err == nil:
		out.Workers = list
	case !worker.IsMissingTable(err):
		return out, err
	}
	for _, w := range out.Workers {
		if !w.Live {
			continue
		}
		out.Live++
		// The list is oldest first, so the last live worker is the newest.
		out.Platform = w.Platform
	}
	if out.Live > 0 {
		return out, nil
	}
	seen, err := backups.LastSeenWorker(ctx, q)
	if err != nil {
		return out, err
	}
	if seen != nil && seen.Recent {
		out.Earlier = seen
	}
	return out, nil
}

// WorkersStatus is the Worker section of this installation.
func (a *App) WorkersStatus(ctx context.Context) (any, error) {
	return ReadWorkers(ctx, a.pools)
}
