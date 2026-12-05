// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"log/slog"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// sendOverTLS delivers one message to a fake server that speaks TLS up to maxVersion, and gives
// the notes and the log of the sender.
func sendOverTLS(t *testing.T, maxVersion uint16) ([]tlsnote.Seen, string) {
	t.Helper()
	server, clientTLS := startServer(t, true)
	server.certs.MaxVersion = maxVersion
	var log bytes.Buffer
	notes := tlsnote.NewBook(slog.New(slog.NewTextHandler(&log, nil)))
	sender := SMTP{Config: config.SMTP{Host: "127.0.0.1", Port: server.port(), From: "wiki@example.com",
		TLS: config.SMTPTLSStart}, TLSConfig: clientTLS, Notes: notes}
	if err := sender.Send(context.Background(), message()); err != nil {
		t.Fatalf("a server of %s got no mail: %v", tls.VersionName(maxVersion), err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.data == "" {
		t.Fatal("nothing arrived")
	}
	return notes.Notes(), log.String()
}

// A mail server that knows only TLS 1.2 still gets mail, and the note and the log say so
// (spec 112, D18).
func TestMailOverTLS12IsSentAndWarned(t *testing.T) {
	notes, log := sendOverTLS(t, tls.VersionTLS12)
	if len(notes) != 1 || notes[0].Kind != tlsnote.SMTP || notes[0].Version != "TLS 1.2" || !notes[0].BelowTLS13() {
		t.Fatalf("the note: %+v", notes)
	}
	if !strings.Contains(log, "no TLS 1.3") || !strings.Contains(log, "level=WARN") {
		t.Fatalf("no warning: %q", log)
	}
}

// Over TLS 1.3 the key exchange is the hybrid of ML-KEM, and nothing warns.
func TestMailOverTLS13RaisesNoWarning(t *testing.T) {
	notes, log := sendOverTLS(t, tls.VersionTLS13)
	if len(notes) != 1 || notes[0].Version != "TLS 1.3" || notes[0].BelowTLS13() || !notes[0].PostQuantum() {
		t.Fatalf("the note: %+v", notes)
	}
	if log != "" {
		t.Fatalf("a warning over TLS 1.3: %q", log)
	}
}
