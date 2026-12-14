// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/google/uuid"
)

// danger says how much harm a step can do to what others rely on (PLT-177, spec 121). A zero
// danger is no entry at all, so a type that is not in actionKinds is no type.
type danger int

const (
	safeStep danger = iota + 1
	dangerousStep
	// copyStep is safe in the page's own space and dangerous into another one: what the copy
	// lets others read, and who owns it, is decided by that other space.
	copyStep
)

// actionKinds is the one list of action types. A type that is not here is refused by
// Action.problem, and one that is here is safe or dangerous in words: nothing can be added
// without that choice (TestEveryActionTypeIsSafeOrDangerous).
var actionKinds = map[string]danger{
	// The loop itself does nothing: each step inside it is judged where it stands (walkSteps).
	ActFind:           safeStep,
	ActTemplate:       safeStep,
	ActCopy:           copyStep,
	ActMove:           dangerousStep,
	ActArchive:        dangerousStep,
	ActDelete:         dangerousStep,
	ActRestrict:       dangerousStep,
	ActAddLabel:       safeStep,
	ActDropLabel:      safeStep,
	ActStatus:         safeStep,
	ActOwner:          dangerousStep,
	ActComment:        safeStep,
	ActWatch:          safeStep,
	ActUnwatch:        safeStep,
	ActNotify:         safeStep,
	ActMail:           dangerousStep,
	ActTask:           safeStep,
	ActWebhook:        dangerousStep,
	ActChat:           dangerousStep,
	ActRename:         safeStep,
	ActUnarchive:      safeStep,
	ActSetReview:      safeStep,
	ActAskApproval:    safeStep,
	ActCommentsClosed: safeStep,
}

// DangerousStep names a step that the guard of PLT-178 is about: its place and its type, so
// a screen can say which in words.
type DangerousStep struct {
	// Step is the number of the step at the top: the For each step itself for a step of its arm.
	Step int `json:"step"`
	// Where is the place of the step as a problem names it: step/2, or step/2/step/0 inside the
	// arm of the For each step at 2. The screen finds the card by it.
	Where string `json:"where"`
	Type  string `json:"type"`
}

// dangerous says whether this step is dangerous in a rule of this space (nil: of the
// instance). A type nobody has judged is dangerous: no entry means no trust.
func (a Action) dangerous(ruleSpace *uuid.UUID) bool {
	// The loop itself does nothing: each step inside it is judged where it stands (walkSteps).
	if a.Type == ActForEach {
		return false
	}
	switch actionKinds[a.Type] {
	case safeStep:
		return false
	case copyStep:
		return a.copiesElsewhere(ruleSpace)
	}
	return true
}

// copiesElsewhere says whether a copy may land in another space than its page's. A rule of a
// space acts only on pages of that space, and a copy without a space of its own stays in the
// page's, below a parent that pages.Copy then requires to be in that space too. A rule of the
// instance cannot know the page's space, so any space it names counts as another.
func (a Action) copiesElsewhere(ruleSpace *uuid.UUID) bool {
	if a.SpaceID == nil {
		return false
	}
	return ruleSpace == nil || *a.SpaceID != *ruleSpace
}

// inSweep says whether a step runs for every page of a scope, which makes a page step
// dangerous (PLT-177). Nothing sweeps yet: wave AU13 builds the sweep over a *for each* step
// and answers true here for the page steps inside one, so the guard counts them without
// another change to it.
func (Definition) inSweep(stepAt) bool { return false }

// dangerousSteps lists the dangerous steps of a definition, in order, for a rule of this
// space (nil: of the instance), the steps inside the arm of a For each step as well: it goes
// through each page of a set, so a step in it does more than the same step at the top. It is
// never nil, so it reads as a list in JSON.
func (d Definition) dangerousSteps(ruleSpace *uuid.UUID) []DangerousStep {
	out := []DangerousStep{}
	d.walkSteps(func(at stepAt) {
		if at.action.dangerous(ruleSpace) || d.inSweep(at) {
			out = append(out, DangerousStep{Step: at.index, Where: at.where, Type: at.action.Type})
		}
	})
	return out
}

// allSteps names every step of the rule, dangerous or not: what the holder of a rule that someone
// else changed confirms before it runs again (spec 121, D125).
func (d Definition) allSteps() []DangerousStep {
	out := []DangerousStep{}
	d.walkSteps(func(at stepAt) {
		out = append(out, DangerousStep{Step: at.index, Where: at.where, Type: at.action.Type})
	})
	return out
}

// guardHash names what a dry run and its confirmation are about: the steps, and who holds
// the rule, because the account's rights decide what the steps do. Another definition,
// another account or another owner is another hash, so each asks again (PLT-178). The
// definition is hashed as it is stored, after checkSpaces made it so.
func guardHash(d Definition, owner, account uuid.UUID) (string, error) {
	raw, err := json.Marshal(struct {
		Definition Definition `json:"definition"`
		// Format is worked out from the definition, but a format that a later wave derives from
		// more than the definition must still ask again, so the hash names it.
		Format  int       `json:"format"`
		Owner   uuid.UUID `json:"owner"`
		Account uuid.UUID `json:"account"`
	}{d, d.Format(), owner, account})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
