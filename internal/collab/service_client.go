// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// How long the application waits for the service: longer than the service takes for all its parts, so
// it hears how a replace ended.
const (
	readWithin    = 10 * time.Second
	replaceWithin = 30 * time.Second
)

// maxServiceAnswer is as much as the service may send back: a page and what surrounds it.
const maxServiceAnswer = 32 << 20

// heldDraft is the shared draft as the service holds it.
type heldDraft struct {
	Kind string `json:"kind"`
	// Editing says that somebody is editing. The rest is then empty.
	Editing bool `json:"editing"`
	// State is stateNone when nothing is in the draft yet.
	State string `json:"state"`
	// Mark says which state was read. A replace names it, so nothing typed since is lost.
	Mark     string          `json:"mark"`
	Document json.RawMessage `json:"document"`
}

const (
	kindDraft    = "shared_draft"
	kindReplaced = "replaced"
	stateNone    = "none"
	statePresent = "present"
)

// replacement is what the service puts in the place of the shared draft.
type replacement struct {
	// Hidden has the service load the stored draft also when State leaves it out.
	Hidden   bool            `json:"hidden"`
	Mark     string          `json:"mark"`
	Document json.RawMessage `json:"document"`
	// Title and Base are given when the text is not that of the draft itself.
	Title *string `json:"title,omitempty"`
	Base  *int    `json:"base,omitempty"`
	// Ended are the proposals this decides, so a browser that returns with one leaves it out.
	Ended    []uuid.UUID `json:"ended"`
	Decision string      `json:"decision"`
}

// replaceResult is how a replace ended.
type replaceResult string

const (
	resultDone        replaceResult = "done"
	resultBeingEdited replaceResult = "being_edited"
	resultChanged     replaceResult = "changed"
	resultTooMuch     replaceResult = "too_much"
	resultRefused     replaceResult = "refused"
	resultClosed      replaceResult = "closed"
	resultForbidden   replaceResult = "forbidden"
)

// readDraft asks the service for the shared draft of a page. It reads the stored one also when State
// leaves it out; which text counts is decided after this, so nothing stored in between is overlooked.
func (s *Service) readDraft(ctx context.Context, pageID uuid.UUID) (heldDraft, error) {
	ctx, cancel := context.WithTimeout(ctx, readWithin)
	defer cancel()
	var d heldDraft
	if err := s.ask(ctx, pageID, "read", map[string]bool{"hidden": true}, &d); err != nil {
		return d, err
	}
	known := d.Editing || (d.Mark != "" && (d.State == stateNone || (d.State == statePresent && len(d.Document) > 0)))
	if d.Kind != kindDraft || !known {
		return d, errors.New("collab: the service does not know how to read a draft")
	}
	return d, nil
}

// replaceDraft has the service put a decided text in the place of the shared draft and store it.
func (s *Service) replaceDraft(ctx context.Context, pageID uuid.UUID, r replacement) (replaceResult, error) {
	ctx, cancel := context.WithTimeout(ctx, replaceWithin)
	defer cancel()
	var answer struct {
		Kind   string        `json:"kind"`
		Result replaceResult `json:"result"`
	}
	if err := s.ask(ctx, pageID, "replace", r, &answer); err != nil {
		return "", err
	}
	if answer.Kind != kindReplaced {
		return "", errors.New("collab: the service does not know how to replace a draft")
	}
	return answer.Result, nil
}

// ask sends one request about a page to the service and reads its answer. An older service answers
// 200 with a text to any address, so the caller looks at the kind of the answer as well.
func (s *Service) ask(ctx context.Context, pageID uuid.UUID, action string, body, answer any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	address := s.options.URL + "/documents/" + pageID.String() + "/" + action
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.options.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.drafts.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("collab: the %s of a draft answered %d", action, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxServiceAnswer)).Decode(answer)
}
