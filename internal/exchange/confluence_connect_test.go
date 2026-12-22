// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/confluenceapi"
)

const inventedCloudID = "0a1b2c3d-0000-4000-8000-0a1b2c3d4e5f"

func TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused(t *testing.T) {
	for _, address := range []string{
		"",
		"example.atlassian.net",                           // no scheme
		"http://example.atlassian.net",                    // plain http
		"https://example.atlassian.net:8443",              // another port
		"https://user:pw@example.atlassian.net",           // a person in the address
		"https://example.atlassian.net/wiki?x=1",          // a query
		"https://example.atlassian.net/other",             // a path that is no site
		"https://atlassian.net",                           // no site below it
		"https://.atlassian.net",                          // no name before the suffix
		"https://example.atlassian.net.evil.example.com/", // a host that only contains the name
		"https://evilatlassian.net",                       // a host that only ends like it
		"https://example.com",                             // another product
		"https://127.0.0.1",                               // the machine itself
		"https://[::1%25.atlassian.net]",                  // an address with a zone that ends like a site
		"https://exämple.atlassian.net",                   // not ascii
		"https://api.atlassian.com/ex/jira/" + inventedCloudID,
		"https://api.atlassian.com/ex/confluence/not-an-id",
		"https://api.atlassian.com/",
		"https://example.atlassian.net/" + strings.Repeat("a", maxSiteAddress),
	} {
		if base, host, err := siteBase(address, "", false); err == nil {
			t.Errorf("%q was accepted as %q (%q)", address, base, host)
		}
	}
}

func TestTheAddressOfASiteAndOfItsGatewayAreAccepted(t *testing.T) {
	for _, c := range []struct{ address, cloudID, base, host string }{
		{"https://example.atlassian.net", "", "https://example.atlassian.net", "example.atlassian.net"},
		{"https://Example.Atlassian.net/", "", "https://example.atlassian.net", "example.atlassian.net"},
		{"https://example.atlassian.net/wiki", "", "https://example.atlassian.net", "example.atlassian.net"},
		{"  https://example.atlassian.net/wiki/  ", "", "https://example.atlassian.net", "example.atlassian.net"},
		{"https://api.atlassian.com/ex/confluence/" + inventedCloudID, "", "https://api.atlassian.com/ex/confluence/" + inventedCloudID, "api.atlassian.com"},
		{"", inventedCloudID, "https://api.atlassian.com/ex/confluence/" + inventedCloudID, "api.atlassian.com"},
		{"https://example.com", inventedCloudID, "https://api.atlassian.com/ex/confluence/" + inventedCloudID, "api.atlassian.com"},
	} {
		base, host, err := siteBase(c.address, c.cloudID, false)
		if err != nil || base != c.base || host != c.host {
			t.Errorf("%q %q: %q %q %v", c.address, c.cloudID, base, host, err)
		}
	}
}

func TestAnInstallationSetUpForTestsAcceptsAnyHostAndHttp(t *testing.T) {
	base, host, err := siteBase("http://127.0.0.1:8123", "", true)
	if err != nil || base != "http://127.0.0.1:8123" || host != "127.0.0.1" {
		t.Fatalf("%q %q %v", base, host, err)
	}
	if _, _, err := siteBase("ftp://127.0.0.1", "", true); err == nil {
		t.Fatal("a scheme that is no http was accepted")
	}
}

func TestARequestThatHoldsATokenPrintsWithoutIt(t *testing.T) {
	in := SiteRequest{Address: "https://example.atlassian.net", Email: "a@example.com", Token: "synthetic-request-token"}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []string{fmt.Sprintf("%v", in), fmt.Sprintf("%+v", in), fmt.Sprintf("%#v", in), fmt.Sprint(&in), string(body)} {
		if strings.Contains(shown, "synthetic-request-token") {
			t.Fatalf("a request prints its token: %s", shown)
		}
	}
	var decoded SiteRequest
	if err := json.Unmarshal([]byte(`{"token":"synthetic-request-token"}`), &decoded); err != nil || decoded.Token.Reveal() != "synthetic-request-token" {
		t.Fatalf("a request does not read its token from the body: %q %v", decoded.Token.Reveal(), err)
	}
}

func TestACredentialIsSealedForItsRunItsOwnerAndItsSite(t *testing.T) {
	run, owner := uuid.New(), uuid.New()
	base := ConnectionSealContext(run, owner, "https://example.atlassian.net")
	for name, other := range map[string]string{
		"another run":   ConnectionSealContext(uuid.New(), owner, "https://example.atlassian.net"),
		"another owner": ConnectionSealContext(run, uuid.New(), "https://example.atlassian.net"),
		"another site":  ConnectionSealContext(run, owner, "https://other.atlassian.net"),
	} {
		if other == base {
			t.Errorf("%s has the context of the connection", name)
		}
	}
	key := run.String() + "|" + owner.String() + "|https://example.atlassian.net"
	if got, err := ConnectionRowContext(key); err != nil || got != base {
		t.Fatalf("the change of key reads %q (%v), want %q", got, err, base)
	}
	for _, bad := range []string{"", "x", run.String(), run.String() + "|" + owner.String(), "not-an-id|" + owner.String() + "|s", run.String() + "|not-an-id|s"} {
		if _, err := ConnectionRowContext(bad); err == nil {
			t.Errorf("%q names a connection", bad)
		}
	}
}

func TestACloudIdThatIsNoIdIsRefused(t *testing.T) {
	if _, _, err := siteBase("", "../../x", false); err == nil {
		t.Fatal("a cloud id that is a path was accepted")
	}
}

func TestATokenOrAPaceThatCannotBeUsedIsRefusedBeforeAnythingIsCalled(t *testing.T) {
	for _, in := range []SiteRequest{
		{},
		{Token: "   "},
		{Token: "has a space"},
		{Token: "line\nbreak"},
		{Token: confluenceapi.Secret(strings.Repeat("x", maxTokenBytes+1))},
		{Token: "token\x01more"},
		{Token: "token\x7f"},
		{Token: "to\u0085ken"},
		{Token: "to ken"},
		{Token: "to ken"},
		{Token: "token", Email: "not-an-address"},
		{Token: "token", Email: "a@example.com\r\nX-Other: 1"},
		{Token: "token", Email: "a@exam\x07ple.com"},
		{Token: "token", Email: "a@exam\x7fple.com"},
		{Token: "token", Email: "a b@example.com"},
		{Token: "token", Email: "a:b@example.com"},
		{Token: "token", CallsPerMinute: 59},
		{Token: "token", CallsPerMinute: 1201},
		{Token: "token", CallsPerMinute: -5},
	} {
		if _, _, err := validSiteRequest(in); err == nil {
			t.Errorf("%+v was accepted", in)
		}
	}
	cred, pace, err := validSiteRequest(SiteRequest{Token: "token", Email: "a@example.com"})
	if err != nil || pace != 300 || cred.Email != "a@example.com" {
		t.Fatalf("%+v %d %v", cred, pace, err)
	}
	if _, pace, err := validSiteRequest(SiteRequest{Token: "token", CallsPerMinute: 1200}); err != nil || pace != 1200 {
		t.Fatalf("%d %v", pace, err)
	}
}
