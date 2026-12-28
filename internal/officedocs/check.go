// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// fileOfCheck is the name under which Kenwerk asks the engine for a file that does not exist, to see
// whether the engine reaches Kenwerk and proves its calls. No file is named like this: the name of
// a real one is an identifier.
const fileOfCheck = "check"

// checkTokenLife is how long the engine is told that the token of a check lasts. Kenwerk never
// stores that token, so it opens nothing.
const checkTokenLife = time.Minute

// Reason says in a word why the engine is not ready; empty means nothing is wrong.
type Reason string

// The reasons CheckEngine gives.
const (
	// ReasonUnreachable: the engine does not answer, or not as an engine does.
	ReasonUnreachable Reason = "unreachable"
	// ReasonNoProofKey: the engine lists no key, so none of its calls could be believed.
	ReasonNoProofKey Reason = "no_proof_key"
	// ReasonMissingTypes: the engine does not edit all the kinds of files that Kenwerk makes.
	ReasonMissingTypes Reason = "missing_types"
)

// neededTypes are the files Kenwerk makes, which the engine must be able to edit.
var neededTypes = []string{"docx", "pptx", "xlsx"}

// engineInForce is an engine with the moment it last proved a call to this node.
type engineInForce struct {
	engine Engine
	// calledAt is in milliseconds since 1970; zero means it never called.
	calledAt atomic.Int64
}

func (e *engineInForce) noteCall() { e.calledAt.Store(time.Now().UnixMilli()) }

// LastProvedCall is when the engine in force last made a call to this node that it proved, whether
// the call was let through or not; false means never.
func (s *Service) LastProvedCall() (time.Time, bool) {
	e := s.inForce.Load()
	if e == nil || e.calledAt.Load() == 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(e.calledAt.Load()), true
}

// KnowsEngine says whether this node has read what the engine in force offers. Until then no page
// opens here.
func (s *Service) KnowsEngine() bool {
	engine, ok := s.engine()
	if !ok {
		return false
	}
	_, err := engine.FramePage(checkPageOf(neededTypes[0]))
	return err == nil
}

// ReadEngine asks the engine in force what it offers. Without an engine it does nothing.
func (s *Service) ReadEngine(ctx context.Context) error {
	engine, ok := s.engine()
	if !ok {
		return nil
	}
	return engine.Discover(ctx)
}

// CheckEngine asks the engine in force what it offers, and makes it call Kenwerk once. Whether that
// call arrives shows in LastProvedCall of the node that gets it. The error is for the server's log
// and holds nothing the engine sent.
func (s *Service) CheckEngine(ctx context.Context) (Reason, error) {
	engine, ok := s.engine()
	if !ok {
		return ReasonUnreachable, ErrNoEngine
	}
	if err := engine.Discover(ctx); err != nil {
		if errors.Is(err, errNoProofKey) {
			return ReasonNoProofKey, err
		}
		return ReasonUnreachable, err
	}
	for _, extension := range neededTypes {
		if _, err := engine.FramePage(checkPageOf(extension)); err != nil {
			return ReasonMissingTypes, fmt.Errorf("officedocs: the engine does not edit %s", extension)
		}
	}
	if err := engine.CallBack(ctx); err != nil {
		return ReasonUnreachable, err
	}
	return "", nil
}

func checkPageOf(extension string) FrameRequest {
	return FrameRequest{Extension: extension, Mode: ModeEdit, File: fileOfCheck}
}

// CallBack implements Engine. It opens the page of the engine as a browser would, with a token that
// Kenwerk never made: the engine then asks Kenwerk about the file and proves who it is.
func (w *WOPI) CallBack(ctx context.Context) error {
	page, err := w.FramePage(checkPageOf(neededTypes[0]))
	if err != nil {
		return err
	}
	raw, err := newToken()
	if err != nil {
		return err
	}
	form := url.Values{}
	for name, value := range w.OpenToken(raw, time.Now().Add(checkTokenLife)) {
		form.Set(name, value)
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.engineAddress+page, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("officedocs: opening a page of the engine: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("officedocs: opening a page of the engine: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("officedocs: a page of the engine answered %d", resp.StatusCode)
	}
	return nil
}

// Proved implements Engine: it checks the signature of the call against the keys Kenwerk has, and
// never asks the engine, so that a stranger cannot make Kenwerk call it.
func (w *WOPI) Proved(call IncomingCall) bool {
	known := w.found.Load()
	if known == nil || !strings.HasPrefix(call.RequestURI, FilesPath) {
		return false
	}
	signed, err := readProof(call.Header, call.Token, w.hostAddress+call.RequestURI, time.Now())
	return err == nil && known.keys.proves(signed)
}

// refuseUnknown refuses a call with a token Kenwerk never made. One that the engine proved shows
// that it reaches Kenwerk; when it asks for the file of a check, it is the answer to CheckEngine and
// no trouble for the audit log.
func (s *Service) refuseUnknown(ctx context.Context, e *engineInForce, in IncomingCall, c refusedCall) error {
	refusal := refused(http.StatusUnauthorized, reasonUnknownToken)
	if e.engine.Proved(in) {
		e.noteCall()
		if in.File == fileOfCheck {
			return refusal
		}
	}
	return s.noteRefusal(ctx, c, refusal)
}
