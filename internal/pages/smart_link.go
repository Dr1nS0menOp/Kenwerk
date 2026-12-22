// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// How a link entry opens. A smart link is a link entry that opens as a card inside Kenwerk, so
// every rule of link entries holds for it (spec 127, D9).
const (
	DisplayOpen = "open"
	DisplayCard = "card"
)

func displayOrOpen(display string) string {
	if display == "" {
		return DisplayOpen
	}
	return display
}

// AddressNames gives a name for an outside address: the title of its page as far as an administrator
// allows previews of it, else its host; empty for an address in this installation.
type AddressNames interface {
	TitleOf(ctx context.Context, address string) (string, error)
}

// SetAddressNames connects the preview gateway. It is set once while the application is put together.
func (s *Service) SetAddressNames(n AddressNames) { s.addressNames = n }

func errDisplay() error {
	return apperr.Invalid("A link entry opens its address or shows a card of it.")
}

func (in NewPage) checkDisplay() error {
	switch in.Display {
	case "", DisplayOpen:
		return nil
	case DisplayCard:
		if in.Kind == KindLink {
			return nil
		}
	}
	return errDisplay()
}

// takesTitleOfAddress says whether a new item is a smart link that leaves its title to the address.
func (in NewPage) takesTitleOfAddress() bool {
	return in.Kind == KindLink && in.Display == DisplayCard && strings.TrimSpace(in.Title) == ""
}

// titleOfAddress names a new smart link after its address, which may fetch the page there. So it first
// makes sure that the person may make the entry: nobody without that right causes a fetch. Create
// checks the same again when it makes the row, since time passes here.
func (s *Service) titleOfAddress(ctx context.Context, c identity.Caller, in NewPage, link string) (string, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, in.SpaceID, permissions.CreatePermission(in.Kind)); err != nil {
		return "", err
	}
	if in.ParentID != nil {
		if err := s.checkParent(ctx, s.pool, c, placement{spaceID: in.SpaceID, parent: *in.ParentID, kind: in.Kind}); err != nil {
			return "", err
		}
	}
	title, err := s.addressNames.TitleOf(ctx, link)
	if err != nil {
		return "", err
	}
	if title == "" {
		// Naming it after a page here would show the title of that page to people who may not see it.
		return "", apperr.Invalid("Give a smart link to an address in this installation a title.")
	}
	if runes := []rune(title); len(runes) > maxTitleRunes {
		title = string(runes[:maxTitleRunes])
	}
	return title, nil
}

// SetLinkDisplay turns a link entry into a smart link, or back.
func (s *Service) SetLinkDisplay(ctx context.Context, c identity.Caller, id uuid.UUID, display string) (Page, error) {
	if display != DisplayOpen && display != DisplayCard {
		return Page{}, errDisplay()
	}
	var out Page
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		if p.Kind != KindLink {
			return apperr.Conflict("not_a_link_entry", "Only a link entry opens an address or shows a card of it.")
		}
		if p.LinkDisplay == display {
			out = p
			return nil
		}
		out, err = scanPage(tx.QueryRow(ctx, "UPDATE pages SET link_display = $2, updated_at = now() WHERE id = $1 RETURNING "+pageColumns, id, display))
		if err != nil {
			return err
		}
		return record(ctx, tx, c, "page.kind_changed", out, map[string]any{"from": p.Kind, "to": p.Kind, "display": display})
	})
	return out, err
}

// CardAddress gives the address of a smart link to a person who may view it, so a preview is shown
// and fetched for them only. It is empty for every other page.
func (s *Service) CardAddress(ctx context.Context, c identity.Caller, id uuid.UUID) (string, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return "", err
	}
	p, err := load(ctx, s.pool, id)
	if err != nil {
		return "", err
	}
	if p.Kind != KindLink || p.LinkDisplay != DisplayCard {
		return "", nil
	}
	return p.LinkTarget, nil
}
