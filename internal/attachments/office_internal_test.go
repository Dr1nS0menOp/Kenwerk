// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// storedFile is a service with one file, and the space the file is in.
func storedFile(t *testing.T) (s *Service, file, space uuid.UUID) {
	t.Helper()
	pool := testutil.Database(t).Pool
	person, page := uuid.New(), uuid.New()
	file, space = uuid.New(), uuid.New()
	for _, row := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $1, 'ENG', 'Eng', 'active', $2)", []any{space, person}},
		{`INSERT INTO pages (id, origin_instance_id, space_id, title, status, created_by, updated_by)
			VALUES ($1, $1, $2, 'Page', 'published', $3, $3)`, []any{page, space, person}},
		{`INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by)
			VALUES ($1, $1, $2, $3, 'plan.docx', 'active', $4)`, []any{file, space, page, person}},
		{`INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
			VALUES ($1, $1, 1, 'key', '\x00', 1, 'text/plain', $2)`, []any{file, person}},
	} {
		if _, err := pool.Exec(t.Context(), row.query, row.args...); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{pool: pool}, file, space
}

// The rounds end by themselves far past the limit, so a loop without one fails here and does not hang.
func TestAWriteToAFileThatKeepsMovingIsGivenUp(t *testing.T) {
	s, file, _ := storedFile(t)
	rounds := 0
	err := s.writeWhereItIs(t.Context(), file, func(pgx.Tx) error {
		if rounds++; rounds > 5*maxWritePlaces {
			return nil
		}
		return movedFrom{uuid.New()}
	})
	if !IsMoved(err) || rounds != maxWritePlaces {
		t.Errorf("the write ended with %v after %d rounds, want that the file moved after %d", err, rounds, maxWritePlaces)
	}
}

func TestAWriteIsNotRepeatedWhenItsFileDidNotMove(t *testing.T) {
	s, file, space := storedFile(t)
	rounds := 0
	err := s.writeWhereItIs(t.Context(), file, func(pgx.Tx) error {
		rounds++
		return movedFrom{space}
	})
	if !IsMoved(err) || rounds != 1 {
		t.Errorf("the write ended with %v after %d rounds, want that the file moved after one", err, rounds)
	}
}
