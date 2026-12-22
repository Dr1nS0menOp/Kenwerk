// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// refusalsPerMinute is how many refused calls of one person the audit log gets per minute from one
// node, and how many of all callers without a token of Kenwerk together. Anyone who reaches the
// listener can cause one, and each is a write to the chain of the audit log. Past it the server's log
// has each call of a person and the first of the others, and the audit log gets one event a minute with
// their number (D38).
const refusalsPerMinute = 10

const (
	// summaryEvery is how often a node looks for refusals whose minute is over.
	summaryEvery = 10 * time.Second
	// lastSummaryTimeout bounds the summary a node writes when it stops.
	lastSummaryTimeout = 5 * time.Second
	// maxTriedName is how much of the name in a refused call is kept. A name Kenwerk gives is shorter.
	maxTriedName = 64
)

// refusedCall says whose call was refused, about which file, and under which name the caller asked
// for it. The first two are empty for a caller without a token of Kenwerk.
type refusedCall struct {
	caller       identity.Caller
	attachmentID uuid.UUID
	file         string
}

// asRefused describes a call that passed Authenticate and is refused after it.
func (c *Call) asRefused() refusedCall {
	return refusedCall{caller: c.caller, attachmentID: c.token.attachmentID, file: c.token.fileName()}
}

// triedName is the name of a file as a caller wrote it, safe to keep: escaped and cut.
func triedName(name string) string {
	escaped := url.PathEscape(name[:min(len(name), maxTriedName)])
	return escaped[:min(len(escaped), maxTriedName)]
}

// event is the event of refusals of the caller, about a file when they have a token for one.
func (c refusedCall) event(details map[string]any) audit.Event {
	e := c.caller.Event("office.call_refused", "attachment", c.attachmentID.String(), "", details)
	if c.attachmentID == uuid.Nil {
		e.ObjectType, e.ObjectID = "", ""
	}
	if c.caller.UserID == uuid.Nil {
		e.ActorType, e.ActorID = audit.ActorAnonymous, ""
	}
	e.Result = audit.ResultDenied
	return e
}

// noteRefusal records err in the audit log when it is a refusal, never with the token, and returns
// err as it is.
func (s *Service) noteRefusal(ctx context.Context, c refusedCall, err error) error {
	var r *Refusal
	if !errors.As(err, &r) {
		return err
	}
	file := triedName(c.file)
	log := s.log.With("reason", r.Reason, "user_id", c.caller.UserID, "attachment_id", c.attachmentID, "file", file, "request_id", c.caller.Meta.RequestID)
	if r.cause != nil {
		log.Warn("a call of the office engine was not proved", "error", r.cause)
	}
	if n := s.refusals.take(c.caller.UserID, time.Now()); n > s.refusals.max {
		// Anyone who reaches the listener can send calls without a token, so those fill no log either.
		if c.caller.UserID != uuid.Nil || n == s.refusals.max+1 {
			log.Warn("a refused call of the office engine is not in the audit log: too many this minute")
		}
		return err
	}
	if auditErr := audit.RecordStandalone(ctx, s.pool, c.event(map[string]any{"reason": r.Reason, "file": file})); auditErr != nil {
		log.Error("recording a refused call of the office engine failed", "error", auditErr)
	}
	return err
}

// SummariseRefusals writes how many refusals of each person the audit log left out, one event per
// person and minute, until ctx ends. What is left then is written before it returns.
func (s *Service) SummariseRefusals(ctx context.Context) {
	tick := time.NewTicker(summaryEvery)
	defer tick.Stop()
	for {
		select {
		case now := <-tick.C:
			s.recordLeftOut(ctx, s.refusals.leftOut(now))
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastSummaryTimeout)
			defer cancel()
			s.recordLeftOut(last, s.refusals.close())
			return
		}
	}
}

func (s *Service) recordLeftOut(ctx context.Context, leftOut map[uuid.UUID]int) {
	for person, more := range leftOut {
		e := refusedCall{caller: identity.Caller{UserID: person}}.event(map[string]any{"reason": reasonMore, "more": more})
		if err := audit.RecordStandalone(ctx, s.pool, e); err != nil {
			s.log.Error("recording how many calls of the office engine were refused failed", "error", err, "user_id", person, "more", more)
		}
	}
}

// reasonMore marks the event that counts the refusals of a minute the audit log does not hold.
const reasonMore = "more_this_minute"

// refusalBudget counts refusals per person in the current minute, with uuid.Nil for everyone without
// a token, so a flood by one hides nobody else.
type refusalBudget struct {
	mu    sync.Mutex
	max   int
	start time.Time
	used  map[uuid.UUID]int
	// over is what earlier minutes left out and nobody wrote down yet.
	over map[uuid.UUID]int
}

func newRefusalBudget(perMinute int) *refusalBudget {
	return &refusalBudget{max: perMinute, used: map[uuid.UUID]int{}, over: map[uuid.UUID]int{}}
}

// take counts a refusal of a person, and gives how many there were this minute. The audit log gets
// those up to max.
func (b *refusalBudget) take(person uuid.UUID, now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Sub(b.start) >= time.Minute {
		b.endMinute(now)
	}
	b.used[person]++
	return b.used[person]
}

// leftOut gives, once, how many refusals of each person were left out in the minutes that are over.
func (b *refusalBudget) leftOut(now time.Time) map[uuid.UUID]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Sub(b.start) >= time.Minute {
		b.endMinute(now)
	}
	return b.takeOver()
}

// close is leftOut with the current minute, for a node that stops.
func (b *refusalBudget) close() map[uuid.UUID]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endMinute(b.start)
	return b.takeOver()
}

func (b *refusalBudget) endMinute(now time.Time) {
	for person, n := range b.used {
		if n > b.max {
			b.over[person] += n - b.max
		}
	}
	clear(b.used)
	b.start = now
}

func (b *refusalBudget) takeOver() map[uuid.UUID]int {
	over := maps.Clone(b.over)
	clear(b.over)
	return over
}
