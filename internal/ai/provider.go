// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"net"
)

// Prompt is what goes to the AI: how to write, and the request of the person with the text of the
// pages they chose. Nothing else leaves the installation.
type Prompt struct {
	Instructions string
	Text         string
}

// Provider is one family of AI interface (spec 127, "The provider interface"). Write sends the
// prompt in one call and gives emit each piece of the answer as it comes. It returns nil only for an
// answer that is whole, with the name of the model that wrote it, and otherwise a Failure. When emit
// refuses a piece, Write stops the call and returns that error.
type Provider interface {
	Write(ctx context.Context, p Prompt, emit func(piece string) error) (model string, err error)
}

// Failure is why there is no whole answer. It carries nothing of what the provider said, so it can
// be shown, logged and audited (spec 127, D91).
type Failure string

// The ways a request ends without a whole answer.
const (
	FailStopped     Failure = "ai_stopped"
	FailKey         Failure = "ai_key_refused"
	FailLimit       Failure = "ai_provider_limit"
	FailTimeout     Failure = "ai_timeout"
	FailUnreachable Failure = "ai_not_reachable"
	FailUnknown     Failure = "ai_unknown_model"
	FailRefused     Failure = "ai_refused"
	FailAnswer      Failure = "ai_bad_answer"
	FailBroken      Failure = "ai_broken_off"
	FailCut         Failure = "ai_cut_short"
	FailFiltered    Failure = "ai_filtered"
	FailTooLong     Failure = "ai_too_long"
	FailEmpty       Failure = "ai_empty"
)

var failureWords = map[Failure]string{
	FailStopped:     "The writing was stopped. No page was made.",
	FailKey:         "The AI refused the key of this installation. An administrator can check the connection.",
	FailLimit:       "The AI has reached a limit at its provider. Try again later.",
	FailTimeout:     "The AI took too long. Try again, or ask for something shorter.",
	FailUnreachable: "The AI does not answer now. Try again later.",
	FailUnknown:     "The AI does not know this address or model. The address may miss its version, such as /v1, or the model name is unknown. An administrator can check the connection.",
	FailRefused:     "The AI did not take the request. It may be too long for this model.",
	FailAnswer:      "The AI gave an answer that Kenwerk cannot use. Try again.",
	FailBroken:      "The answer broke off before it was whole. Try again.",
	FailCut:         "The AI reached the longest answer it gives, so the text is not whole. Ask for something shorter.",
	FailFiltered:    "The provider of the AI held back a part of the answer.",
	FailTooLong:     "The answer is longer than Kenwerk takes. Ask for something shorter.",
	FailEmpty:       "The AI gave an empty answer. Try again.",
}

// Message is the failure in words for a person.
func (f Failure) Message() string { return failureWords[f] }

func (f Failure) Error() string { return "ai: " + string(f) }

// callFailure names why a call or the reading of its answer failed. The error itself can hold the
// address and what came back, so it is never passed on.
func callFailure(ctx context.Context, err error) Failure {
	var timeout net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return FailStopped
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return FailTimeout
	}
	return FailUnreachable
}
