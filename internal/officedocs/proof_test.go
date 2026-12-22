// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// The bytes were written out by hand from the protocol: a length in four bytes before the token, the
// address in capitals and the time in eight bytes.
func TestTheSignedBytesAreThoseOfTheProtocol(t *testing.T) {
	const want = "00000002" + "6162" + "0000000a" + "485454503a2f2f4b2f58" + "00000008" + "089f7ff5f7b58000"
	if got := hex.EncodeToString(proofInput("ab", "http://k/x", ticksAt1970)); got != want {
		t.Fatalf("signed bytes are %s, want %s", got, want)
	}
}

func headerAt(at time.Time) http.Header {
	h := http.Header{}
	h.Set("X-WOPI-Proof", "AAAA")
	h.Set("X-WOPI-ProofOld", "AAAA")
	h.Set("X-WOPI-TimeStamp", strconv.FormatInt(ticksAt1970+at.UnixNano()/100, 10))
	return h
}

func TestAProofIsTakenOnlyAroundItsMoment(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		at   time.Time
		want error
	}{
		"just within its age":  {now.Add(-maxProofAge), nil},
		"just too old":         {now.Add(-maxProofAge - time.Microsecond), errProofTime},
		"a clock a bit ahead":  {now.Add(maxProofAhead), nil},
		"a clock too far away": {now.Add(maxProofAhead + time.Microsecond), errProofTime},
		"long before 1970":     {time.Date(1700, 1, 1, 0, 0, 0, 0, time.UTC), errProofTime},
	} {
		if _, err := readProof(headerAt(c.at), "t", "a", now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestAProofThatCannotBeReadIsNoProof(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		header, value string
		want          error
	}{
		"no proof":          {"X-WOPI-Proof", "", errNoProof},
		"not base64":        {"X-WOPI-Proof", "%%%", errNoProof},
		"old proof garbled": {"X-WOPI-ProofOld", "%%%", errNoProof},
		"no time":           {"X-WOPI-TimeStamp", "", errProofTime},
		"time is no number": {"X-WOPI-TimeStamp", "yesterday", errProofTime},
	} {
		h := headerAt(now)
		h.Set(c.header, c.value)
		if _, err := readProof(h, "t", "a", now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestWithoutAKeyNothingIsProved(t *testing.T) {
	if (proofKeys{}).proves(signedCall{proof: []byte("x"), oldProof: []byte("x")}) {
		t.Fatal("a call was proved without a key")
	}
}
