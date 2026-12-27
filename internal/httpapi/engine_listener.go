// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/tracing"
)

// The listener of the office engine (spec 126, 5.4). The engine calls it server to server to read
// and save the files people have open in it. It has a router of its own, so none of its routes can
// answer where people and the internet are, and it reads no cookie and no API token.

// engineTransferLimit bounds how long one call may take to read or send a file.
const engineTransferLimit = 10 * time.Minute

// maxConflictBody is how much of a refused file is read before the answer goes out. An engine that
// is still sending may not read an answer, and would not learn why its save was refused.
const maxConflictBody = 100 << 20

// statusChangedOutside is the code by which the engine knows that a file changed outside it, and
// asks its people what to do (D28).
const statusChangedOutside = 1010

// engineContents ends the address of the bytes of a file, to read or to save.
const engineContents = "/contents"

type engineCallKey struct{}

func (s *Server) buildEngineListener() {
	s.engineRouter = newRouter(s.enforce, nil)
	s.registerEngineRoutes(s.engineRouter)
	var traced []func(http.Handler) http.Handler
	if tracing.On() {
		traced = append(traced, tracing.Middleware)
	}
	s.engineHandler = chain(s.engineRouter, append(traced,
		withRequestID,
		withMetrics(s.requests),
		// No proxy stands in front of this listener, so no header may name another address.
		withClientIP(nil),
		withLogAndRecover(s.deps.Log),
		s.withEngineInForce,
		s.admission.engineMiddleware,
		withAcquireLimit,
		withQueryLimit,
		withSecurityHeaders(false),
		withPermissionMemo,
		s.withMaintenance,
	)...)
}

func (s *Server) registerEngineRoutes(r *Router) {
	// No session on any of these: the engine calls for the people who have a file open. The token of
	// each call names the person, and requireEngineCall checks it before the handler runs.
	r.HandleFunc("GET "+officedocs.FilesPath+"{file}", WopiToken(), s.handleEngineInfo)
	r.HandleFunc("GET "+officedocs.FilesPath+"{file}"+engineContents, WopiToken(), s.handleEngineRead)
	r.HandleFunc("POST "+officedocs.FilesPath+"{file}"+engineContents, WopiToken(), s.handleEngineSave)
	r.HandleFunc("POST "+officedocs.FilesPath+"{file}", WopiToken(), s.handleEngineLock)
}

// EngineHandler answers the office engine, on a listener of its own.
func (s *Server) EngineHandler() http.Handler { return s.engineHandler }

// EngineRoutes lists the routes of that listener with their access rules.
func (s *Server) EngineRoutes() []Route { return s.engineRouter.Routes() }

// withEngineInForce answers "not found" to everything while no engine is in force. It stands before
// the router, which would tell a known path apart from an unknown one.
func (s *Server) withEngineInForce(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Office == nil || !s.deps.Office.HasEngine() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireEngineCall lets a call through only when the module took it for a call of the engine for a
// person who may view the file.
func (s *Server) requireEngineCall(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call, err := s.deps.Office.Authenticate(r.Context(), officedocs.IncomingCall{Token: engineToken(r.URL.Query()),
			File: r.PathValue("file"), RequestURI: r.RequestURI, Header: r.Header}, metaFrom(r))
		if err != nil {
			s.failEngine(w, r, err)
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), engineCallKey{}, call)))
	})
}

// engineToken is the token of a call. A call that names two is no call of the engine.
func engineToken(query url.Values) string {
	if tokens := query["access_token"]; len(tokens) == 1 {
		return tokens[0]
	}
	return ""
}

func engineCallFrom(r *http.Request) *officedocs.Call {
	call, _ := r.Context().Value(engineCallKey{}).(*officedocs.Call)
	return call
}

// failEngine answers the engine with a status and no words about why.
func (s *Server) failEngine(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *officedocs.Refusal
	var conflict *officedocs.LockConflict
	switch {
	case errors.As(err, &refusal):
		w.WriteHeader(refusal.Status)
	case errors.As(err, &conflict):
		w.Header().Set("X-WOPI-Lock", conflict.Held)
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, officedocs.ErrChanged):
		writeJSON(w, http.StatusConflict, map[string]int{"COOLStatusCode": statusChangedOutside})
	case errors.Is(err, officedocs.ErrBadLock):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, officedocs.ErrNoEngine):
		w.WriteHeader(http.StatusNotFound)
	default:
		s.failEngineExpected(w, r, err)
	}
}

// failEngineExpected answers the errors every module gives: with their status, or as an error of the
// server when they are not expected.
func (s *Server) failEngineExpected(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := apperr.As(err)
	if !ok {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(statusOf(e.Kind))
}

type engineFileInfo struct {
	BaseFileName               string
	OwnerID                    string `json:"OwnerId"`
	UserID                     string `json:"UserId"`
	UserFriendlyName           string
	Size                       int64
	Version                    string
	LastModifiedTime           string
	UserCanWrite               bool
	UserCanNotWriteRelative    bool
	SupportsLocks              bool
	SupportsGetLock            bool
	SupportsUpdate             bool
	SupportsExtendedLockLength bool
	PostMessageOrigin          string
}

func (s *Server) handleEngineInfo(w http.ResponseWriter, r *http.Request) {
	info, err := s.deps.Office.Info(r.Context(), engineCallFrom(r))
	if err != nil {
		s.failEngine(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, engineFileInfo{
		BaseFileName: info.Filename, OwnerID: info.OwnerID.String(), UserID: info.UserID.String(), UserFriendlyName: info.UserName,
		Size: info.Size, Version: strconv.Itoa(info.Version), LastModifiedTime: officedocs.Stamp(info.StoredAt),
		UserCanWrite: info.MayEdit, UserCanNotWriteRelative: true,
		SupportsLocks: true, SupportsGetLock: true, SupportsUpdate: true, SupportsExtendedLockLength: true,
		PostMessageOrigin: s.deps.Config.PublicOrigin(),
	})
}

func (s *Server) handleEngineRead(w http.ResponseWriter, r *http.Request) {
	file, err := s.deps.Office.Contents(r.Context(), engineCallFrom(r))
	if err != nil {
		s.failEngine(w, r, err)
		return
	}
	defer func() { _ = file.Close() }()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(engineTransferLimit))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	w.Header().Set("X-WOPI-ItemVersion", strconv.Itoa(file.Version))
	if _, err := io.Copy(w, file); err != nil {
		// The length is sent already, so the engine sees by the missing bytes that the file is not whole.
		s.deps.Log.Warn("sending a file to the office engine failed", "error", logText(err.Error()), "request_id", RequestIDFrom(r.Context()))
	}
}

func (s *Server) handleEngineSave(w http.ResponseWriter, r *http.Request) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(engineTransferLimit))
	_ = controller.SetWriteDeadline(time.Now().Add(engineTransferLimit + time.Minute))
	saved, err := s.deps.Office.Save(r.Context(), engineCallFrom(r), officedocs.SaveRequest{Body: r.Body,
		Lock: r.Header.Get("X-WOPI-Lock"), LoadedStamp: r.Header.Get("X-COOL-WOPI-Timestamp"), Cause: engineSaveCause(r)})
	if err != nil {
		var conflict *officedocs.LockConflict
		if errors.Is(err, officedocs.ErrChanged) || errors.As(err, &conflict) {
			_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxConflictBody))
		}
		s.failEngine(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"LastModifiedTime": officedocs.Stamp(saved.StoredAt)})
}

// engineSaveCause reads why the engine saves. The save at the end can be an automatic one too, and
// then the end counts.
func engineSaveCause(r *http.Request) officedocs.SaveCause {
	if r.Header.Get("X-COOL-WOPI-IsExitSave") == "true" {
		return officedocs.SaveAtExit
	}
	if r.Header.Get("X-COOL-WOPI-IsAutosave") == "true" {
		return officedocs.SaveAutomatic
	}
	return officedocs.SaveAsked
}

// handleEngineLock answers every call about a file that is not its bytes; a header names which. What
// Kenwerk does in its own screens, such as a rename or a copy, the engine may not ask for.
func (s *Server) handleEngineLock(w http.ResponseWriter, r *http.Request) {
	office, call, value := s.deps.Office, engineCallFrom(r), r.Header.Get("X-WOPI-Lock")
	var err error
	switch r.Header.Get("X-WOPI-Override") {
	case "LOCK":
		err = office.Lock(r.Context(), call, value)
	case "REFRESH_LOCK":
		err = office.RefreshLock(r.Context(), call, value)
	case "UNLOCK":
		err = office.Unlock(r.Context(), call, value)
	case "UNLOCK_AND_RELOCK":
		err = office.Relock(r.Context(), call, r.Header.Get("X-WOPI-OldLock"), value)
	case "GET_LOCK":
		var held string
		if held, err = office.CurrentLock(r.Context(), call); err == nil {
			w.Header().Set("X-WOPI-Lock", held)
		}
	default:
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	if err != nil {
		s.failEngine(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}
