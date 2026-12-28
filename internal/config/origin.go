// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// plainHost is a host name or IPv4 address with an optional port. An international name is written
// in its xn-- form.
var plainHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?(:[0-9]{1,5})?$`)

var errNoPlainOrigin = errors.New("not an origin")

// parsePlainOrigin reads scheme://host[:port] and writes it as a browser does: in small letters and
// without the port its scheme has anyway. Every service the browser frames is checked with it.
func parsePlainOrigin(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, errNoPlainOrigin
	}
	host := withoutUsualPort(u.Scheme, u.Host)
	if (u.Scheme != "http" && u.Scheme != "https") || !plainHost.MatchString(host) || namesMoreThanOrigin(u) {
		return nil, errNoPlainOrigin
	}
	return &url.URL{Scheme: u.Scheme, Host: host}, nil
}

// withoutUsualPort is a host in small letters, without the port that its scheme has anyway.
func withoutUsualPort(scheme, host string) string {
	usual := ":443"
	if strings.EqualFold(scheme, "http") {
		usual = ":80"
	}
	return strings.TrimSuffix(strings.ToLower(host), usual)
}

// namesMoreThanOrigin tells whether an address holds credentials, a path, a query or a fragment.
func namesMoreThanOrigin(u *url.URL) bool {
	return u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != ""
}
