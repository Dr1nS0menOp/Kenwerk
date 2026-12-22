// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

// machineWith is the addresses of a machine that the test changes as it likes, and the clock the
// cache of them is read by.
type machineWith struct {
	addrs []string
	err   error
	now   time.Time
}

func (m *machineWith) read() ([]net.Addr, error) {
	if m.err != nil {
		return nil, m.err
	}
	out := make([]net.Addr, 0, len(m.addrs))
	for _, a := range m.addrs {
		p := netip.MustParsePrefix(a)
		out = append(out, &net.IPNet{IP: net.IP(p.Addr().AsSlice()), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())})
	}
	return out, nil
}

func (m *machineWith) options(allowPrivate bool) Options {
	return Options{AllowPrivate: allowPrivate, RefuseLoopback: true, own: newOwnAddresses(m.read, func() time.Time { return m.now })}
}

func newMachine() *machineWith {
	return &machineWith{addrs: []string{"192.0.2.7/24", "10.9.8.7/16", "2001:db8::7/64", "fe80::7/64"},
		now: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}
}

// The addresses of the machine's own interfaces are the machine itself: a name that points at the
// machine's public address, or a literal of it, would else reach the server by way of the network
// and pass for a public host. Refusals first.
func TestTheAddressesOfTheMachinesOwnInterfacesAreRefusedWhateverPrivateSays(t *testing.T) {
	for _, allowPrivate := range []bool{false, true} {
		o := newMachine().options(allowPrivate)
		for _, own := range []string{"192.0.2.7", "10.9.8.7", "2001:db8::7", "fe80::7", "::ffff:192.0.2.7", "fe80::7%eth0", "2001:db8::7%eth0"} {
			if o.Allows(netip.MustParseAddr(own)) {
				t.Errorf("%s, an address of this machine, was allowed (private %v)", own, allowPrivate)
			}
		}
		if !o.Allows(netip.MustParseAddr("8.8.8.8")) {
			t.Errorf("a public address of another machine was refused (private %v)", allowPrivate)
		}
	}
	if o := newMachine().options(true); !o.Allows(netip.MustParseAddr("10.9.8.8")) {
		t.Error("the neighbour of an address of this machine was refused")
	}
}

// The whole of 0.0.0.0/8 and of ::/96 is the machine itself or nothing at all: the kernel sends a
// call to any of them to the machine, and some systems treat them so.
func TestTheWholeOfTheThisNetworkRangesIsRefusedWhateverPrivateSays(t *testing.T) {
	o := newMachine().options(true)
	for _, a := range []string{"0.0.0.0", "0.1.2.3", "0.255.255.255", "::", "::2", "::1.2.3.4", "::ffff:0.1.2.3", "::1.2.3.4%eth0"} {
		if o.Allows(netip.MustParseAddr(a)) {
			t.Errorf("%s was allowed", a)
		}
	}
	for _, a := range []string{"1.0.0.1", "10.1.2.3", "::1:0:0", "2606:4700::1111"} {
		if !o.Allows(netip.MustParseAddr(a)) {
			t.Errorf("%s was refused", a)
		}
	}
}

// An IPv6 address that carries an address of this machine is refused as that address is, and one that
// carries another address is not.
func TestAnAddressThatCarriesOneOfThisMachineIsRefusedWhateverPrivateSays(t *testing.T) {
	o := newMachine().options(true)
	for _, a := range []string{
		"2002:c000:207::1", "2002:7f00:1::1", "2002::1", "2002:a09:807::1%eth0",
		"64:ff9b::192.0.2.7", "64:ff9b::10.9.8.7", "64:ff9b::127.0.0.1", "64:ff9b::0.0.0.0", "64:ff9b::10.9.8.7%eth0",
		"64:ff9b:1::10.9.8.7", "64:ff9b:1::127.0.0.1", "64:ff9b:1:a09:8:700::", "64:ff9b:1:a:9:807::", "64:ff9b:1:0:a:908:700:0",
	} {
		if o.Allows(netip.MustParseAddr(a)) {
			t.Errorf("%s was allowed", a)
		}
	}
	for _, a := range []string{"2002:a09:808::1", "64:ff9b::10.9.8.8", "64:ff9b:1::10.9.8.8", "64:ff9b:1::10.1.2.3"} {
		if !o.Allows(netip.MustParseAddr(a)) {
			t.Errorf("%s was refused", a)
		}
	}
}

// A literal address of the machine written into an address is refused before any lookup, as the
// name localhost is.
func TestALiteralAddressOfTheMachineIsRefusedAsAnAddressToCall(t *testing.T) {
	public, err := url.Parse("https://wiki.example.com")
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(nil, newMachine().options(false))
	s.ownHost, _ = canonicalHost(public.Hostname())
	for _, address := range []string{"https://192.0.2.7/x", "https://[::ffff:192.0.2.7]/x", "https://[2001:db8::7]/x", "https://0.9.9.9/x",
		"https://[::9.9.9.9]/x", "https://[::9.9.9.9%25eth0]/x"} {
		if _, err := s.parseTarget(address); err == nil || err.Error() != errOwnOrigin().Error() {
			t.Errorf("%s: got %v, want the refusal of the machine itself", address, err)
		}
	}
	if _, err := s.parseTarget("https://192.0.2.8/x"); err != nil {
		t.Errorf("an address beside the machine's own was refused: %v", err)
	}
}

// The addresses are read again after a minute, so an address that the machine gains later, such as
// one of a network that came up, is refused too, and one it lost is not refused for ever.
func TestTheAddressesOfTheMachineAreReadAgainAfterAMinute(t *testing.T) {
	m := newMachine()
	o := m.options(false)
	if !o.Allows(netip.MustParseAddr("198.51.100.9")) {
		t.Fatal("an address that is not the machine's was refused")
	}
	m.addrs = append(m.addrs, "198.51.100.9/24")
	m.now = m.now.Add(ownAddressesFresh - time.Second)
	if !o.Allows(netip.MustParseAddr("198.51.100.9")) {
		t.Fatal("the addresses were read again before their minute was over")
	}
	m.now = m.now.Add(2 * time.Second)
	if o.Allows(netip.MustParseAddr("198.51.100.9")) {
		t.Fatal("an address the machine gained was not refused after the minute")
	}
	m.addrs = m.addrs[:len(m.addrs)-1]
	m.now = m.now.Add(ownAddressesFresh + time.Second)
	if !o.Allows(netip.MustParseAddr("198.51.100.9")) {
		t.Fatal("an address the machine lost is refused for ever")
	}
}

// When the addresses cannot be read, a call is refused rather than let through: until they were
// read once nothing is known, and after that the last answer stands.
func TestWhenTheMachinesAddressesCannotBeReadNothingIsLetThroughUntilTheyAre(t *testing.T) {
	m := newMachine()
	m.err = errors.New("netlink: no permission")
	o := m.options(false)
	if o.Allows(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("a call was let through before the machine's addresses were ever read")
	}
	m.err = nil
	if !o.Allows(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("a call was refused after the addresses could be read")
	}
	if o.Allows(netip.MustParseAddr("192.0.2.7")) {
		t.Fatal("an address of the machine was allowed")
	}
	m.err = errors.New("netlink: busy")
	m.now = m.now.Add(2 * ownAddressesFresh)
	if o.Allows(netip.MustParseAddr("192.0.2.7")) || !o.Allows(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("a failed refresh did not keep the last answer")
	}
}

// A call refused only because the interfaces could not be read says so in the log, with the cause:
// nothing else tells an administrator why every call of rules went nowhere.
func TestACallRefusedForWantOfTheMachinesAddressesSaysWhy(t *testing.T) {
	m := newMachine()
	m.err = errors.New("netlink: no permission")
	var logged bytes.Buffer
	o := m.options(false)
	o.Log = slog.New(slog.NewTextHandler(&logged, nil))
	if o.Allows(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("a call was let through")
	}
	if !strings.Contains(logged.String(), "could not be read") || !strings.Contains(logged.String(), "netlink: no permission") {
		t.Fatalf("the log does not say why: %q", logged.String())
	}
	logged.Reset()
	m.err = nil
	if !o.Allows(netip.MustParseAddr("8.8.8.8")) || logged.Len() != 0 {
		t.Fatalf("a call after the read worked was refused or logged: %q", logged.String())
	}
}

// The real interfaces of the machine the test runs on are refused too, which the others do not
// show: the default reads net.InterfaceAddrs.
func TestEveryAddressOfTheRealInterfacesIsRefused(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("the interfaces cannot be read here: %v", err)
	}
	o := Options{AllowPrivate: true, RefuseLoopback: true}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP)
		if ok && o.Allows(addr) {
			t.Errorf("%s, an address of this machine, was allowed", addr)
		}
	}
}

// Options that do not refuse the loopback keep every address, the machine's own included: mail
// reaches a relay on this machine as before.
func TestOptionsThatDoNotRefuseTheLoopbackStillReachTheMachinesOwnAddress(t *testing.T) {
	o := newMachine().options(true)
	o.RefuseLoopback = false
	if !o.Allows(netip.MustParseAddr("192.0.2.7")) || !o.Allows(netip.MustParseAddr("0.1.2.3")) {
		t.Fatal("options that do not refuse the loopback refused an address")
	}
}
