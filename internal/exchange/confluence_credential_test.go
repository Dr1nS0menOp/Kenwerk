// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/keys"
)

// syntheticToken stands for a token. It is no key and looks like none.
const syntheticToken = "synthetic-token-for-tests"

func testKeyring(t *testing.T) *keys.Keyring {
	t.Helper()
	k, err := keys.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// scopeOf is a scope of a run, an owner and a site, for these tests.
func scopeOf(run, owner uuid.UUID, site string) connectionScope {
	return connectionScope{run: run, owner: owner, site: site}
}

// A credential is bound to the run, the owner and the site it was sealed for: a sealed value copied to
// the row of another run does not open there, and neither does one in a row whose owner or site was
// changed (SEC-356).
func TestACredentialSealedForOneRunOwnerAndSiteDoesNotOpenForAnother(t *testing.T) {
	k := testKeyring(t)
	run, owner, site := uuid.New(), uuid.New(), "https://example.atlassian.net"
	sealed, err := sealSiteCredential(k, scopeOf(run, owner, site), siteCredential{Email: "a@example.com", Token: syntheticToken})
	if err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]connectionScope{
		"another run":   scopeOf(uuid.New(), owner, site),
		"another owner": scopeOf(run, uuid.New(), site),
		"another site":  scopeOf(run, owner, "https://other.atlassian.net"),
	} {
		if _, err := openSiteCredential(k, other, sealed); err == nil {
			t.Fatalf("a credential sealed for one run, owner and site opened for %s", name)
		}
	}
	got, err := openSiteCredential(k, scopeOf(run, owner, site), sealed)
	if err != nil || got.Token != syntheticToken || got.Email != "a@example.com" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestASealedCredentialHoldsNeitherTheTokenNorTheAddress(t *testing.T) {
	k := testKeyring(t)
	for _, cascade := range []bool{false, true} {
		if cascade {
			k.SealInCascadeFromNowOn()
		}
		sealed, err := sealSiteCredential(k, scopeOf(uuid.New(), uuid.New(), "https://example.atlassian.net"), siteCredential{Email: "a@example.com", Token: syntheticToken})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(sealed, []byte(syntheticToken)) || bytes.Contains(sealed, []byte("a@example.com")) {
			t.Fatalf("the sealed credential holds its plain text (cascade %v)", cascade)
		}
	}
}

func TestAValueThatIsNoCredentialDoesNotOpen(t *testing.T) {
	k := testKeyring(t)
	scope := scopeOf(uuid.New(), uuid.New(), "https://example.atlassian.net")
	if _, err := openSiteCredential(k, scope, []byte("not sealed")); err == nil {
		t.Fatal("a value that was never sealed opened")
	}
	other, err := k.Seal([]byte("[]"), scope.context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openSiteCredential(k, scope, other); err == nil {
		t.Fatal("a sealed value that is no credential opened")
	}
}

func TestACredentialPrintsAsNothing(t *testing.T) {
	c := siteCredential{Email: "a@example.com", Token: syntheticToken}
	for _, got := range []string{c.String(), c.GoString()} {
		if strings.Contains(got, syntheticToken) || strings.Contains(got, "a@example.com") {
			t.Fatalf("the credential prints as %q", got)
		}
	}
}
