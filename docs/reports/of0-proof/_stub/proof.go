// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// discovery is the part of /hosting/discovery that Kenwerk would read: actions and proof keys.
type discovery struct {
	XMLName  xml.Name `xml:"wopi-discovery"`
	ProofKey struct {
		Value       string `xml:"value,attr"`
		Modulus     string `xml:"modulus,attr"`
		Exponent    string `xml:"exponent,attr"`
		OldValue    string `xml:"oldvalue,attr"`
		OldModulus  string `xml:"oldmodulus,attr"`
		OldExponent string `xml:"oldexponent,attr"`
	} `xml:"proof-key"`
	Zones []struct {
		Apps []struct {
			Name    string `xml:"name,attr"`
			Actions []struct {
				Name   string `xml:"name,attr"`
				Ext    string `xml:"ext,attr"`
				Urlsrc string `xml:"urlsrc,attr"`
			} `xml:"action"`
		} `xml:"app"`
	} `xml:"net-zone"`
}

// proofKeys fetches and caches the engine's discovery.
type proofKeys struct {
	mu      sync.Mutex
	base    string
	path    string
	disc    *discovery
	fetched time.Time
	raw     string
}

func (p *proofKeys) fetch() (*discovery, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	resp, err := http.Get(p.base + p.path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var d discovery
	if err := xml.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("discovery: %w", err)
	}
	p.disc, p.fetched, p.raw = &d, time.Now(), string(b)
	return &d, nil
}

func (p *proofKeys) current() *discovery {
	p.mu.Lock()
	d := p.disc
	p.mu.Unlock()
	if d != nil {
		return d
	}
	d, err := p.fetch()
	if err != nil {
		return nil
	}
	return d
}

// urlsrc finds the action address of an extension.
func (d *discovery) urlsrc(ext, action string) string {
	for _, z := range d.Zones {
		for _, a := range z.Apps {
			for _, ac := range a.Actions {
				if ac.Ext == ext && ac.Name == action {
					return ac.Urlsrc
				}
			}
		}
	}
	return ""
}

func rsaKey(modulus, exponent string) (*rsa.PublicKey, error) {
	m, err := base64.StdEncoding.DecodeString(modulus)
	if err != nil {
		return nil, err
	}
	e, err := base64.StdEncoding.DecodeString(exponent)
	if err != nil {
		return nil, err
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(m), E: int(new(big.Int).SetBytes(e).Int64())}, nil
}

// proofInput builds the signed bytes: token, full address in capitals, time stamp, each with a
// 4-byte length in front (Microsoft's description of proof keys).
func proofInput(tok, fullURL string, ticks int64) []byte {
	var b []byte
	put := func(x []byte) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(x)))
		b = append(append(b, n[:]...), x...)
	}
	put([]byte(tok))
	put([]byte(strings.ToUpper(fullURL)))
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(ticks))
	put(ts[:])
	return b
}

func verifySig(pub *rsa.PublicKey, input []byte, sigB64 string) bool {
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || pub == nil {
		return false
	}
	h := sha256.Sum256(input)
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, h[:], sig) == nil
}

// checkProof applies the three accepted combinations and the 20 minute window. It returns a
// short result code for the log.
func (p *proofKeys) checkProof(r *http.Request, tok, scheme string) string {
	proof, old := r.Header.Get("X-WOPI-Proof"), r.Header.Get("X-WOPI-ProofOld")
	tsRaw := r.Header.Get("X-WOPI-TimeStamp")
	if proof == "" || tsRaw == "" {
		return "no-proof-headers"
	}
	ticks, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return "bad-timestamp"
	}
	// .NET ticks: 100 ns since 0001-01-01.
	const ticksTo1970 = 621355968000000000
	when := time.Unix(0, (ticks-ticksTo1970)*100)
	if d := time.Since(when); d > 20*time.Minute || d < -20*time.Minute {
		return "timestamp-outside-20-minutes"
	}
	full := scheme + "://" + r.Host + r.URL.RequestURI()
	input := proofInput(tok, full, ticks)
	for attempt := 0; attempt < 2; attempt++ {
		d := p.current()
		if d == nil {
			return "no-discovery"
		}
		cur, err1 := rsaKey(d.ProofKey.Modulus, d.ProofKey.Exponent)
		var prev *rsa.PublicKey
		if d.ProofKey.OldModulus != "" {
			prev, _ = rsaKey(d.ProofKey.OldModulus, d.ProofKey.OldExponent)
		}
		// After a refetch the code says so, to show that a key change was noticed.
		suffix := ""
		if attempt == 1 {
			suffix = "-after-refetch"
		}
		if err1 == nil {
			switch {
			case verifySig(cur, input, proof):
				return "ok-current" + suffix
			case old != "" && verifySig(cur, input, old):
				return "ok-old-proof-current-key" + suffix
			case prev != nil && verifySig(prev, input, proof):
				return "ok-proof-old-key" + suffix
			}
		}
		if attempt == 0 {
			// The key may have changed since the discovery was cached.
			if _, err := p.fetch(); err != nil {
				return "discovery-refetch-failed"
			}
		}
	}
	return "bad-signature"
}

func urlWithoutHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
		if !strings.HasSuffix(out, "&") {
			out += "&"
		}
	} else if strings.HasSuffix(raw, "?") {
		out += "?"
	}
	return out
}
