// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// ownAddressesFresh is how long the addresses of the machine's interfaces are trusted before they
// are read again: an interface can come up or change address while the server runs, such as a
// network that a container platform attaches.
const ownAddressesFresh = time.Minute

// machineAddresses is the cache that every Options without a cache of its own consults. It is
// package state because the dialers and the checks of addresses are made from Options values that
// are copied around freely, and one cache of one machine's interfaces serves all of them; it is
// private, guarded by its own lock, and only ever holds what net.InterfaceAddrs answers.
var machineAddresses = newOwnAddresses(net.InterfaceAddrs, time.Now)

// ownAddresses is the set of addresses of this machine's own interfaces, read when first asked and
// again once they are older than ownAddressesFresh.
type ownAddresses struct {
	read func() ([]net.Addr, error)
	now  func() time.Time

	mu     sync.Mutex
	readAt time.Time
	// set is nil until one read succeeded; unread is then why the last read failed.
	set    map[netip.Addr]struct{}
	unread error
}

func newOwnAddresses(read func() ([]net.Addr, error), now func() time.Time) *ownAddresses {
	return &ownAddresses{read: read, now: now}
}

// refuses says whether a call to a must be refused as a call to this machine. It does when a is
// one of the machine's addresses, and also when the addresses were never read: with nothing known,
// no address can be called, which is the safe way to fail, and the error of the read comes back so
// the caller can say why. A refresh that fails keeps the last answer and is tried again by the next
// call.
func (o *ownAddresses) refuses(a netip.Addr) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.set == nil || o.now().Sub(o.readAt) >= ownAddressesFresh {
		o.refresh()
	}
	if o.set == nil {
		return true, o.unread
	}
	_, own := o.set[plainAddress(a)]
	return own, nil
}

// refresh reads the addresses again; the caller holds the lock.
func (o *ownAddresses) refresh() {
	addrs, err := o.read()
	if err != nil {
		o.unread = err
		return
	}
	o.unread = nil
	set := make(map[netip.Addr]struct{}, len(addrs))
	for _, addr := range addrs {
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if a, ok := netip.AddrFromSlice(ip); ok {
			set[plainAddress(a)] = struct{}{}
		}
	}
	o.set, o.readAt = set, o.now()
}

// plainAddress puts an address in the one form the set holds: without its IPv4-mapped form and
// without a zone, which belongs to the interface a connection is made on and not to the address.
func plainAddress(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }
