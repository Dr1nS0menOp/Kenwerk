// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"testing"
)

func TestANewPasswordCannotHoldTheNameOfTheProduct(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	of := func(candidate string) newPassword {
		return newPassword{password: candidate, email: "sam@example.org", name: "Sam Rivera"}
	}
	if err := s.validateNewPassword(ctx, of("my Kenwerk account 2026")); err == nil {
		t.Fatal("a password with the product's name was accepted")
	}
	if err := s.validateNewPassword(ctx, of("a quiet river through the hills")); err != nil {
		t.Fatalf("an ordinary password was refused: %v", err)
	}
}

// SEC-106: the names of the instance and the organisation, the words given with a new account,
// and the labels of the address's domain are context too (ASVS 6.1.2, 6.2.11).
func TestANewPasswordCannotHoldTheNamesOfTheSiteOrTheDomain(t *testing.T) {
	s := &Service{contextWords: func(context.Context) ([]string, error) { return []string{"Northwind Wiki", "Fabrikam"}, nil }}
	ctx := context.Background()
	in := func(candidate string, extra ...string) newPassword {
		return newPassword{password: candidate, email: "sam@contoso.example", name: "Sam Rivera", extra: extra}
	}
	for _, bad := range []newPassword{
		in("the northwind river at night"),
		in("fabrikam keeps all its pages"),
		in("contoso keeps all its pages"),
		in("tailspin keeps all its pages", "Tailspin Toys"),
	} {
		if err := s.validateNewPassword(ctx, bad); err == nil {
			t.Errorf("%q was accepted", bad.password)
		}
	}
	if err := s.validateNewPassword(ctx, in("a quiet river through the hills")); err != nil {
		t.Fatalf("an ordinary password was refused: %v", err)
	}
	broken := &Service{contextWords: func(context.Context) ([]string, error) { return nil, errors.New("down") }}
	if err := broken.validateNewPassword(ctx, in("a quiet river through the hills")); err == nil {
		t.Fatal("a password was taken while the names of the site could not be read")
	}
}
