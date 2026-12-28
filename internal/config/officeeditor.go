// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"net/url"
	"strings"
)

// officeEditor reads the two settings of the office editor. One without the other would be left
// out in silence, so it refuses the start.
func (l *loader) officeEditor(c *Config) {
	address, host := l.str("OFFICE_EDITOR_URL", ""), l.str("OFFICE_EDITOR_HOST", "")
	switch {
	case address == "" && host == "":
		return
	case address == "":
		l.fail("OFFICE_EDITOR_HOST", errors.New("needs KENWERK_OFFICE_EDITOR_URL"))
		return
	case host == "":
		l.fail("OFFICE_EDITOR_HOST", errors.New("must be set beside KENWERK_OFFICE_EDITOR_URL"))
		return
	}
	engine, err := parsePlainOrigin(address)
	if err != nil {
		l.fail("OFFICE_EDITOR_URL", errors.New("must look like http://office-editor:9980 (no path, query or credentials)"))
		return
	}
	if c.PublicURL == nil { // PUBLIC_URL is refused already
		return
	}
	public, err := ParseOfficeEditorAddress(c.PublicURL.Scheme+"://"+host, c.PublicURL)
	if err != nil {
		l.fail("OFFICE_EDITOR_HOST", err)
		return
	}
	c.OfficeEditorURL, c.OfficeEditorPublicURL = engine.String(), public
}

// engineCallsAt reads where the office engine reaches Kenwerk, for an engine that sees another
// address than the one Kenwerk listens on.
func (l *loader) engineCallsAt() *url.URL {
	address := l.str("WOPI_URL", "")
	if address == "" {
		return nil
	}
	u, err := parsePlainOrigin(address)
	if err != nil {
		l.fail("WOPI_URL", errors.New("must look like http://kenwerk:8081 (no path, query or credentials)"))
		return nil
	}
	return u
}

// EngineCallsAt is the address the office engine calls Kenwerk at: WOPIURL, or else the address of
// its listener.
func (c Config) EngineCallsAt() *url.URL {
	if c.WOPIURL != nil {
		return c.WOPIURL
	}
	return &url.URL{Scheme: "http", Host: c.WOPIAddr}
}

// ParseOfficeEditorAddress checks where the browser reaches the office editor. It must be another
// host than Kenwerk's: cookies do not keep ports apart, so another port would share the login with
// the pages of the editor (spec 126, D22). The administration checks an address with it too.
func ParseOfficeEditorAddress(address string, public *url.URL) (*url.URL, error) {
	u, err := parsePlainOrigin(address)
	if err != nil {
		return nil, errors.New("must look like https://office.example.com (no path, query or credentials)")
	}
	if public == nil {
		return u, nil
	}
	if strings.EqualFold(u.Hostname(), strings.TrimSuffix(public.Hostname(), ".")) {
		return nil, errors.New("must have another host name than PUBLIC_URL, not only another port")
	}
	if public.Scheme == "https" && u.Scheme != "https" {
		return nil, errors.New("must start with https, as PUBLIC_URL does")
	}
	return u, nil
}
