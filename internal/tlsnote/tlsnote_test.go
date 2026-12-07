// SPDX-License-Identifier: Apache-2.0

package tlsnote_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

func state(version uint16, curve tls.CurveID) tls.ConnectionState {
	return tls.ConnectionState{HandshakeComplete: true, Version: version, CurveID: curve,
		CipherSuite: tls.TLS_AES_256_GCM_SHA384}
}

// The explicit list offers the hybrids of ML-KEM first, ML-KEM-1024 among them (spec 112, D17).
func TestTheKeyExchangeOffersMLKEMFirst(t *testing.T) {
	curves := tlsnote.Curves()
	if curves[0] != tls.X25519MLKEM768 || !slices.Contains(curves, tls.SecP384r1MLKEM1024) {
		t.Fatalf("curves: %v", curves)
	}
	base := &tls.Config{ServerName: "mail.example.com", MinVersion: tls.VersionTLS12}
	hardened := tlsnote.Harden(base)
	if hardened == base || hardened.ServerName != "mail.example.com" || hardened.MinVersion != tls.VersionTLS12 ||
		!slices.Equal(hardened.CurvePreferences, curves) || base.CurvePreferences != nil {
		t.Fatalf("hardened: %+v", hardened)
	}
}

// Harden never offers less than TLS 1.2, and keeps a higher floor a caller chose; mail still
// connects over TLS 1.2, with a warning, so 1.3 is not forced (spec 112, D18).
func TestHardenRaisesTheFloorToTLS12AndKeepsAHigherOne(t *testing.T) {
	cases := []struct {
		name string
		in   *tls.Config
		want uint16
	}{
		{"no config", nil, tls.VersionTLS12},
		{"no floor", &tls.Config{MinVersion: 0}, tls.VersionTLS12},
		{"TLS 1.0", &tls.Config{MinVersion: tls.VersionTLS10}, tls.VersionTLS12}, //nolint:gosec // G402: the old floor is the input Harden must raise
		{"TLS 1.3", &tls.Config{MinVersion: tls.VersionTLS13}, tls.VersionTLS13},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsnote.Harden(c.in).MinVersion; got != c.want {
				t.Fatalf("MinVersion %s, want %s", tls.VersionName(got), tls.VersionName(c.want))
			}
		})
	}
	old := &tls.Config{MinVersion: tls.VersionTLS10} //nolint:gosec // G402: the old floor is the input Harden must raise
	tlsnote.Harden(old)
	if old.MinVersion != tls.VersionTLS10 {
		t.Fatal("Harden changed the config it was given")
	}
}

// What a connection negotiated is written once and read back; a handshake that did not complete
// is not noted.
func TestNotesAreWrittenAndReadBack(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	book := tlsnote.NewBook(nil)
	book.Note(tlsnote.SMTP, "mail.example.com", state(tls.VersionTLS12, tls.X25519))
	book.Note(tlsnote.HTTPS, "hooks.example.com", state(tls.VersionTLS13, tls.X25519MLKEM768))
	book.Note(tlsnote.HTTPS, "half.example.com", tls.ConnectionState{Version: tls.VersionTLS13})
	if err := book.Flush(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	got, err := tlsnote.Read(ctx, tdb.Pool)
	if err != nil || len(got) != 2 {
		t.Fatalf("read %+v %v", got, err)
	}
	want := []tlsnote.Seen{
		{Kind: tlsnote.HTTPS, Host: "hooks.example.com", Version: "TLS 1.3", KeyExchange: "X25519MLKEM768",
			CipherSuite: "TLS_AES_256_GCM_SHA384"},
		{Kind: tlsnote.SMTP, Host: "mail.example.com", Version: "TLS 1.2", KeyExchange: "X25519",
			CipherSuite: "TLS_AES_256_GCM_SHA384"},
	}
	for i := range got {
		got[i].ObservedAt = time.Time{}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("read %+v", got)
	}
	if !got[0].PostQuantum() || got[0].BelowTLS13() || got[1].PostQuantum() || !got[1].BelowTLS13() {
		t.Fatalf("what the notes say: %+v", got)
	}
}

// A note that changes is written again, over the one before it.
func TestAChangedNoteIsWrittenAgain(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	book := tlsnote.NewBook(nil)
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		book.Note(tlsnote.SMTP, "mail.example.com", state(version, tls.X25519MLKEM768))
		if err := book.Flush(ctx, tdb.Pool); err != nil {
			t.Fatal(err)
		}
	}
	got, err := tlsnote.Read(ctx, tdb.Pool)
	if err != nil || len(got) != 1 || got[0].Version != "TLS 1.3" {
		t.Fatalf("after a change: %+v %v", got, err)
	}
}

// Only a mail server below TLS 1.3 within the week counts; a call over https never does.
func TestOnlyARecentMailServerBelowTLS13Counts(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	notes := []tlsnote.Seen{
		{Kind: tlsnote.SMTP, Host: "old.example.com", Version: "TLS 1.2", ObservedAt: now.Add(-time.Hour)},
		{Kind: tlsnote.SMTP, Host: "gone.example.com", Version: "TLS 1.2", ObservedAt: now.Add(-tlsnote.MailWarnFor)},
		{Kind: tlsnote.SMTP, Host: "new.example.com", Version: "TLS 1.3", ObservedAt: now},
		{Kind: tlsnote.HTTPS, Host: "hooks.example.com", Version: "TLS 1.2", ObservedAt: now},
	}
	if n := tlsnote.MailBelowTLS13(notes, now); n != 1 {
		t.Fatalf("%d mail servers below TLS 1.3", n)
	}
}

// The book holds a bounded number of hosts, and a long name is cut to the longest a host has.
func TestTheBookIsBounded(t *testing.T) {
	book := tlsnote.NewBook(nil)
	for i := range 1100 {
		book.Note(tlsnote.HTTPS, fmt.Sprintf("h%d.example.com", i), state(tls.VersionTLS13, tls.X25519MLKEM768))
	}
	if n := len(book.Notes()); n != 1000 {
		t.Fatalf("%d hosts held", n)
	}
	long := tlsnote.NewBook(nil)
	long.Note(tlsnote.HTTPS, strings.Repeat("a", 300), state(tls.VersionTLS13, tls.X25519))
	if got := long.Notes(); len(got) != 1 || len(got[0].Host) != 253 {
		t.Fatalf("a long host: %d", len(got[0].Host))
	}
	var none *tlsnote.Book
	none.Note(tlsnote.SMTP, "mail.example.com", state(tls.VersionTLS13, tls.X25519))
	if none.Notes() != nil || none.Flush(context.Background(), nil) != nil {
		t.Fatal("a missing book noted something")
	}
}

// A call over https is noted with what its TLS negotiated.
func TestACallOverHTTPSIsNoted(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(srv.Close)
	book := tlsnote.NewBook(nil)
	transport := srv.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsnote.Harden(transport.TLSClientConfig)
	client := &http.Client{Transport: book.Transport(transport)}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	got := book.Notes()
	if len(got) != 1 || got[0].Kind != tlsnote.HTTPS || got[0].Host != "127.0.0.1" || !got[0].PostQuantum() {
		t.Fatalf("the call: %+v", got)
	}
}
