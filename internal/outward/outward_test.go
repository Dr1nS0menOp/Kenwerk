// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

// ownService is a service for an installation at address, which needs no database: an address
// that is refused for being the installation's own is refused before the list of hosts is read.
func ownService(t *testing.T, address string, allowPrivate bool) *Service {
	t.Helper()
	public, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return NewService(nil, Options{AllowPrivate: allowPrivate, PublicURL: public})
}

// Loopback and unspecified addresses are the machine itself, and for the calls of rules no setting
// for private networks opens them: an installation that may call its own network still never lets a
// rule call itself. Options that do not ask for the refusal keep the way mail reaches a local relay.
func TestLoopbackAndUnspecifiedAddressesAreRefusedWhateverPrivateSays(t *testing.T) {
	o := Options{AllowPrivate: true, RefuseLoopback: true}
	for _, s := range []string{"127.0.0.1", "127.1.2.3", "::1", "0.0.0.0", "::", "::ffff:127.0.0.1", "::ffff:0.0.0.0"} {
		if o.Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"10.1.2.3", "192.168.1.1", "8.8.8.8"} {
		if !o.Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused although private addresses are allowed", s)
		}
	}
}

// The refusal is asked for, never assumed: mail and the connections reach a relay on this machine
// as before.
func TestOptionsThatDoNotRefuseTheLoopbackStillReachIt(t *testing.T) {
	o := Options{AllowPrivate: true}
	for _, s := range []string{"127.0.0.1", "::1", "0.0.0.0"} {
		if !o.Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused by options that do not refuse the loopback", s)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	resp, err := newClient(o).Get(srv.URL)
	if err != nil {
		t.Fatalf("a relay on this machine was refused: %v", err)
	}
	_ = resp.Body.Close()
}

func TestAConnectionToTheLoopbackIsRefusedAtConnectTimeWhenItIsAskedFor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the call got through") }))
	defer srv.Close()
	resp, err := newClient(Options{AllowPrivate: true, RefuseLoopback: true}).Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("the loopback address was reached")
	}
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("wrong error: %v", err)
	}
}

// The name of the machine is refused before it is looked up, in every writing of it.
func TestTheNamesAndLiteralsOfTheLoopbackAreRefusedWhenPrivateIsAllowed(t *testing.T) {
	public, err := url.Parse("https://wiki.example.com")
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(nil, Options{AllowPrivate: true, RefuseLoopback: true, PublicURL: public})
	for _, address := range []string{
		"https://localhost/x", "https://LOCALHOST./x", "https://api.localhost/x", "http://localhost:8080/x",
		"https://127.0.0.1/x", "https://127.1.2.3/x", "https://[::1]/x", "https://0.0.0.0/x", "https://[::]/x",
		"https://[::ffff:127.0.0.1]/x",
	} {
		if _, err := s.parseTarget(address); err == nil || err.Error() != errOwnOrigin().Error() {
			t.Errorf("%s: got %v, want the refusal of the machine itself", address, err)
		}
	}
	if _, err := s.parseTarget("https://10.1.2.3/x"); err != nil {
		t.Errorf("a private address was refused although private addresses are allowed: %v", err)
	}
}

// The installation's own address, in every spelling that reaches it, is never called, whatever the
// scheme and the port (spec 121, D17). Refusals first.
func TestACallToTheInstanceItselfIsRefused(t *testing.T) {
	s := ownService(t, "https://wiki.example.com", true)
	for _, address := range []string{
		"https://wiki.example.com/hooks/abc",
		"https://WIKI.Example.COM/hooks/abc",
		"https://wiki.example.com./hooks/abc",
		"https://wiki.example.com:443/hooks/abc",
		"https://wiki.example.com:8443/hooks/abc",
		"http://wiki.example.com/hooks/abc",
		"https://wiki.example.com?x=1",
	} {
		_, err := s.Target(context.Background(), address)
		if err == nil || err.Error() != errOwnOrigin().Error() {
			t.Errorf("%s: got %v, want the refusal of the instance's own address", address, err)
		}
	}
}

func TestTheOwnAddressIsKnownInEveryWritingOfAnInternationalName(t *testing.T) {
	s := ownService(t, "https://xn--mnchen-3ya.example", false)
	for _, address := range []string{"https://münchen.example/x", "https://MÜNCHEN.example/x", "https://xn--mnchen-3ya.example/x"} {
		if _, err := s.Target(context.Background(), address); err == nil || err.Error() != errOwnOrigin().Error() {
			t.Errorf("%s was not refused as the instance's own: %v", address, err)
		}
	}
	unicode := ownService(t, "https://münchen.example", false)
	if _, err := unicode.Target(context.Background(), "https://xn--mnchen-3ya.example/x"); err == nil || err.Error() != errOwnOrigin().Error() {
		t.Errorf("the punycode form of an instance written with letters was not refused: %v", err)
	}
}

// An address that is written in the mapped form of IPv6 is the same address as its IPv4 form.
func TestTheOwnAddressIsKnownInItsMappedFormToo(t *testing.T) {
	for _, own := range []string{"https://[::ffff:203.0.113.5]", "https://203.0.113.5"} {
		s := ownService(t, own, false)
		for _, address := range []string{"https://203.0.113.5/x", "https://[::ffff:203.0.113.5]/x"} {
			if _, err := s.parseTarget(address); err == nil || err.Error() != errOwnOrigin().Error() {
				t.Errorf("%s was not refused as the own address %s: %v", address, own, err)
			}
		}
	}
}

// A host that cannot be put in the one form cannot be compared with the own one, so it is refused
// like the own one: a doubt never lets a call through.
func TestAHostThatCannotBeReadIsRefusedLikeTheOwnOne(t *testing.T) {
	s := ownService(t, "https://wiki.example.com", false)
	if _, err := s.parseTarget("https://a\u200db.example/x"); err == nil || err.Error() != errOwnOrigin().Error() {
		t.Fatalf("an address that cannot be read passed the check of the own origin: %v", err)
	}
}

func TestAnAddressInAnotherFormIsNotTakenForTheInstance(t *testing.T) {
	s := ownService(t, "https://wiki.example.com", false)
	for _, address := range []string{"https://hooks.example.com/x", "https://example.com/x", "https://wiki.example.com.evil.test/x", "https://xwiki.example.com/x"} {
		if _, err := s.parseTarget(address); err != nil {
			t.Errorf("%s was refused: %v", address, err)
		}
	}
}

// A service that does not know its own host cannot tell what is its own, so it calls nothing.
func TestAServiceWithoutAnOwnHostRefusesEveryAddress(t *testing.T) {
	s := NewService(nil, Options{})
	if _, err := s.parseTarget("https://hooks.example.com/x"); err == nil {
		t.Fatal("an address passed a service that does not know its own host")
	}
}

// The check list of many addresses holds the same rule as the check of one: the screen shows the
// refusal on the step before the rule is switched on.
func TestTheCheckOfManyAddressesRefusesTheOwnAddressToo(t *testing.T) {
	s := ownService(t, "https://wiki.example.com", false)
	own := "https://wiki.example.com/hooks/abc"
	refused, err := s.Refusals(context.Background(), []string{own})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := refused[own]; !ok || got.Error() != errOwnOrigin().Error() {
		t.Fatalf("the own address was not refused: %v", refused)
	}
}

// The call itself checks again: a stored address that became the installation's own is not called.
func TestARuleCannotCallItsOwnInstanceWhenItCalls(t *testing.T) {
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	s := ownService(t, srv.URL, true)
	if _, err := s.Post(context.Background(), srv.URL+"/hooks/in/x", []byte("{}"), nil); err == nil {
		t.Fatal("a call to the instance itself was made")
	}
	if reached {
		t.Fatal("the instance's own address was reached")
	}
}

func TestOnlyPublicAddressesPass(t *testing.T) {
	refused := []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"0.0.0.0", "::1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "224.0.0.1", "198.18.0.1", "240.0.0.1"}
	for _, s := range refused {
		if isPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s passed", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !isPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused", s)
		}
	}
}

func TestAConnectionToAPrivateAddressIsRefusedAtConnectTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the call got through") }))
	defer srv.Close()
	c := newClient(Options{})
	// The server of the test is on the loopback; 10.1.2.3 is private without being the machine itself.
	for _, address := range []string{srv.URL, "http://10.1.2.3:9/"} {
		resp, err := c.Get(address)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("%s: a private address was reached", address)
		}
		if !errors.Is(err, ErrRefused) {
			t.Fatalf("%s: wrong error: %v", address, err)
		}
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	reached := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	resp, err := newClient(Options{AllowPrivate: true}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound || reached {
		t.Fatalf("status %d, reached %v", resp.StatusCode, reached)
	}
}

func TestHostsAreNamesOnly(t *testing.T) {
	for _, bad := range []string{"", "a/b", "user@host", "host:8080", "*.example.com", "a b"} {
		if _, err := cleanHost(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if got, err := cleanHost(" Hooks.Example.COM "); err != nil || got != "hooks.example.com" {
		t.Fatalf("%q %v", got, err)
	}
}

// Ranges that carry another address inside them, or that were given up, are not the open internet;
// nor is the address of a platform's own services, whatever range it is in.
func TestAddressesThatLeadElsewhereAreNotPublic(t *testing.T) {
	for _, s := range []string{
		"64:ff9b:1::1", "64:ff9b:1:ffff::1", "64:ff9b:2::1", "::1:0:0", "2002::1", "2002:808:808::1", "2001::1", "2001:0:808:808::1",
		"fec0::1", "feff::1", "168.63.129.16", "::ffff:168.63.129.16", "100.100.100.200",
		"fec0::1%eth0", "2002:808:808::1%eth0", "::8.8.8.8", "::2", "::8.8.8.8%eth0",
	} {
		if (Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"2003::1", "2606:4700:4700::1111%eth0", "2001:1::1", "2001:4860:4860::8888", "168.63.129.15", "168.63.129.17"} {
		if !(Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused", s)
		}
	}
}

// Only 2000::/3 of IPv6 is given out for the open internet (RFC 4291, section 2.4), so nothing outside
// it is public, whatever it may be used for one day.
func TestOnlyTheRangeOfTheOpenInternetIsPublicInIPv6(t *testing.T) {
	for _, s := range []string{"100::1", "1fff:ffff::1", "4000::1", "5f00::1", "64:ff9a::808:808", "64:ff9b:0:0:0:1:808:808",
		"64:ff9b:2::808:808", "e000::1", "fe00::1"} {
		if (Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"2000::1", "3ffe::1", "3fff:ffff::1"} {
		if !(Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused", s)
		}
	}
}

// A NAT64 address leads to the IPv4 address inside it, so it is public when that address is. Where the
// address sits in the prefix of a network is not known, so every place it may sit must be public.
func TestANAT64AddressIsAsPublicAsTheIPv4AddressInsideIt(t *testing.T) {
	for _, s := range []string{
		"64:ff9b::10.1.2.3", "64:ff9b::127.0.0.1", "64:ff9b::0.0.0.0", "64:ff9b::192.168.1.1", "64:ff9b::100.64.0.1",
		"64:ff9b::224.0.0.1", "64:ff9b::168.63.129.16", "64:ff9b::10.1.2.3%eth0",
		"64:ff9b:1::10.1.2.3", "64:ff9b:1::127.0.0.1", "64:ff9b:1::", "64:ff9b:1:a01:2:300::",
		"64:ff9b:1:808:8:800:a01:203", "64:ff9b:1:a01:2:300:808:808",
	} {
		if (Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"64:ff9b::808:808", "64:ff9b::808:808%eth0", "64:ff9b:1::808:808", "64:ff9b:1:808:8:800::"} {
		if !(Options{}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused", s)
		}
	}
}

// A Teredo address carries the address of its server as it is and that of its client inverted (RFC 4380,
// section 4). Neither opens an address that is refused by itself.
func TestATeredoAddressOpensNothingThatItCarries(t *testing.T) {
	for _, s := range []string{"2001:0:a9fe:a9fe::f7f7:f7f7", "2001:0:808:808::5601:5601", "2001:0:808:808::5601:5601%eth0"} {
		if (Options{AllowPrivate: true}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"2001:0:c000:207::f7f7:f7f7", "2001:0:808:808::f5f6:f7f8"} {
		if newMachine().options(true).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s, which carries an address of this machine, was allowed", s)
		}
	}
	if !(Options{AllowPrivate: true}).Allows(netip.MustParseAddr("2001:0:808:808::f7f7:f7f7")) {
		t.Error("a Teredo address of two public addresses was refused although private addresses are allowed")
	}
}

// platformForms are link-local addresses and those of the platforms' own services, in every
// form that reaches them.
var platformForms = []string{
	"169.254.169.254", "169.254.170.2", "169.254.0.1", "169.254.255.254", "fe80::1", "fe80::1%eth0", "febf::1",
	"::ffff:169.254.169.254", "168.63.129.16", "::ffff:168.63.129.16", "100.100.100.200",
	"fd00:ec2::254", "fd00:ec2::23", "fd20:ce::254", "fd00:c1::a9fe:a9fe", "fd00:42::42", "fd00:ec2::254%eth0",
	"64:ff9b::a9fe:a9fe", "64:ff9b::a9fe:a9fe%eth0", "64:ff9b::a83f:8110", "2002:a9fe:a9fe::1",
	"64:ff9b:1::a9fe:a9fe", "64:ff9b:1:a83f:81:1000::", "64:ff9b:1:a9fe:a9:fe00::", "64:ff9b:1:a9:fe:a9fe::", "64:ff9b:1:0:a9:fea9:fe00:0",
}

// A setting for private networks opens the operator's own network, never the link-local range or
// the services of the platform the server runs on.
func TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays(t *testing.T) {
	for _, o := range []Options{{}, {AllowPrivate: true}, newMachine().options(true)} {
		for _, s := range platformForms {
			if o.Allows(netip.MustParseAddr(s)) {
				t.Errorf("%s was allowed (private %v)", s, o.AllowPrivate)
			}
		}
	}
	dial := Options{AllowPrivate: true}.Dialer(time.Second)
	if err := dial.Control("tcp", "169.254.169.254:80", nil); !errors.Is(err, ErrRefused) {
		t.Errorf("the dialer let a link-local address through: %v", err)
	}
	for _, s := range []string{"10.1.2.3", "172.16.0.9", "192.168.1.1", "100.64.0.1", "fd12::9", "fd00:ec2::1", "127.0.0.1", "::1",
		"64:ff9b::a01:203", "64:ff9b:1::a01:203", "2002:a01:203::1", "8.8.8.8"} {
		if !(Options{AllowPrivate: true}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused although private addresses are allowed", s)
		}
	}
}

// An IPv4-compatible address reaches nothing that is in use, so no options open it; the loopback of IPv6,
// which lies in the same range, stays open to the mail server.
func TestAnIPv4CompatibleAddressIsRefusedWhateverPrivateSays(t *testing.T) {
	for _, s := range []string{"::2", "::10.1.2.3", "::169.254.169.254", "::8.8.8.8", "::10.1.2.3%eth0"} {
		if (Options{AllowPrivate: true}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was allowed", s)
		}
	}
	for _, s := range []string{"::1", "::", "::1%lo"} {
		if !(Options{AllowPrivate: true}).Allows(netip.MustParseAddr(s)) {
			t.Errorf("%s was refused although private addresses are allowed", s)
		}
	}
}

// The internal network of one connection does not hold them either.
func TestAConnectionOnTheInternalNetworkNeverReachesThePlatformsAddresses(t *testing.T) {
	for _, allowPrivate := range []bool{false, true} {
		s := connectionService(t, allowPrivate)
		for _, base := range []string{"https://cloud.internal.example", "http://cloud.internal.example"} {
			c := s.connection(mustURL(t, base), true)
			for _, a := range platformForms {
				if c.allows(netip.MustParseAddr(a)) {
					t.Errorf("%s was allowed for %s (private %v)", a, base, allowPrivate)
				}
			}
		}
	}
}
