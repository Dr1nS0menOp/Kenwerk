// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

// connectionService is a service for an installation at https://wiki.example.com on a machine
// whose own addresses the test knows, with private addresses open for the whole instance or not.
func connectionService(t *testing.T, allowPrivate bool) *Service {
	t.Helper()
	public, err := url.Parse("https://wiki.example.com")
	if err != nil {
		t.Fatal(err)
	}
	o := newMachine().options(allowPrivate)
	o.PublicURL = public
	return NewService(nil, o)
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// The secret of a connection stays with its server: another scheme, host or port is another one.
func TestOnlyAnotherPathIsTheSameServer(t *testing.T) {
	const at = "https://ai.example.com/v1"
	for other, want := range map[string]bool{
		"https://ai.example.com": true, "https://AI.example.com:443/v2": true,
		"http://ai.example.com/v1": false, "http://ai.example.com:443/v1": false, "https://ai.example.com:8443/v1": false,
		"https://ai.example.org/v1": false, "https://ai.example.com.evil.example/v1": false, "https://[": false,
	} {
		if got := SameServer(at, other); got != want {
			t.Errorf("%s: %v, want %v", other, got, want)
		}
	}
}

// An address of a connection is refused when it hides where it goes, is not https, is this
// installation or this machine. Refusals first (spec 127, D47).
func TestAConnectionAddressThatHidesWhereItGoesIsRefused(t *testing.T) {
	s := connectionService(t, false)
	for _, raw := range []string{
		"", "nextcloud.example.com", "ftp://nextcloud.example.com", "http://nextcloud.example.com",
		"https://user@nextcloud.example.com", "https://nextcloud.example.com/?a=1", "https://nextcloud.example.com/#x",
		"https://next cloud.example.com", `https://nextcloud.example.com\@evil.example`,
		"https://wiki.example.com", "https://WIKI.example.com.", "https://localhost", "https://cloud.localhost",
		"https://127.0.0.1", "https://[::1]", "https://169.254.169.254", "https://192.0.2.7",
		"https://" + strings.Repeat("a", 2100) + ".example.com",
	} {
		for _, internal := range []bool{false, true} {
			if _, err := s.ConnectionTarget(raw, internal); err == nil {
				t.Errorf("%q was accepted (internal %v)", raw, internal)
			}
		}
	}
}

// The switch for the internal network opens a private literal for that connection only; the
// machine's own addresses, the loopback and link-local addresses stay refused.
func TestAPrivateLiteralIsAcceptedOnlyForAConnectionOnTheInternalNetwork(t *testing.T) {
	s := connectionService(t, false)
	if _, err := s.ConnectionTarget("https://10.1.2.3", false); err == nil {
		t.Error("a private address was accepted for a connection not on the internal network")
	}
	for _, ok := range []string{"https://10.1.2.3", "https://192.168.5.5:8443/cloud", "https://[fd00::5]"} {
		if _, err := s.ConnectionTarget(ok, true); err != nil {
			t.Errorf("%q was refused on the internal network: %v", ok, err)
		}
	}
	for _, bad := range []string{"https://10.9.8.7", "https://127.0.0.1", "https://169.254.169.254", "https://[fe80::1]", "https://100.64.0.1"} {
		if _, err := s.ConnectionTarget(bad, true); err == nil {
			t.Errorf("%q was accepted on the internal network", bad)
		}
	}
}

// A connection may name a port and a path: a system administrator sets it, as the helpers of
// spec 101 (D47).
func TestAConnectionAddressMayHaveAPortAndAPath(t *testing.T) {
	s := connectionService(t, false)
	u, err := s.ConnectionTarget("https://cloud.example.org:8443/nextcloud", false)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "cloud.example.org:8443" || u.Path != "/nextcloud" {
		t.Errorf("the address became %s", u)
	}
}

// Plain http needs both the operator's setting for private networks and the switch of the
// connection, and then reaches only a private address: never one on the open internet.
func TestPlainHTTPNeedsTheInstanceWideSettingAndTheInternalNetwork(t *testing.T) {
	if _, err := connectionService(t, false).ConnectionTarget("http://cloud.example.org", true); err == nil {
		t.Error("http was accepted by the switch of one connection")
	}
	if _, err := connectionService(t, true).ConnectionTarget("http://cloud.example.org", false); err == nil {
		t.Error("http was accepted for a connection that is not on the internal network")
	}
	if _, err := connectionService(t, true).ConnectionTarget("http://cloud.internal.example", true); err != nil {
		t.Errorf("http was refused on the internal network of an instance that allows it: %v", err)
	}
	s := connectionService(t, true)
	plain := s.connection(mustURL(t, "http://cloud.internal.example"), true)
	if plain.allows(netip.MustParseAddr("8.8.8.8")) {
		t.Error("a connection in plain http reached an address on the open internet")
	}
	if !plain.allows(netip.MustParseAddr("10.1.2.3")) {
		t.Error("a connection in plain http on the internal network could not reach a private address")
	}
}

// With private networks open for the whole instance, a connection that is not on the internal
// network still reaches only the open internet: no private, link-local, shared or reserved range.
func TestAConnectionOffTheInternalNetworkReachesOnlyTheInternetWhateverTheInstanceAllows(t *testing.T) {
	s := connectionService(t, true)
	c := s.connection(mustURL(t, "https://cloud.example.org"), false)
	for _, bad := range []string{"10.1.2.3", "192.168.1.60", "fd12::9", "169.254.169.254", "fe80::1", "100.64.0.1",
		"198.18.0.1", "240.0.0.1", "192.0.0.8", "127.0.0.1", "10.9.8.7"} {
		if c.allows(netip.MustParseAddr(bad)) {
			t.Errorf("%s was allowed for a connection off the internal network", bad)
		}
	}
	if !c.allows(netip.MustParseAddr("8.8.8.8")) {
		t.Error("a public address was refused")
	}
	for _, bad := range []string{"https://10.1.2.3", "https://169.254.169.254", "https://100.64.0.1"} {
		if _, err := s.ConnectionTarget(bad, false); err == nil {
			t.Errorf("%q was accepted for a connection off the internal network", bad)
		}
	}
}

// What a connection on the internal network may reach at connect time: public and private
// addresses, never the machine, the loopback, link-local, shared or reserved ranges.
func TestTheExceptionOfOneHostReachesPrivateButNeverTheMachine(t *testing.T) {
	s := connectionService(t, false)
	internal := s.connection(mustURL(t, "https://cloud.internal.example"), true)
	for _, ok := range []string{"10.1.2.3", "172.16.0.9", "192.168.1.60", "fd12::9", "8.8.8.8"} {
		if !internal.allows(netip.MustParseAddr(ok)) {
			t.Errorf("%s was refused for the connection on the internal network", ok)
		}
	}
	for _, bad := range []string{"127.0.0.1", "::1", "0.0.0.0", "10.9.8.7", "192.0.2.7", "169.254.169.254", "fe80::1",
		"100.64.0.1", "198.18.0.1", "240.0.0.1", "::ffff:127.0.0.1"} {
		if internal.allows(netip.MustParseAddr(bad)) {
			t.Errorf("%s was allowed for the connection on the internal network", bad)
		}
	}
	plain := s.connection(mustURL(t, "https://cloud.example.org"), false)
	if plain.allows(netip.MustParseAddr("10.1.2.3")) {
		t.Error("a connection not on the internal network reached a private address")
	}
}

// The exception belongs to its connection only: the outward service of rules and webhooks, and
// the options of every other call, still refuse a private address, whatever the connection says.
func TestTheExceptionDoesNotOpenPrivateAddressesForOtherCalls(t *testing.T) {
	s := connectionService(t, false)
	_ = s.connection(mustURL(t, "https://cloud.internal.example"), true)
	if s.options.Allows(netip.MustParseAddr("10.1.2.3")) {
		t.Error("the options of the service allow a private address after a connection was made")
	}
	dial := s.options.Dialer(time.Second)
	if err := dial.Control("tcp", "10.1.2.3:443", nil); !errors.Is(err, ErrRefused) {
		t.Errorf("the dialer of other calls let a private address through: %v", err)
	}
}

// The client of a connection talks to its host only: another host, another port or another
// scheme is refused before any byte leaves, so no redirect or crafted address can lead it away.
func TestTheClientOfAConnectionTalksToItsHostOnly(t *testing.T) {
	s := connectionService(t, false)
	c := s.connection(mustURL(t, "https://cloud.internal.example:8443/nc"), true)
	for _, addr := range []string{"other.internal.example:8443", "cloud.internal.example:443", "10.1.2.3:8443"} {
		if _, err := c.dialContext(context.Background(), "tcp", addr); !errors.Is(err, ErrRefused) {
			t.Errorf("a dial to %s was not refused: %v", addr, err)
		}
	}
	client := c.client(time.Second)
	for _, raw := range []string{"http://cloud.internal.example:8443/nc/status.php", "https://other.internal.example:8443/"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if resp, err := client.Do(req); !errors.Is(err, ErrRefused) {
			if resp != nil {
				_ = resp.Body.Close()
			}
			t.Errorf("a request to %s was not refused: %v", raw, err)
		}
	}
}

// A name of the connection's host that resolves to the machine is refused at connect time: the
// dial of the host goes through the same check of addresses.
func TestTheHostOfAConnectionThatResolvesToTheMachineIsRefused(t *testing.T) {
	s := connectionService(t, false)
	c := s.connection(mustURL(t, "https://localhost.example:1"), true)
	dial := c.dialer(time.Second)
	for _, addr := range []string{"127.0.0.1:1", "10.9.8.7:1", "[::1]:1", "169.254.169.254:1"} {
		if err := dial.Control("tcp", addr, nil); !errors.Is(err, ErrRefused) {
			t.Errorf("connecting to %s was not refused: %v", addr, err)
		}
	}
	if err := dial.Control("tcp", "10.1.2.3:1", nil); err != nil {
		t.Errorf("a private address of another machine was refused: %v", err)
	}
}

// A redirect of the connection's own host is not followed: the answer comes back as it is.
func TestTheClientOfAConnectionFollowsNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
	}))
	defer srv.Close()
	public := mustURL(t, "https://wiki.example.com")
	s := NewService(nil, Options{AllowPrivate: true, PublicURL: public})
	u := mustURL(t, srv.URL)
	resp, err := s.ConnectionClient(u, false, time.Second).Get(srv.URL + "/status.php")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("the redirect was followed: status %d", resp.StatusCode)
	}
}
