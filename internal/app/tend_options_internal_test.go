// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
)

func tendOptionsForTest() TendOptions {
	return TendOptions{
		AppRole:     "kenwerk_app",
		LockWait:    7 * time.Second,
		SetupAtMost: 3 * time.Second,
		Log:         slog.New(slog.DiscardHandler),
	}
}

// The limits on the lock wait and on the steps before the lock only help when they reach the
// migration run: no test of a whole round can wait for the setup limit of a run that is
// already past its first read (wave FX18).
func TestTheExpandMigrationsRunWithTheCheckAndBothLimits(t *testing.T) {
	o := tendOptionsForTest()
	checked := false
	got := o.expandOptions(func(context.Context, db.Conn) error {
		checked = true
		return nil
	})
	if got.Check == nil {
		t.Fatal("the expand migrations run without the check before an upgrade")
	}
	if err := got.Check(context.Background(), nil); err != nil || !checked {
		t.Fatalf("the check was not the one given: err=%v checked=%v", err, checked)
	}
	if got.LockWait != o.LockWait {
		t.Errorf("lock wait = %v, want %v", got.LockWait, o.LockWait)
	}
	if got.SetupAtMost != o.SetupAtMost {
		t.Errorf("setup limit = %v, want %v", got.SetupAtMost, o.SetupAtMost)
	}
	if got.Log != o.Log {
		t.Error("the expand migrations do not log to the service's logger")
	}
	if got.IncludeContract {
		t.Error("the expand migrations also run the contract ones")
	}
}

func TestTheContractMigrationsRunWithoutACheckAndWithBothLimits(t *testing.T) {
	o := tendOptionsForTest()
	got := o.contractOptions()
	if !got.IncludeContract {
		t.Error("the contract migrations do not include the contract ones")
	}
	if got.Check != nil {
		t.Error("the contract migrations run the check before an upgrade")
	}
	if got.LockWait != o.LockWait {
		t.Errorf("lock wait = %v, want %v", got.LockWait, o.LockWait)
	}
	if got.SetupAtMost != o.SetupAtMost {
		t.Errorf("setup limit = %v, want %v", got.SetupAtMost, o.SetupAtMost)
	}
	if got.Log != o.Log {
		t.Error("the contract migrations do not log to the service's logger")
	}
}
