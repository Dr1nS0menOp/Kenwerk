// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// ForRule reads a file for the values of a rule (spec 121, PLT-076): its name, type and size, as the
// caller may see it. Someone who may not read the page is told the file is not found, as they
// are when they ask to open it. The content is never read.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (Attachment, error) {
	return s.viewable(ctx, c, id)
}
