// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/keys"
)

// TicketHeader carries a ticket from the API to the service, in place of the cookies of
// the browser, which the API takes off the socket (spec 067).
const TicketHeader = "X-Kenwerk-Collab-Ticket"

// ticketLifetime is how long a ticket opens the service. The service asks again every
// minute and gets a new ticket each time, so a ticket outlives one missed recheck and no
// more.
const ticketLifetime = 2 * time.Minute

// ticketPurpose keeps the key that signs tickets apart from every other key derived from
// the key file.
const ticketPurpose = "collab ticket v1"

// ticketVersion starts every payload, so a later layout cannot be read as this one. A ticket of
// a browser that states a format level is of ticketVersionLevel, with the level as its last
// field (spec 105, section 4.8); one without stays of the first layout, which a node of the
// previous release still reads.
const (
	ticketVersion      = "v1"
	ticketVersionLevel = "v2"
)

// maxTicketBytes is far above a real ticket, and stops a large header before decoding.
const maxTicketBytes = 512

var errBadTicket = errors.New("collab: the ticket is not valid")

// ticket names a session, its person, one page, when it ends, and the format level its browser
// stated.
type ticket struct {
	SessionID uuid.UUID
	UserID    uuid.UUID
	PageID    uuid.UUID
	Expires   time.Time
	Level     int
}

func (t ticket) payload() []byte {
	fields := []string{ticketVersion, t.SessionID.String(), t.UserID.String(), t.PageID.String(),
		strconv.FormatInt(t.Expires.Unix(), 10)}
	if t.Level > 0 {
		fields[0] = ticketVersionLevel
		fields = append(fields, strconv.Itoa(t.Level))
	}
	return []byte(strings.Join(fields, "|"))
}

// sealTicket signs a ticket with a key derived from the key file.
func sealTicket(k *keys.Keyring, t ticket) (string, error) {
	payload := t.payload()
	mac, err := k.Fingerprint(ticketPurpose, payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac), nil
}

// openTicket checks the signature and the expiry of a ticket and reads it. Every fault is
// errBadTicket: the holder learns nothing about which part failed.
func openTicket(k *keys.Keyring, raw string, now time.Time) (ticket, error) {
	if len(raw) > maxTicketBytes {
		return ticket{}, errBadTicket
	}
	encoded, signature, found := strings.Cut(raw, ".")
	if !found {
		return ticket{}, errBadTicket
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return ticket{}, errBadTicket
	}
	got, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return ticket{}, errBadTicket
	}
	want, err := k.Fingerprint(ticketPurpose, payload)
	if err != nil {
		return ticket{}, err
	}
	if !hmac.Equal(got, want) {
		return ticket{}, errBadTicket
	}
	t, err := parseTicket(string(payload))
	if err != nil || !now.Before(t.Expires) {
		return ticket{}, errBadTicket
	}
	return t, nil
}

// ticketLevel reads the layout of a ticket's fields and the format level it carries: none in the
// first layout, a whole number of one or more in the second.
func ticketLevel(fields []string) (int, error) {
	if len(fields) == 5 && fields[0] == ticketVersion {
		return 0, nil
	}
	if len(fields) != 6 || fields[0] != ticketVersionLevel {
		return 0, errBadTicket
	}
	level, err := strconv.Atoi(fields[5])
	if err != nil || level < 1 {
		return 0, errBadTicket
	}
	return level, nil
}

func parseTicket(payload string) (ticket, error) {
	fields := strings.Split(payload, "|")
	var t ticket
	var err error
	if t.Level, err = ticketLevel(fields); err != nil {
		return ticket{}, err
	}
	if t.SessionID, err = uuid.Parse(fields[1]); err != nil {
		return ticket{}, errBadTicket
	}
	if t.UserID, err = uuid.Parse(fields[2]); err != nil {
		return ticket{}, errBadTicket
	}
	if t.PageID, err = uuid.Parse(fields[3]); err != nil {
		return ticket{}, errBadTicket
	}
	expires, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil {
		return ticket{}, errBadTicket
	}
	t.Expires = time.Unix(expires, 0)
	return t, nil
}
