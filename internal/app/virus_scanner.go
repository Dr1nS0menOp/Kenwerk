// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/virusscan"
)

// scannerHelper is the name of the virus scanner among the helpers (ARC-072).
const scannerHelper = "scanner"

// scannerProbeTimeout keeps the check of the scanner as short as that of the other helpers.
const scannerProbeTimeout = 5 * time.Second

// virusScannerOf reads the scanner of the configuration, or nil for none. Load has checked the
// address already.
func virusScannerOf(cfg config.Config) (*virusscan.Client, error) {
	if cfg.VirusScannerURL == "" {
		return nil, nil
	}
	return virusscan.Parse(cfg.VirusScannerURL)
}

// VirusScannerView is the virus scanner as the administration shows it (spec 111, D12): whether
// one is configured and answers, never where it runs, and the files in quarantine.
type VirusScannerView struct {
	Configured bool `json:"configured"`
	// Protocol is clamd or icap; empty when none is configured.
	Protocol string `json:"protocol"`
	// Answering is what the last check of helpers found; nil before the first check.
	Answering *bool                        `json:"answering"`
	CheckedAt *time.Time                   `json:"checked_at"`
	Counts    attachments.QuarantineCounts `json:"counts"`
	Files     []attachments.Held           `json:"files"`
}

// VirusScannerView reads the scanner and the quarantine. Only an administrator may: the route
// says so, and this checks it again.
func (a *App) VirusScannerView(ctx context.Context, c identity.Caller) (VirusScannerView, error) {
	if err := a.requireAdministrator(ctx, c); err != nil {
		return VirusScannerView{}, err
	}
	view := VirusScannerView{Configured: a.scanner != nil}
	if a.scanner != nil {
		view.Protocol = a.scanner.Protocol()
	}
	var ok bool
	var checked time.Time
	err := a.pools.QueryRow(ctx, "SELECT ok, checked_at FROM helper_health WHERE name = $1", scannerHelper).Scan(&ok, &checked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return VirusScannerView{}, err
	default:
		view.Answering, view.CheckedAt = &ok, &checked
	}
	if view.Counts, err = a.attach.CountQuarantined(ctx); err != nil {
		return VirusScannerView{}, err
	}
	view.Files, err = a.attach.Quarantined(ctx)
	return view, err
}

// ScanFileAgain puts a file in quarantine back in line for the scanner. Only an administrator
// may: the route says so, and this checks it again.
func (a *App) ScanFileAgain(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	if err := a.requireAdministrator(ctx, c); err != nil {
		return err
	}
	return a.attach.ScanAgain(ctx, c, id)
}

func (a *App) requireAdministrator(ctx context.Context, c identity.Caller) error {
	allowed, err := a.identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil {
		return err
	}
	if !allowed {
		return apperr.Forbidden()
	}
	return nil
}

// checkScanner asks the configured scanner whether it answers, for the check of helpers. It is
// left out when none is configured: then it is off on purpose, not broken.
func (a *App) checkScanner(ctx context.Context) []exchange.HelperCheck {
	if a.scanner == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, scannerProbeTimeout)
	defer cancel()
	if err := a.scanner.Ping(ctx); err != nil {
		return []exchange.HelperCheck{{Name: scannerHelper, Detail: "The scanner did not answer."}}
	}
	return []exchange.HelperCheck{{Name: scannerHelper, OK: true}}
}
