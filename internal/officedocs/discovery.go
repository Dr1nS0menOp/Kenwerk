// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"time"
)

const (
	discoveryTimeout = 5 * time.Second
	// maxDiscoveryBytes is far above the list of a real engine.
	maxDiscoveryBytes = 2 << 20
	// minProofKeyBits keeps a key that can be broken from proving anything.
	minProofKeyBits = 2048
)

var errNoProofKey = errors.New("officedocs: the engine lists no key that proves its calls")

// discoveryXML is the part of the engine's list that Kenwerk uses.
type discoveryXML struct {
	XMLName xml.Name `xml:"wopi-discovery"`
	Actions []struct {
		Name      string `xml:"name,attr"`
		Extension string `xml:"ext,attr"`
		Address   string `xml:"urlsrc,attr"`
	} `xml:"net-zone>app>action"`
	Key struct {
		Modulus     string `xml:"modulus,attr"`
		Exponent    string `xml:"exponent,attr"`
		OldModulus  string `xml:"oldmodulus,attr"`
		OldExponent string `xml:"oldexponent,attr"`
	} `xml:"proof-key"`
}

type engineAction struct {
	extension string
	mode      Mode
}

// proofKeys are the public keys of the engine. previous is nil unless the engine lists one.
type proofKeys struct {
	current  *rsa.PublicKey
	previous *rsa.PublicKey
}

// discovery is what the engine offers. It never changes once read; a new read makes a new one.
type discovery struct {
	pages map[engineAction]string
	keys  proofKeys
}

// readDiscovery fetches the list of the engine from address, and from nowhere else: it follows no
// redirect. Errors hold nothing the engine sent.
func readDiscovery(ctx context.Context, client *http.Client, address string) (*discovery, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("officedocs: discovery: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("officedocs: discovery: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("officedocs: discovery answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("officedocs: discovery: %v", err)
	}
	if len(body) > maxDiscoveryBytes {
		return nil, errors.New("officedocs: discovery is larger than it may be")
	}
	return parseDiscovery(body)
}

func parseDiscovery(body []byte) (*discovery, error) {
	var in discoveryXML
	if xml.Unmarshal(body, &in) != nil {
		return nil, errors.New("officedocs: discovery cannot be read")
	}
	keys, err := in.keys()
	if err != nil {
		return nil, err
	}
	return &discovery{pages: in.pages(), keys: keys}, nil
}

func (in discoveryXML) keys() (proofKeys, error) {
	current, err := publicKey(in.Key.Modulus, in.Key.Exponent)
	if err != nil || in.Key.OldModulus == "" {
		return proofKeys{current: current}, err
	}
	previous, err := publicKey(in.Key.OldModulus, in.Key.OldExponent)
	return proofKeys{current: current, previous: previous}, err
}

// pages gives the path and query of the page for each type of file and mode.
func (in discoveryXML) pages() map[engineAction]string {
	pages := map[engineAction]string{}
	for _, a := range in.Actions {
		mode := Mode(a.Name)
		if a.Extension == "" || (mode != ModeView && mode != ModeEdit) {
			continue
		}
		// The engine writes the host it was asked under, which no browser reaches: only the path counts.
		if u, err := url.Parse(a.Address); err == nil && relayPaths.MatchString(u.EscapedPath()) {
			pages[engineAction{extension: a.Extension, mode: mode}] = u.EscapedPath() + "?" + withSeparator(u.RawQuery)
		}
	}
	return pages
}

// withSeparator makes a query ready for one more value.
func withSeparator(query string) string {
	if query == "" || query[len(query)-1] == '&' {
		return query
	}
	return query + "&"
}

func publicKey(modulus, exponent string) (*rsa.PublicKey, error) {
	m, err := base64.StdEncoding.DecodeString(modulus)
	if err != nil {
		return nil, errNoProofKey
	}
	e, err := base64.StdEncoding.DecodeString(exponent)
	if err != nil {
		return nil, errNoProofKey
	}
	key := &rsa.PublicKey{N: new(big.Int).SetBytes(m)}
	exp := new(big.Int).SetBytes(e)
	if key.N.BitLen() < minProofKeyBits || !exp.IsInt64() || exp.Int64() < 3 || exp.Int64() > 1<<31-1 {
		return nil, errNoProofKey
	}
	key.E = int(exp.Int64())
	return key, nil
}
