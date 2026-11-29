// SPDX-License-Identifier: Apache-2.0

// Package example makes the example space, "Welcome to Kenwerk": a guided tour that shows what
// a page can hold and what people do together (spec 016, spec 104). It only uses the public
// services with a real caller, so permissions, audit and outbox apply as they do for a person.
// Invented example people write part of it; identity keeps them from ever signing in.
//
// To add something, add a document to content/ and a line to content/space.json.
package example

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/templates"
	"github.com/kenwerk/kenwerk/internal/trash"
	"github.com/kenwerk/kenwerk/internal/watches"
)

//go:embed content
var content embed.FS

// offeredMark remembers that the decision was made, so a deleted example stays gone. Migration
// 0082 sets it on every database that was in use, so an upgrade never makes the space.
const offeredMark = "example_space_offered"

// Settings rows of the example: the choice whether it is made by itself, and the record of the
// space that was made, so it can be removed again.
const (
	choiceKey = "example_space"
	madeKey   = "example_space_made"
)

// systemActor is the actor of the audit log for everything the example makes.
const systemActor = "example-space"

// Deps are what the example needs.
type Deps struct {
	Pool        *pgxpool.Pool
	Identity    *identity.Service
	Settings    *settings.Service
	Spaces      *spaces.Service
	Pages       *pages.Service
	Attachments *attachments.Service
	Permissions *permissions.Service
	Comments    *comments.Service
	Templates   *templates.Service
	Watches     *watches.Service
	// Configured is KENWERK_EXAMPLE_SPACE as the process read it; Lock is set when the
	// environment or the configuration file sets it on purpose, which then holds (spec 104).
	Configured bool
	Lock       *settings.Lock
	// Now is the clock, for the dates in the documents; time.Now when nil.
	Now func() time.Time
}

// Service makes and removes the example space.
type Service struct {
	d Deps
}

// NewService creates the service.
func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}
}

// choice is the stored setting: nil when nobody chose, so the configured value holds.
type choice struct {
	Automatic *bool `json:"automatic"`
}

// made records the example space of this installation.
type made struct {
	SpaceID   uuid.UUID  `json:"space_id"`
	MadeAt    time.Time  `json:"made_at"`
	ByItself  bool       `json:"by_itself"`
	RemovedAt *time.Time `json:"removed_at,omitempty"`
}

// SpaceRef names the example space.
type SpaceRef struct {
	ID   uuid.UUID `json:"id"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
}

// State is what Administration shows of the example space.
type State struct {
	Automatic bool           `json:"automatic"`
	Locked    *settings.Lock `json:"locked"`
	Decided   bool           `json:"decided"`
	Space     *SpaceRef      `json:"space"`
	MadeAt    *time.Time     `json:"made_at"`
	ByItself  bool           `json:"by_itself"`
	RemovedAt *time.Time     `json:"removed_at"`
	People    int            `json:"people"`
}

func errLocked(lock *settings.Lock) error {
	return apperr.Conflict("example_space_locked", fmt.Sprintf(
		"Whether the example space is made by itself is set by %s (%s). Change it there.", lock.Setting, lock.Source))
}

// automatic says whether a new installation makes the example by itself: the environment when
// it locks the choice, else what was chosen, else the configured default.
func (s *Service) automatic(ctx context.Context) (bool, error) {
	if s.d.Lock != nil {
		return s.d.Configured, nil
	}
	var c choice
	err := s.d.Settings.Read(ctx, choiceKey, &c)
	if err != nil || c.Automatic == nil {
		return s.d.Configured, err
	}
	return *c.Automatic, nil
}

// State reads what Administration shows.
func (s *Service) State(ctx context.Context) (State, error) {
	var st State
	var err error
	if st.Automatic, err = s.automatic(ctx); err != nil {
		return st, err
	}
	st.Locked = s.d.Lock
	if st.Decided, err = s.d.Settings.HasMark(ctx, offeredMark); err != nil {
		return st, err
	}
	var m made
	if err := s.d.Settings.Read(ctx, madeKey, &m); err != nil {
		return st, err
	}
	if m.SpaceID != uuid.Nil {
		st.MadeAt, st.ByItself, st.RemovedAt = &m.MadeAt, m.ByItself, m.RemovedAt
		sp, found, err := s.d.Spaces.ByID(ctx, m.SpaceID)
		if err != nil {
			return st, err
		}
		if found {
			st.Space = &SpaceRef{ID: sp.ID, Key: sp.Key, Name: sp.Name}
		}
	}
	st.People, err = s.d.Identity.ExamplePeopleCount(ctx)
	return st, err
}

// SetAutomatic stores whether a new installation makes the example by itself. Once the decision
// is made it changes nothing more, which State shows.
func (s *Service) SetAutomatic(ctx context.Context, c identity.Caller, on bool) error {
	if s.d.Lock != nil {
		return errLocked(s.d.Lock)
	}
	return s.d.Settings.Write(ctx, c, choiceKey, choice{Automatic: &on}, settings.SafeFields{"automatic"})
}

// ChooseAtSetupIn stores the choice of the first-setup screen inside its transaction, so the
// worker cannot decide between the first administrator and the choice. A choice the
// environment overrules is refused before anything is stored.
func (s *Service) ChooseAtSetupIn(ctx context.Context, tx pgx.Tx, c identity.Caller, on bool) error {
	if s.d.Lock != nil {
		if on != s.d.Configured {
			return errLocked(s.d.Lock)
		}
		return nil
	}
	raw, err := json.Marshal(choice{Automatic: &on})
	if err != nil {
		return err
	}
	if err := settings.Store(ctx, tx, choiceKey, raw); err != nil {
		return err
	}
	changes, err := settings.Changes(nil, raw, settings.SafeFields{"automatic"})
	if err != nil {
		return err
	}
	_, err = audit.Record(ctx, tx, c.Event("settings.updated", "settings", choiceKey, "",
		map[string]any{"key": choiceKey, "changes": changes}))
	return err
}

// ChooseBeforeSetup stores the choice of `kenwerk user create-admin --no-welcome-space`, which runs
// in its own process without the rest of the service. The environment, when it sets the choice,
// still decides.
func ChooseBeforeSetup(ctx context.Context, st *settings.Service, c identity.Caller, on bool) error {
	return st.Write(ctx, c, choiceKey, choice{Automatic: &on}, settings.SafeFields{"automatic"})
}

// CheckSetupChoice refuses, before first setup does anything, a choice the environment overrules.
func (s *Service) CheckSetupChoice(on bool) error {
	if s.d.Lock != nil && on != s.d.Configured {
		return errLocked(s.d.Lock)
	}
	return nil
}

// OnNewInstance makes the example space on an installation that is completely new, once there is
// an administrator to own it: no space and no page exist, and no decision was made before. The
// decision is made once, so a deleted example stays gone (spec 104, behaviour 1 to 3).
func (s *Service) OnNewInstance(ctx context.Context) error {
	offered, err := s.d.Settings.HasMark(ctx, offeredMark)
	if err != nil || offered {
		return err
	}
	admin, found, err := s.d.Identity.FirstAdministrator(ctx)
	if err != nil || !found {
		return err
	}
	makeIt, err := s.madeByItself(ctx)
	if err != nil {
		return err
	}
	if makeIt {
		// The system acts, and the administrator owns what it makes.
		c := identity.Caller{UserID: admin, System: systemActor}
		if _, err := s.create(ctx, c, true); err != nil {
			return err
		}
	}
	return s.d.Settings.SetMark(ctx, offeredMark)
}

// madeByItself says whether the setting allows it and nothing exists yet.
func (s *Service) madeByItself(ctx context.Context) (bool, error) {
	on, err := s.automatic(ctx)
	if err != nil || !on {
		return false, err
	}
	noSpace, err := s.d.Spaces.NoneExist(ctx)
	if err != nil || !noSpace {
		return false, err
	}
	return s.d.Pages.NoneExist(ctx)
}

// Create makes the example space with the caller as its owner.
func (s *Service) Create(ctx context.Context, c identity.Caller) (spaces.Space, error) {
	return s.create(ctx, c, false)
}

func (s *Service) create(ctx context.Context, c identity.Caller, byItself bool) (spaces.Space, error) {
	p, err := s.planHere(ctx)
	if err != nil {
		return spaces.Space{}, err
	}
	people := make([]identity.ExamplePerson, len(p.People))
	for i, person := range p.People {
		people[i] = identity.ExamplePerson{Handle: person.Handle, Name: person.Name}
	}
	ids, err := s.d.Identity.EnsureExamplePeople(ctx, identity.Caller{UserID: c.UserID, System: systemActor, Meta: c.Meta}, people)
	if err != nil {
		return spaces.Space{}, err
	}
	sp, err := s.d.Spaces.Create(ctx, c, spaces.Input{Key: p.Key, Name: p.Name, Description: p.Description, Icon: p.Icon})
	if err != nil {
		return sp, err
	}
	if sp.HomePageID == nil {
		return sp, fmt.Errorf("example: the space has no home page")
	}
	f := filling{s: s, owner: c, plan: p, space: sp,
		refs: newReferences(c.UserID, ids, s.d.Now().UTC())}
	if err := f.fill(ctx); err != nil {
		return sp, err
	}
	return sp, s.d.Settings.Write(ctx, c, madeKey, made{SpaceID: sp.ID, MadeAt: s.d.Now().UTC(), ByItself: byItself},
		settings.SafeFields{"space_id", "made_at", "by_itself"})
}

// planHere is the plan of the example as this installation can show it: without
// databases (spec 069), it leaves its database out.
func (s *Service) planHere(ctx context.Context) (plan, error) {
	p, err := loadPlan()
	if err != nil {
		return plan{}, err
	}
	databases, err := s.d.Pages.DatabasesOn(ctx)
	if err != nil {
		return plan{}, err
	}
	if !databases {
		p.Pages = withoutDatabases(p.Pages)
	}
	return p, nil
}

// Remove deletes the example space for good and the example people with it, in one transaction,
// and keeps the mark, so it does not come back by itself (spec 104, behaviour 11). Only an
// administrator may.
func (s *Service) Remove(ctx context.Context, c identity.Caller) error {
	admin, err := s.d.Identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil {
		return err
	}
	if !admin {
		return apperr.Forbidden()
	}
	var m made
	if err := s.d.Settings.Read(ctx, madeKey, &m); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.d.Pool, func(tx pgx.Tx) error {
		removedSpace, err := s.purgeSpace(ctx, tx, c, m.SpaceID)
		if err != nil {
			return err
		}
		people, err := s.d.Identity.RemoveExamplePeopleIn(ctx, tx, c)
		if err != nil {
			return err
		}
		if !removedSpace && people == 0 {
			return apperr.NotFound()
		}
		return s.recordRemoval(ctx, tx, c, m, map[string]any{"space_id": m.SpaceID, "space_removed": removedSpace, "people": people})
	})
}

// recordRemoval keeps when the example was removed, and audits it with details.
func (s *Service) recordRemoval(ctx context.Context, tx pgx.Tx, c identity.Caller, m made, details map[string]any) error {
	now := s.d.Now().UTC()
	m.RemovedAt = &now
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := settings.Store(ctx, tx, madeKey, raw); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("example_space.removed", "space", m.SpaceID.String(), "", details)); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "example_space.removed", details)
	return err
}

// purgeSpace deletes the example space for good, past the trash, when it still exists.
func (s *Service) purgeSpace(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) (bool, error) {
	if id == uuid.Nil {
		return false, nil
	}
	_, found, err := s.d.Spaces.ByID(ctx, id)
	if err != nil || !found {
		return false, err
	}
	return true, s.d.Spaces.Purge(ctx, tx, c, trash.Item{SpaceID: id, ObjectType: trash.TypeSpace, ObjectID: id})
}
