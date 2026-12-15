// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

func TestTheStoredChoicesOfAConfluenceImportAreForAnAdministrator(t *testing.T) {
	run := ImportRun{Kind: KindConfluence}
	s := &Service{isAdministrator: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}
	if _, err := s.mappingFor(context.Background(), identity.Caller{UserID: uuid.New()}, run); !isKind(err, apperr.KindForbidden) {
		t.Fatalf("%v", err)
	}
	s = &Service{isAdministrator: func(context.Context, uuid.UUID) (bool, error) { return true, nil }}
	if _, err := s.mappingFor(context.Background(), identity.Caller{UserID: uuid.New()}, run); err != nil {
		t.Fatalf("an administrator was refused: %v", err)
	}
}

func TestChoicesOfAConfluenceImportNeedAnAdministratorInTheModule(t *testing.T) {
	for name, check := range map[string]func(context.Context, uuid.UUID) (bool, error){
		"a person who is no administrator": func(context.Context, uuid.UUID) (bool, error) { return false, nil },
		"no way to tell":                   nil,
		"a check that fails":               func(context.Context, uuid.UUID) (bool, error) { return false, errors.New("down") },
	} {
		s := &Service{isAdministrator: check}
		in := ImportMapping{Names: map[string]string{"acc": "Ada"}}
		if _, err := s.checkedChoices(context.Background(), identity.Caller{UserID: uuid.New()}, ImportRun{Kind: KindConfluence}, in); err == nil {
			t.Errorf("%s set the choices of an import", name)
		}
	}
	s := &Service{isAdministrator: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}
	_, err := s.checkedChoices(context.Background(), identity.Caller{}, ImportRun{Kind: KindConfluence}, ImportMapping{})
	if !isKind(err, apperr.KindForbidden) {
		t.Fatalf("%v", err)
	}
}

func TestCountingTheReportAgainNeedsAnAdministratorInTheModule(t *testing.T) {
	for name, check := range map[string]func(context.Context, uuid.UUID) (bool, error){
		"a person who is no administrator": func(context.Context, uuid.UUID) (bool, error) { return false, nil },
		"no way to tell":                   nil,
		"a check that fails":               func(context.Context, uuid.UUID) (bool, error) { return false, errors.New("down") },
	} {
		s := &Service{isAdministrator: check}
		if _, err := s.RecountReport(context.Background(), identity.Caller{UserID: uuid.New()}, uuid.New()); err == nil {
			t.Errorf("%s counted a report again", name)
		}
	}
	s := &Service{isAdministrator: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}
	if _, err := s.RecountReport(context.Background(), identity.Caller{}, uuid.New()); !isKind(err, apperr.KindForbidden) {
		t.Fatalf("%v", err)
	}
}

func TestOnlyAReadyImportFromConfluenceWithItsUploadAndReportIsCounted(t *testing.T) {
	ready := ImportRun{Kind: KindConfluence, State: importReady, objectKey: "imports/x", Report: ImportResult{Confluence: &ConfluenceReport{}}}
	if !countable(ready, false) || !countable(ready, true) {
		t.Fatal("a ready run was refused")
	}
	for name, mutate := range map[string]func(*ImportRun){
		"another kind":       func(r *ImportRun) { r.Kind = KindBundle },
		"a run that runs":    func(r *ImportRun) { r.State = importRunning },
		"a run that failed":  func(r *ImportRun) { r.State = importFailed },
		"a run that is done": func(r *ImportRun) { r.State = importDone },
		"no upload":          func(r *ImportRun) { r.objectKey = "" },
		"no report":          func(r *ImportRun) { r.Report.Confluence = nil },
	} {
		run := ready
		mutate(&run)
		if countable(run, false) || countable(run, true) {
			t.Errorf("%s was counted again", name)
		}
	}
}

func TestOnlyARunThatEndsWithoutItsReportIsGivenTheReasonOfItsError(t *testing.T) {
	cause := apperr.Invalid("This is not a backup.")
	for _, state := range []string{importFailed, importDone} {
		result := &ImportResult{}
		recordReason(result, state, cause)
		if result.Reason != "This is not a backup." {
			t.Errorf("a run that ends %s has the reason %q", state, result.Reason)
		}
	}
	ready := &ImportResult{}
	recordReason(ready, importReady, cause)
	if ready.Reason != "" {
		t.Errorf("a run that is ready carries a reason: %q", ready.Reason)
	}
	plain := &ImportResult{}
	recordReason(plain, importFailed, errors.New("a pgx detail"))
	if plain.Reason != "" {
		t.Errorf("an error with no words of its own became a reason: %q", plain.Reason)
	}
}

// A run that reads for a count may be counted again only when no job reads it any more.
func TestARunThatReadsIsCountedAgainOnlyWhenNoJobReadsIt(t *testing.T) {
	reading := ImportRun{Kind: KindConfluence, State: importReading, objectKey: "imports/x", Report: ImportResult{Confluence: &ConfluenceReport{}}}
	if countable(reading, true) {
		t.Error("a count that a job is making was started again")
	}
	if !countable(reading, false) {
		t.Error("a count that no job makes was refused")
	}
	first := reading
	first.Report.Confluence = nil
	if countable(first, false) {
		t.Error("the first reading of a backup was taken for a count")
	}
}
