// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/webhooks"
)

// What the client says of a failed call holds the whole address, and the address of a chat service
// is a secret. A failure leaves with words of ours and never with the address (spec 121, PLT-182).
func TestAFailedCallNeverCarriesItsAddress(t *testing.T) {
	address := "https://hooks.example.com/services/T0SECRETTOKEN"
	for name, cause := range map[string]error{
		"no answer": &url.Error{Op: "Post", URL: address, Err: errors.New("dial tcp 203.0.113.9:443: connect: connection refused")},
		"refused":   &url.Error{Op: "Post", URL: address, Err: outward.ErrRefused},
		"timeout":   &url.Error{Op: "Post", URL: address, Err: context.DeadlineExceeded},
	} {
		got := callFailed(context.Background(), cause)
		refusal, ok := apperr.As(got)
		if !ok {
			t.Errorf("%s: the failure is not one of ours: %v", name, got)
			continue
		}
		if strings.Contains(refusal.Error(), "T0SECRETTOKEN") || strings.Contains(refusal.Error(), "hooks.example.com") {
			t.Errorf("%s: the failure carries the address: %v", name, refusal)
		}
	}
}

func TestAFailureOfOurOwnKeepsItsWordsAndTheEndOfTheContextIsTheContexts(t *testing.T) {
	ours := apperr.Invalid("An administrator must allow this host first, under Outgoing calls.")
	if got := callFailed(context.Background(), ours); got != error(ours) {
		t.Errorf("a refusal of ours was changed: %v", got)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if got := callFailed(ended, errors.New("Post https://hooks.example.com/x: context canceled")); !errors.Is(got, context.Canceled) {
		t.Errorf("the end of the context was hidden: %v", got)
	}
}

func TestACallIdDependsOnlyOnTheRunAndTheStep(t *testing.T) {
	run := uuid.MustParse("01a26f01-0555-7464-8ebc-ff0dbe62a7f7")
	first, tryAgain := messageID(run, "0:abc"), messageID(run, "0:abc")
	if first != tryAgain {
		t.Error("a run tried again must send the same id")
	}
	if messageID(run, "0:abc") == messageID(run, "1:abc") || messageID(run, "0:abc") == messageID(uuid.New(), "0:abc") {
		t.Error("a step or a run that differs must send another id")
	}
	if !strings.HasPrefix(messageID(run, "0"), "msg_") {
		t.Errorf("an id of the form of the specification: %q", messageID(run, "0"))
	}
}

func TestEveryKeyThatStillSignsMakesASignatureOfTheCall(t *testing.T) {
	at := time.Unix(1_765_000_000, 0)
	body := []byte(`{"a":1}`)
	current, replaced := []byte("current secret of 32 bytes......"), []byte("replaced secret of 32 bytes.....")
	one := signedHeaders([][]byte{current}, "msg_x", at, body)
	two := signedHeaders([][]byte{current, replaced}, "msg_x", at, body)
	if one["webhook-id"] != "msg_x" || one["webhook-timestamp"] != "1765000000" {
		t.Fatalf("headers %v", one)
	}
	if one["webhook-signature"] != webhooks.Sign(current, "msg_x", at, body) {
		t.Errorf("one secret makes one signature: %q", one["webhook-signature"])
	}
	want := webhooks.Sign(current, "msg_x", at, body) + " " + webhooks.Sign(replaced, "msg_x", at, body)
	if two["webhook-signature"] != want {
		t.Errorf("two secrets make two signatures, the current one first: %q", two["webhook-signature"])
	}
}

func TestAChatCallSendsItsTextAsJSONAndAWebhookItsBodyFilledIn(t *testing.T) {
	chat, err := callBody(Action{Type: ActChat, Text: "Hi {page.title}"}, map[string]string{"page.title": `A "b"`})
	if err != nil || string(chat) != `{"text":"Hi A \"b\""}` {
		t.Errorf("chat body %s %v", chat, err)
	}
	if _, err := callBody(Action{Type: ActWebhook, Body: `not json`}, nil); err == nil {
		t.Error("a body that is not JSON was accepted")
	}
}
