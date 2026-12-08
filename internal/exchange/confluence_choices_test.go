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

func TestChoicesOfAConfluenceImportNeedAnAdministratorInTheModule(t *testing.T) {
	for name, check := range map[string]func(context.Context, uuid.UUID) (bool, error){
		"a person who is no administrator": func(context.Context, uuid.UUID) (bool, error) { return false, nil },
		"no way to tell":                   nil,
		"a check that fails":               func(context.Context, uuid.UUID) (bool, error) { return false, errors.New("down") },
	} {
		s := &Service{isAdministrator: check}
		in := ImportMapping{Names: map[string]string{"acc": "Ada"}}
		if _, err := s.confluenceChoices(context.Background(), identity.Caller{UserID: uuid.New()}, ImportRun{Kind: KindConfluence}, in); err == nil {
			t.Errorf("%s set the choices of an import", name)
		}
	}
	s := &Service{isAdministrator: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}
	_, err := s.confluenceChoices(context.Background(), identity.Caller{}, ImportRun{Kind: KindConfluence}, ImportMapping{})
	if !isKind(err, apperr.KindForbidden) {
		t.Fatalf("%v", err)
	}
}
