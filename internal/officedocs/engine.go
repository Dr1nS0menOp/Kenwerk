// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"net/http"
	"regexp"
	"time"
)

// Mode is what a token lets its person do with a file.
type Mode string

// The modes of a token.
const (
	ModeView Mode = "view"
	ModeEdit Mode = "edit"
)

// Engine is an office program that opens files in the browser and calls Kenwerk to read and save
// them (spec 126, 4.3a). An adapter knows the protocol of its engine; tokens, rights, locks, saving
// and the audit are the module's own, so they hold for every engine in the same way.
type Engine interface {
	// Discover reads what the engine offers and the keys that prove its calls. Until it has
	// succeeded once, no page opens and no call is taken.
	Discover(ctx context.Context) error
	// FramePage gives the path and query of the engine's page that opens a file. It answers from
	// what Discover read, so a person's request never waits for the engine.
	FramePage(in FrameRequest) (string, error)
	// OpenToken gives the form fields that hand a token to the engine's page.
	OpenToken(raw string, expires time.Time) map[string]string
	// Incoming returns nil when a call was made by this engine.
	Incoming(ctx context.Context, call IncomingCall) error
	// Proved says the same from what Kenwerk already knows, without asking the engine.
	Proved(call IncomingCall) bool
	// CallBack makes the engine call Kenwerk once, about a file that does not exist.
	CallBack(ctx context.Context) error
	// RelayPaths matches the paths a browser may reach on the engine.
	RelayPaths() *regexp.Regexp
}

// FrameRequest is what a person opens in the engine.
type FrameRequest struct {
	// Extension is the file's, in lower case and without its dot.
	Extension string
	Mode      Mode
	// File is the name the engine calls Kenwerk with.
	File string
}

// IncomingCall is a call to the listener of the engine, as it came in.
type IncomingCall struct {
	// Token is the value of the call's access token, and File the file its address names.
	Token string
	File  string
	// RequestURI is the path and query exactly as sent, because that is what the engine signed.
	RequestURI string
	Header     http.Header
}
