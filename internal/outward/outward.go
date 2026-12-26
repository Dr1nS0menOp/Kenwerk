// SPDX-License-Identifier: Apache-2.0

// Package outward is the one way this server calls other servers (spec 015, D15).
// Calling an address that people chose is a classic way into the inside network, so
// a call needs an allowed host, https, a public address, and gets no redirects.
package outward

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

const (
	callTimeout  = 10 * time.Second
	maxReadBytes = 64 << 10
	maxHostLen   = 253
	maxHosts     = 200
	// hostsLockName is the lock that makes two saves of the list of hosts take turns.
	hostsLockName = "outgoing hosts"
)

// ErrRefused says a call was not made, and why it must not be tried again as it is.
var ErrRefused = errors.New("outward: refused")

// Options change what a call may reach. Private is for an instance whose outside
// systems live on its own network, and is off unless an operator sets it.
type Options struct {
	AllowPrivate bool
	// TLSNotes keeps what each call's TLS negotiated (spec 112, D19); nil notes nothing.
	TLSNotes *tlsnote.Book
	// PublicURL is the address of this installation. A service made without it refuses every
	// address, because it cannot tell which host is its own (spec 121, D17).
	PublicURL *url.URL
	// RefuseLoopback makes the options refuse the machine itself (localhost, names below it, loopback
	// and unspecified addresses, all of 0.0.0.0/8 and ::/96, and the addresses of the machine's own
	// interfaces), whatever AllowPrivate says. The calls of rules use it (spec 121,
	// D110); the mail server and the connections keep their way of reaching a relay on this machine.
	RefuseLoopback bool
	// Log says why a call was refused when no other trace of it is left; nil says nothing.
	Log *slog.Logger
	// own replaces the cache of the machine's addresses; the tests set it.
	own *ownAddresses
}

// Service keeps the list of allowed hosts and makes calls.
type Service struct {
	pool    db.Pool
	options Options
	client  *http.Client
	// fetch makes the streaming calls of imports (stream.go).
	fetch *fetcher
	// ownHost is the host of this installation in the form canonicalHost gives; empty when it is
	// not known, and then no address passes.
	ownHost string
	// trusted are hosts that pass as if they were on the list; see Trusting.
	trusted []string
}

// NewService creates the service.
func NewService(pool db.Pool, o Options) *Service {
	s := &Service{pool: pool, options: o, client: newClient(o), fetch: newFetcher(o)}
	if o.PublicURL != nil {
		// A host that cannot be put in the one form leaves ownHost empty: the service then refuses
		// everything, which is the safe way to fail.
		s.ownHost, _ = canonicalHost(o.PublicURL.Hostname())
	}
	return s
}

// canonicalHost puts a host in the one form that every spelling of it shares: lower case, without
// the dot that ends a complete name, in ASCII (punycode) when it holds letters of other scripts,
// and an address without its IPv4-mapped form. net/http converts a name the same way when it
// connects, so two spellings that reach one host are one here.
func canonicalHost(host string) (string, error) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap().String(), nil
	}
	if isASCII(host) {
		return host, nil
	}
	return idna.Lookup.ToASCII(host)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// errOwnOrigin refuses a call to the installation itself, so no call can loop back into it through
// the outside (spec 121, D17).
func errOwnOrigin() error {
	return apperr.Invalid("Calls cannot go to this installation itself, or to this machine.")
}

// isOwnOrUnclear says whether an address is the installation's own, whatever its scheme and port:
// the host is what the installation is reached by, and a port or a scheme is no reason to trust it.
// A host that cannot be put in canonical form, or an installation that does not know its own host,
// counts as own, so every doubt ends in a refusal. The machine itself (localhost, a name below it, a
// loopback or unspecified address) counts as own too, whatever AllowPrivate says.
func (s *Service) isOwnOrUnclear(u *url.URL) bool {
	host, err := canonicalHost(u.Hostname())
	if err != nil || s.ownHost == "" {
		return true
	}
	return host == s.ownHost || (s.options.RefuseLoopback && s.options.isThisMachine(host))
}

// isThisMachine says whether a host in canonical form is this machine: the name localhost, a name
// below it, or an address that Allows refuses as the machine's own. The address check at connect
// time refuses the addresses as well; the names and literals are refused here too so a setting for
// private networks, which a name like localhost would pass for a host that an administrator
// allowed, never reaches the machine.
func (o Options) isThisMachine(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && o.isThisMachineAddress(a)
}

// thisNetwork holds the ranges that name no other machine: "this network" of IPv4, which several
// systems send to the machine itself, and the IPv4-compatible range of IPv6, which holds ::1 and ::.
var thisNetwork = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("::/96")}

// isLoopbackOrUnspecified says whether a is in the loopback range, or in a range that names no
// machine but this one.
func isLoopbackOrUnspecified(a netip.Addr) bool {
	a = plainAddress(a)
	return a.IsLoopback() || slices.ContainsFunc(thisNetwork, func(p netip.Prefix) bool { return p.Contains(a) })
}

// isPublic refuses every kind of address that is not on the open internet. A NAT64 address is as public
// as the IPv4 address inside it, to which it leads (spec 015, D27).
func isPublic(a netip.Addr) bool {
	a = plainAddress(a)
	if nat64.Contains(a) || nat64Local.Contains(a) {
		return carriesOnlyPublic(a)
	}
	return a.IsValid() && (a.Is4() || openInternet.Contains(a)) && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!a.IsLoopback() && !isLinkLocalOrPlatform(a) && !isSharedOrReserved(a)
}

// carriesOnlyPublic says whether a carries an IPv4 address, and every one it may carry is public. An
// address in which none can be read is not.
func carriesOnlyPublic(a netip.Addr) bool {
	carried := carriedIPv4(a)
	return len(carried) > 0 && !slices.ContainsFunc(carried, func(inside netip.Addr) bool { return !isPublic(inside) })
}

// openInternet is the one range of IPv6 given out for the open internet (RFC 4291, section 2.4).
var openInternet = netip.MustParsePrefix("2000::/3")

// reserved holds the ranges of IPv4, and those inside openInternet, that are not on the open internet,
// or that carry another address inside them and that no network needs any more.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	teredo,
	netip.MustParsePrefix("2001:db8::/32"),
	sixToFour,
}

// The ranges of IPv6 that carry an IPv4 address: NAT64 (RFC 6052), the NAT64 prefixes of a network's
// own (RFC 8215), 6to4 (RFC 3056) and Teredo (RFC 4380).
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour  = netip.MustParsePrefix("2002::/16")
	teredo     = netip.MustParsePrefix("2001::/32")
)

// ipv4Compatible is the first form in which IPv6 carried an IPv4 address, given up by RFC 4291, section
// 2.5.5.1. The loopback and the unspecified address of IPv6 lie in it.
var ipv4Compatible = netip.MustParsePrefix("::/96")

// platformAddresses are where a cloud platform answers its own machines, outside the link-local range:
// credentials and settings of the machine, which no call of this server may fetch. Each is the address
// in the platform's documentation.
var platformAddresses = []netip.Addr{
	netip.MustParseAddr("168.63.129.16"),      // Azure
	netip.MustParseAddr("100.100.100.200"),    // Alibaba Cloud
	netip.MustParseAddr("fd00:ec2::254"),      // AWS, instance metadata
	netip.MustParseAddr("fd00:ec2::23"),       // AWS, credentials of a pod
	netip.MustParseAddr("fd20:ce::254"),       // Google Cloud
	netip.MustParseAddr("fd00:c1::a9fe:a9fe"), // Oracle Cloud
	netip.MustParseAddr("fd00:42::42"),        // Scaleway
}

// isLinkLocalOrPlatform says whether a is a link-local address or one of a cloud platform's own
// services, also when an IPv6 address carries it. No setting opens these: a private network of an
// organisation is never one of them.
func isLinkLocalOrPlatform(a netip.Addr) bool {
	a = plainAddress(a)
	if a.IsLinkLocalUnicast() || slices.Contains(platformAddresses, a) {
		return true
	}
	return slices.ContainsFunc(carriedIPv4(a), isLinkLocalOrPlatform)
}

// isGivenUp says whether a is an IPv4-compatible address, which no network uses any more, other than the
// loopback and the unspecified address, by which a relay on this machine may be set.
func isGivenUp(a netip.Addr) bool {
	a = plainAddress(a)
	return ipv4Compatible.Contains(a) && !a.IsLoopback() && !a.IsUnspecified()
}

// carriedIPv4 gives the IPv4 addresses an address may carry. A network chooses the length of its own
// NAT64 prefix, which decides where the IPv4 address sits (RFC 6052, section 2.2), so each place counts.
func carriedIPv4(a netip.Addr) []netip.Addr {
	if !a.Is6() {
		return nil
	}
	b := a.As16()
	switch {
	case sixToFour.Contains(a):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[2:6]))}
	case teredo.Contains(a):
		// The server as it is, and the client with every bit inverted (RFC 4380, section 4).
		return []netip.Addr{netip.AddrFrom4([4]byte(b[4:8])), netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]})}
	case nat64.Contains(a):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[12:16]))}
	case nat64Local.Contains(a):
		places := []netip.Addr{
			netip.AddrFrom4([4]byte{b[6], b[7], b[9], b[10]}),
			netip.AddrFrom4([4]byte{b[7], b[9], b[10], b[11]}),
			netip.AddrFrom4([4]byte(b[9:13])),
			netip.AddrFrom4([4]byte(b[12:16])),
		}
		// Three of the four are not where the address sits. Such a place often holds zeros, which must
		// not read as an address of this network (0.0.0.0/8), or every address would carry one.
		return slices.DeleteFunc(places, func(place netip.Addr) bool { return place.As4()[0] == 0 })
	}
	return nil
}

func isSharedOrReserved(a netip.Addr) bool {
	for _, p := range reserved {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Allows reports whether these options let a connection reach a. Options that refuse the loopback
// never reach the machine itself (loopback and unspecified addresses, all of 0.0.0.0/8 and ::/96, and
// every address of the machine's own interfaces), whatever AllowPrivate says. No options reach a
// link-local address, a cloud platform's own services or an IPv4-compatible address.
func (o Options) Allows(a netip.Addr) bool {
	if o.RefuseLoopback && o.isThisMachineAddress(a) {
		return false
	}
	return isPublic(a) || (o.AllowPrivate && !isLinkLocalOrPlatform(a) && !isGivenUp(a))
}

// isThisMachineAddress says whether a is an address the machine itself answers to, or an IPv6 address
// that carries one. It also says so when the machine's interfaces could not be read, and then the log
// says why a call went nowhere.
func (o Options) isThisMachineAddress(a netip.Addr) bool {
	if isLoopbackOrUnspecified(a) || slices.ContainsFunc(carriedIPv4(plainAddress(a)), o.isThisMachineAddress) {
		return true
	}
	own, unread := o.machine().refuses(a)
	if unread != nil && o.Log != nil {
		o.Log.Warn("a call was refused because the addresses of this machine's interfaces could not be read", "error", unread)
	}
	return own
}

// machine is the cache of the machine's own addresses these options consult.
func (o Options) machine() *ownAddresses {
	if o.own != nil {
		return o.own
	}
	return machineAddresses
}

// Dialer connects only to an address these options allow. It checks the address at the
// moment of connecting: a name that changes between a check and the call gains nothing,
// and every address a name gives passes through here. Other ways out, such as the mail
// server an administrator sets, use it too (spec 098).
func (o Options) Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrRefused
		}
		a, err := netip.ParseAddr(host)
		if err != nil || !o.Allows(a) {
			return fmt.Errorf("%w: address not allowed", ErrRefused)
		}
		return nil
	}}
}

func newClient(o Options) *http.Client { return o.Client(callTimeout) }

// Client calls only addresses these options allow, follows no redirect and uses no proxy, so
// an address the server reaches is the one that was checked. The helpers and the identity
// provider a system administrator sets use it too (spec 101, D4).
func (o Options) Client(timeout time.Duration) *http.Client {
	return o.clientOver(o.transport(timeout), timeout)
}

// transport is the transport of Client before the notes of TLS wrap it, so that a caller that needs
// more timeouts sets them on it: once wrapped, it can no longer be reached.
func (o Options) transport(dialTimeout time.Duration) *http.Transport {
	return &http.Transport{
		DialContext:       o.Dialer(dialTimeout).DialContext,
		DisableKeepAlives: true,
		Proxy:             nil,
		// The hybrid key exchanges of ML-KEM first, by name (spec 112, D17).
		TLSClientConfig: tlsnote.Harden(nil),
	}
}

func (o Options) clientOver(base *http.Transport, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     o.TLSNotes.Transport(base),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// checkedAddress is an address that a streaming call may go to. Only check and redirectTarget make
// one, so that what send calls has passed one of the two, by the shape of the code and not by the
// care of whoever calls it (SEC-357). Its zero value is no address.
type checkedAddress struct{ u *url.URL }

// check holds an address to the rules of a call: its form, not this installation, a listed host.
func (s *Service) check(ctx context.Context, address string) (checkedAddress, error) {
	u, err := s.parseTarget(address)
	if err != nil {
		return checkedAddress{}, err
	}
	allowed, err := s.allowed(ctx, u.Hostname())
	if err != nil {
		return checkedAddress{}, err
	}
	if !allowed {
		return checkedAddress{}, errHostNotAllowed()
	}
	return checkedAddress{u}, nil
}

// Target checks an address before it is stored or called.
func (s *Service) Target(ctx context.Context, address string) (*url.URL, error) {
	checked, err := s.check(ctx, address)
	return checked.u, err
}

func errHostNotAllowed() error {
	return apperr.Invalid("An administrator must allow this host first, under Outgoing calls.")
}

// Refusals checks many addresses at once, as Target checks one, with one query for all their
// hosts. It returns the error of each address that must not be called; an address that is not in
// the answer may be.
func (s *Service) Refusals(ctx context.Context, addresses []string) (map[string]error, error) {
	refused := map[string]error{}
	hostOf := map[string]string{}
	hosts := []string{}
	for _, address := range addresses {
		u, err := s.parseTarget(address)
		if err != nil {
			refused[address] = err
			continue
		}
		hostOf[address] = strings.ToLower(u.Hostname())
		hosts = append(hosts, hostOf[address])
	}
	if len(hosts) == 0 {
		return refused, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT host FROM outgoing_hosts WHERE host = ANY ($1)", hosts)
	if err != nil {
		return nil, err
	}
	known, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for address, host := range hostOf {
		if !slices.Contains(known, host) {
			refused[address] = errHostNotAllowed()
		}
	}
	return refused, nil
}

// parseTarget checks the form of an address: https on its normal port, no user in it.
func (s *Service) parseTarget(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil, apperr.Invalid("That is not an address.")
	}
	if err := s.checkSchemeAndPort(u); err != nil {
		return nil, err
	}
	// Here, and not in Target, so that Refusals, which never calls Target, holds it as well.
	if s.isOwnOrUnclear(u) {
		return nil, errOwnOrigin()
	}
	return u, nil
}

// checkSchemeAndPort holds a call to https on its normal port; private addresses may use http and
// any port.
func (s *Service) checkSchemeAndPort(u *url.URL) error {
	if u.Scheme != "https" && !(s.options.AllowPrivate && u.Scheme == "http") {
		return apperr.Invalid("Calls go over https.")
	}
	if port := u.Port(); port != "" && port != "443" && !s.options.AllowPrivate {
		return apperr.Invalid("Calls go to the normal https port.")
	}
	return nil
}

func (s *Service) allowed(ctx context.Context, host string) (bool, error) {
	if slices.Contains(s.trusted, strings.ToLower(host)) {
		return true, nil
	}
	var found bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM outgoing_hosts WHERE host = lower($1))", host).Scan(&found)
	return found, err
}

// Answer is what came back. Only the status and the start of the body are kept.
type Answer struct {
	Status int
	Body   []byte
}

// Post sends a JSON body to an allowed address.
func (s *Service) Post(ctx context.Context, address string, body []byte, headers map[string]string) (Answer, error) {
	u, err := s.Target(ctx, address)
	if err != nil {
		return Answer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return Answer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Kenwerk")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return Answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	read, err := io.ReadAll(io.LimitReader(resp.Body, maxReadBytes))
	if err != nil {
		return Answer{Status: resp.StatusCode}, err
	}
	return Answer{Status: resp.StatusCode, Body: read}, nil
}

// Hosts lists the allowed hosts.
func (s *Service) Hosts(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT host FROM outgoing_hosts ORDER BY host")
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, err
}

func cleanHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || len(host) > maxHostLen || strings.ContainsAny(host, "/:@ \t\r\n*") {
		return "", apperr.Invalid("A host is a name such as hooks.example.com, without a path.")
	}
	return host, nil
}

// SetHosts replaces the list. The route requires administrator.
func (s *Service) SetHosts(ctx context.Context, c identity.Caller, hosts []string) error {
	if len(hosts) > maxHosts {
		return apperr.Invalid("The list holds at most 200 hosts.")
	}
	clean := make([]string, 0, len(hosts))
	for _, h := range hosts {
		v, err := cleanHost(h)
		if err != nil {
			return err
		}
		clean = append(clean, v)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Saves take turns, so each replaces the whole list that the one before it left.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", hostsLockName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM outgoing_hosts WHERE NOT host = ANY($1)", clean); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO outgoing_hosts (host, added_by)
			SELECT h, $2 FROM unnest($1::text[]) AS h ON CONFLICT DO NOTHING`, clean, c.UserID); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event("outward.hosts_changed", "settings", "", "", map[string]any{"hosts": clean}))
		return err
	})
}
