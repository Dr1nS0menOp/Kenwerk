// SPDX-License-Identifier: Apache-2.0

// Package worktask is the requests the console makes of the worker (spec 118, wave CS2b, spec 075
// chapter 05 and 06): the table ops.tasks, the three tiers of guard, the code and the seal that
// confirm a task of the third tier, and the claims by which the worker takes one. The server
// writes a request, enters a code and cancels; the worker, as the owner of the tables, does the
// rest. The tasks of documents are another module (internal/tasks), so this one has its own name.
package worktask

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Tier is how guarded a request is (CSL-450 to CSL-452).
type Tier int

// The three tiers. The tier of a kind is fixed in code, and judged by the direction of what the
// request changes: raising audit retention is the second tier, lowering it the third (CSL-453).
const (
	// TierSession is an administrator with a session, audited. For what is harmless, bounded or
	// undone by itself.
	TierSession Tier = 1
	// TierFreshLogin is a system administrator with a fresh login, audited and mailed to every
	// system administrator. For what is reversible but changes how the installation runs.
	TierFreshLogin Tier = 2
	// TierCode is a system administrator with a fresh login, a second factor for this request and
	// the code from the worker's log, mailed to every system administrator. For what removes
	// history or a way back.
	TierCode Tier = 3
)

// Valid says whether t is one of the three tiers.
func (t Tier) Valid() bool { return t >= TierSession && t <= TierCode }

// Params are the parameters of a request, as JSON.
type Params = json.RawMessage

// Kind is one kind of task: what the route may ask for, and what the worker may do (CSL-405). The
// route, the worker and the tests read the same list, so the tier of a kind is in one place
// (CSL-453).
type Kind struct {
	// Name is the kind as the table holds it: lower case letters, digits and underscores.
	Name string
	// Judge validates params and says the tier of this request. A request that params make more
	// dangerous than another of the kind, such as a lower number of backups kept, is a higher
	// tier. It never trusts the params: both the server and the worker call it (CSL-409).
	Judge func(params Params) (Tier, error)
	// Highest is the most guarded tier Judge ever answers. A worker without a backup key makes no
	// code, so it offers no kind whose Highest is the third tier (CSL-433).
	Highest Tier
	// Words says in a sentence what the request does, such as "remove 12 backups". It is shown in
	// the console, in the mails and in the line the worker writes for the code (CSL-432), so it
	// names no path, address or secret.
	Words func(params Params) string
	// Limit is how long a claim lasts and how long the task may run (CSL-407, CSL-423).
	Limit time.Duration
	// Every is how often the kind may be asked for: a request within Every of the last one of the
	// kind is refused with the time of the next (CSL-408). Zero means no limit.
	Every time.Duration
	// Run does the task. Only the worker needs it; a server that knows the kind to validate it
	// leaves it out.
	Run func(ctx context.Context, t *Running) error
}

var kindName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Kinds is the list of the kinds a process knows.
type Kinds struct {
	list []Kind
}

// NewKinds checks and holds kinds. Kenwerk has no kind of its own before waves CS3 to CS5, so the
// list of a running installation is empty and every request is refused as unknown; tests make
// their own.
func NewKinds(kinds ...Kind) (Kinds, error) {
	var out Kinds
	for _, k := range kinds {
		switch {
		case !kindName.MatchString(k.Name):
			return Kinds{}, fmt.Errorf("worktask: %q is not a name for a kind of task", k.Name)
		case k.Judge == nil || k.Words == nil:
			return Kinds{}, fmt.Errorf("worktask: the kind %s says neither its tier nor its words", k.Name)
		case !k.Highest.Valid():
			return Kinds{}, fmt.Errorf("worktask: the kind %s does not say its highest tier", k.Name)
		case k.Limit <= 0:
			return Kinds{}, fmt.Errorf("worktask: the kind %s has no limit to its claim", k.Name)
		case out.Find(k.Name) != nil:
			return Kinds{}, fmt.Errorf("worktask: the kind %s is listed twice", k.Name)
		}
		out.list = append(out.list, k)
	}
	return out, nil
}

// ReleaseKinds is the list of kinds of this release: none, until waves CS3 to CS5 add theirs (spec
// 118, D25). Every process that serves or runs tasks starts from it.
func ReleaseKinds() Kinds { return Kinds{} }

// Find is the kind named name, or nil.
func (ks Kinds) Find(name string) *Kind {
	i := slices.IndexFunc(ks.list, func(k Kind) bool { return k.Name == name })
	if i < 0 {
		return nil
	}
	return &ks.list[i]
}

// Names lists the kinds, in the order they were given.
func (ks Kinds) Names() []string {
	out := make([]string, 0, len(ks.list))
	for _, k := range ks.list {
		out = append(out, k.Name)
	}
	return out
}

// ErrUnknownKind is a request or a row for a kind this process does not know (CSL-409).
var ErrUnknownKind = errors.New("worktask: no such kind of task")

// Judge validates params for the kind named name and says the tier of the request. Params
// are canonical in the answer, so the same request always gives the same bytes.
func (ks Kinds) Judge(name string, params Params) (Params, Tier, error) {
	k := ks.Find(name)
	if k == nil {
		return nil, 0, ErrUnknownKind
	}
	canon, err := Canonical(params)
	if err != nil {
		return nil, 0, err
	}
	tier, err := k.Judge(canon)
	if err != nil {
		return nil, 0, err
	}
	if !tier.Valid() || tier > k.Highest {
		return nil, 0, fmt.Errorf("worktask: the kind %s judged tier %d, above its highest, %d", name, tier, k.Highest)
	}
	return canon, tier, nil
}

// Canonical writes params as JSON with sorted keys and no white space, so the seal and the code
// do not depend on the order in which the database hands the keys back. No params is {}.
func Canonical(params Params) (Params, error) {
	if len(params) == 0 {
		return Params("{}"), nil
	}
	var v map[string]any
	if err := json.Unmarshal(params, &v); err != nil || v == nil {
		return nil, errors.New("worktask: params are a JSON object")
	}
	// Marshalling a map sorts its keys.
	out, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// message is what the code and the seal are made over: the id, the kind and the SHA-256 of the
// params (CSL-430), so a change of any of them after the code was given means another code.
func message(id uuid.UUID, kind string, params Params) []byte {
	sum := sha256.Sum256(params)
	out := append([]byte{}, id[:]...)
	out = append(out, kind...)
	out = append(out, 0)
	return append(out, sum[:]...)
}
