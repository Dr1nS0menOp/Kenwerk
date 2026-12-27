// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// A connection to an outside tool, such as a Nextcloud, is one host that a system administrator
// set (spec 127, PLT-156). It is not on the list of hosts that rules and webhooks may call: its
// client is bound to its own host and reaches nothing else, and only that client may reach a private
// address, when the administrator says the tool is on the organisation's own network (PLT-197, D25).

// maxConnectionAddress bounds the address of a connection, as for the helpers of spec 101.
const maxConnectionAddress = 2048

// ConnectionTarget checks the address of a connection before it is stored: https, or plain http
// only on the internal network of an instance whose operator opened private networks; a host, an
// optional port and path, and nothing that hides where it goes; never this installation or this
// machine. A literal address must be one the connection may reach; a name is checked again at every
// connect.
func (s *Service) ConnectionTarget(address string, internal bool) (*url.URL, error) {
	u, err := connectionAddress(address)
	if err != nil {
		return nil, err
	}
	// isOwnOrUnclear refuses the installation, and the machine wherever the options refuse it, which
	// every installation's do; only a test lets a connection reach a stub on this machine.
	if s.isOwnOrUnclear(u) {
		return nil, errOwnOrigin()
	}
	if !s.schemeAllowed(u.Scheme, internal) {
		return nil, apperr.Invalid("The address starts with https://. Plain http is only for a server on the internal " +
			"network of an instance whose operator allows private networks.")
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil {
		return nil, errOwnOrigin()
	}
	c := s.connection(u, internal)
	if a, err := netip.ParseAddr(host); err == nil && !c.allows(a) {
		return nil, apperr.Invalid("This address is on this machine or a network that this connection may not reach.")
	}
	return u, nil
}

// schemeAllowed says whether a connection may use this scheme: https, or plain http for a connection
// on the internal network where the operator opened private networks for the whole instance; at
// connect time such a connection reaches only a private address (spec 127, D47).
func (s *Service) schemeAllowed(scheme string, internal bool) bool {
	return scheme == "https" || (scheme == "http" && internal && s.options.AllowPrivate)
}

// connectionAddress reads the form of an address: a host with an optional port and path, and
// nothing that hides where it goes, such as a user name, a query or a fragment.
func connectionAddress(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || len(address) > maxConnectionAddress || strings.ContainsAny(address, " \t\r\n\\") || hidesWhere(u) {
		return nil, apperr.Invalid("An address looks like https://cloud.example.com or https://cloud.example.com:8443/path, " +
			"without a user name, a query or a fragment.")
	}
	return u, nil
}

// hidesWhere says whether an address lacks a host or carries a part that could hide where it goes.
func hidesWhere(u *url.URL) bool {
	return u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != ""
}

// ConnectionClient is the client of one connection: it talks only to the scheme, host and port of
// base, follows no redirect, uses no proxy, and checks every address at connect time. With internal,
// it may reach a private address of that host; it never reaches this machine.
func (s *Service) ConnectionClient(base *url.URL, internal bool, timeout time.Duration) *http.Client {
	return s.connection(base, internal).client(timeout)
}

// connection is the fence of one connection.
type connection struct {
	o        Options
	scheme   string
	hostPort string
	internal bool
}

func (s *Service) connection(base *url.URL, internal bool) connection {
	host, err := canonicalHost(base.Hostname())
	if err != nil {
		// A host without a canonical form binds the client to nothing: every dial is refused.
		host = ""
	}
	return connection{o: s.options, scheme: base.Scheme, hostPort: net.JoinHostPort(host, portOf(base)), internal: internal}
}

// SameServer says whether two addresses reach the same server: scheme, host and port. A path that
// changes keeps the server; another server never gets the secret of a connection (spec 127, D50, D86).
func SameServer(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return ua.Scheme == ub.Scheme && strings.EqualFold(ua.Hostname(), ub.Hostname()) && portOf(ua) == portOf(ub)
}

// portOf is the port of an address, or the normal one of its scheme.
func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "http" {
		return "80"
	}
	return "443"
}

// allows says whether the connection may reach a at connect time. Off the internal network it is an
// address on the open internet only, whatever the instance allows other calls. On the internal
// network it is also a private one (RFC 1918 and unique local IPv6), and in plain http only a private
// one. Never the machine itself, also when an IPv6 address carries its address, the loopback,
// link-local, shared or reserved ranges, or a cloud platform's own services (spec 127, D47).
func (c connection) allows(a netip.Addr) bool {
	a = a.Unmap()
	if c.o.isThisMachineAddress(a) {
		// Every installation refuses the loopback here; only a test, through a field that nothing
		// loads, lets a connection reach a stub on this machine.
		return !c.o.RefuseLoopback
	}
	private := a.IsPrivate() && !isSharedOrReserved(a) && !isLinkLocalOrPlatform(a)
	switch {
	case c.scheme == "http":
		return c.internal && private
	case c.internal:
		return isPublic(a) || private
	default:
		return isPublic(a)
	}
}

// dialer checks every address the host resolves to, at the moment of connecting.
func (c connection) dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrRefused
		}
		a, err := netip.ParseAddr(host)
		if err != nil || !c.allows(a) {
			return fmt.Errorf("%w: address not allowed for this connection", ErrRefused)
		}
		return nil
	}}
}

// dialContext connects only to the host and port of the connection, as named before the name is
// resolved, so the exception of one host never serves another.
func (c connection) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrRefused
	}
	canonical, err := canonicalHost(host)
	if err != nil || net.JoinHostPort(canonical, port) != c.hostPort || strings.HasPrefix(c.hostPort, ":") {
		return nil, fmt.Errorf("%w: not the host of this connection", ErrRefused)
	}
	return c.dialer(callTimeout).DialContext(ctx, network, address)
}

func (c connection) client(timeout time.Duration) *http.Client {
	return c.clientOver(c.transport(), timeout)
}

// transport connects through the fence only: no proxy, and no connection kept for another request.
func (c connection) transport() *http.Transport {
	return &http.Transport{
		DialContext:       c.dialContext,
		DisableKeepAlives: true,
		Proxy:             nil,
		TLSClientConfig:   tlsnote.Harden(nil),
	}
}

func (c connection) clientOver(transport *http.Transport, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     hostOnly{c: c, next: c.o.TLSNotes.Transport(transport)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// hostOnly refuses a request to another scheme, host or port than the connection's before it is
// sent, so a request that would go out in plain text never does.
type hostOnly struct {
	c    connection
	next http.RoundTripper
}

func (h hostOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	host, err := canonicalHost(req.URL.Hostname())
	if err != nil || req.URL.Scheme != h.c.scheme || net.JoinHostPort(host, portOf(req.URL)) != h.c.hostPort {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("%w: not the address of this connection", ErrRefused)
	}
	return h.next.RoundTrip(req)
}
