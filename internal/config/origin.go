// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// plainHost is a host name or IPv4 address with an optional port, which starts with no zero. An
// international name is written in its xn-- form.
var plainHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?(:[1-9][0-9]{0,4})?$`)

// numberLabel is the last label of a host that a browser reads as an IPv4 address (WHATWG URL
// Standard, "ends in a number checker").
var numberLabel = regexp.MustCompile(`(^|\.)([0-9]+|0x[0-9a-f]*)$`)

// maxHostLength is the longest name the DNS can hold (RFC 1035, section 2.3.4).
const maxHostLength = 253

var errNoPlainOrigin = errors.New("not an origin")

// parsePlainOrigin reads scheme://host[:port] and writes it as a browser does: in small letters and
// without the port its scheme has anyway. Every service the browser frames is checked with it.
func parsePlainOrigin(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, errNoPlainOrigin
	}
	plain := &url.URL{Scheme: u.Scheme, Host: WithoutUsualPort(u.Scheme, u.Host)}
	if (u.Scheme != "http" && u.Scheme != "https") || !isPlainHost(plain) || namesMoreThanOrigin(u) {
		return nil, errNoPlainOrigin
	}
	return plain, nil
}

// isPlainHost tells whether the host and port of an origin are written the one way a browser writes
// them, so that two origins can be compared as text.
func isPlainHost(origin *url.URL) bool {
	if !plainHost.MatchString(origin.Host) || len(origin.Hostname()) > maxHostLength {
		return false
	}
	if port := origin.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	if !numberLabel.MatchString(origin.Hostname()) {
		return true
	}
	_, err := netip.ParseAddr(origin.Hostname())
	return err == nil
}

// zerosBeforePort are the zeros a browser leaves out, because it reads a port as a number.
var zerosBeforePort = regexp.MustCompile(`:0+([0-9]*)$`)

// WithoutUsualPort is a host in small letters, with its port written as a number and left out when
// its scheme has it anyway.
func WithoutUsualPort(scheme, host string) string {
	usual := ":443"
	if strings.EqualFold(scheme, "http") {
		usual = ":80"
	}
	host = zerosBeforePort.ReplaceAllString(host, ":$1")
	return strings.TrimSuffix(strings.ToLower(host), usual)
}

// namesMoreThanOrigin tells whether an address holds credentials, a path, a query or a fragment.
func namesMoreThanOrigin(u *url.URL) bool {
	return u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != ""
}
