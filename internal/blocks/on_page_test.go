// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"context"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Whoever adds a kind of block says which scope covers what it shows.
func TestEveryKindWithAnAnswerNamesItsScope(t *testing.T) {
	for _, kind := range Kinds() {
		if blockScopes[kind] == "" {
			t.Errorf("%s has no scope in blockScopes", kind)
		}
	}
}

// A kind whose scope nobody named gives no answer, whatever the credential holds.
func TestAKindWithoutAScopeIsNotAnswered(t *testing.T) {
	const kind = "kind_of_a_later_release"
	handlers[kind] = func(context.Context, reader) (Answer, error) {
		t.Error("the block was answered")
		return Answer{}, nil
	}
	t.Cleanup(func() { delete(handlers, kind) })
	everything := func(string) bool { return true }
	got, err := (&Service{}).onPage(context.Background(), identity.Caller{}, Request{Kind: kind}, everything, &budget{cost: 1, bytes: 1})
	if err != nil || got.NoAnswer != NoAnswerRefused || got.Answer != nil {
		t.Errorf("%+v %v", got, err)
	}
}
