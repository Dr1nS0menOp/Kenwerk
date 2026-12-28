// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/kenwerk/kenwerk/internal/ai"
)

// A request that has the AI write lasts as long as the AI writes and holds no connection of the
// database meanwhile. It has a gate of its own, so it takes no place of the people who save, and it
// may take longer than every other request (spec 127, D98).

// aiRetryAfter is after how many seconds a request past the places of the AI may try again.
const aiRetryAfter = "10"

// newAIGate has as many places as an installation can have requests at once, so one node never
// refuses what the administrator allows. Nobody waits: a person sees at once that the AI is busy.
func newAIGate() *gate { return newGate(ai.MaxAtOnce, 0, 0, aiRetryAfter) }

func isAIWrite(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == aiWritePath
}

// serveAI runs next while the request holds a place of the AI, or says that the AI is busy. A request
// inside a message of /mcp or an approved action gives up the place that message holds.
func (a *admission) serveAI(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if !a.ai.enter(r) {
		w.Header().Set("Retry-After", a.ai.retryAfter)
		writeError(w, http.StatusTooManyRequests, ai.ErrAllPlacesTaken.Code, ai.ErrAllPlacesTaken.Message)
		return
	}
	defer a.ai.leave()
	if outer := admittedIn(r.Context()); outer != nil {
		outer.leave()
	}
	next.ServeHTTP(w, r)
}

// admitted is what a request holds while it runs, for the requests made inside it.
type admitted struct {
	// leave gives up its places, once however often it is called.
	leave   func()
	control *http.ResponseController
}

type admittedKey struct{}

func admit(w http.ResponseWriter, r *http.Request, taken []*gate) (*admitted, *http.Request) {
	held := &admitted{control: http.NewResponseController(w), leave: sync.OnceFunc(func() {
		for _, g := range taken {
			g.leave()
		}
	})}
	return held, r.WithContext(context.WithValue(r.Context(), admittedKey{}, held))
}

// admittedIn is the request around the one of ctx, or nil when there is none.
func admittedIn(ctx context.Context) *admitted {
	held, _ := ctx.Value(admittedKey{}).(*admitted)
	return held
}

// giveTime lets a request be answered for d from now, past the limit of every other request. An inner
// request has no connection of its own, so the one of its message gets the time.
func giveTime(w http.ResponseWriter, r *http.Request, d time.Duration) error {
	controls := []*http.ResponseController{http.NewResponseController(w)}
	if outer := admittedIn(r.Context()); outer != nil {
		controls = append(controls, outer.control)
	}
	until := time.Now().Add(d)
	for _, c := range controls {
		if err := c.SetWriteDeadline(until); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	return nil
}
