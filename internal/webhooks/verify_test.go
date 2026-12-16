// SPDX-License-Identifier: Apache-2.0

package webhooks

import (
	"strings"
	"testing"
	"time"
)

// Verify is the inverse of Sign (spec 121, PLT-179). Refusals first.

var (
	verifyAt   = time.Unix(1765000000, 0)
	verifyBody = []byte(`{"title":"Hello"}`)
	secretA    = []byte("0123456789abcdef0123456789abcdef")
	secretB    = []byte("fedcba9876543210fedcba9876543210")
)

func TestASignatureOfAnotherSecretDoesNotVerify(t *testing.T) {
	header := Sign(secretB, "msg_1", verifyAt, verifyBody)
	if Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, header) {
		t.Fatal("a signature made with another secret verified")
	}
}

func TestASignatureOfAnotherIdTimeOrBodyDoesNotVerify(t *testing.T) {
	header := Sign(secretA, "msg_1", verifyAt, verifyBody)
	cases := map[string]func() bool{
		"id":   func() bool { return Verify([][]byte{secretA}, "msg_2", verifyAt, verifyBody, header) },
		"time": func() bool { return Verify([][]byte{secretA}, "msg_1", verifyAt.Add(time.Second), verifyBody, header) },
		"body": func() bool {
			return Verify([][]byte{secretA}, "msg_1", verifyAt, append([]byte{}, verifyBody[1:]...), header)
		},
		// A signature of the id and the time alone must not stand for any body sent with them.
		"body, when none was signed": func() bool {
			return Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, Sign(secretA, "msg_1", verifyAt, nil))
		},
	}
	for name, verify := range cases {
		if verify() {
			t.Errorf("a signature verified for another %s", name)
		}
	}
}

func TestOnlyTheVersionOneSchemeVerifies(t *testing.T) {
	good := Sign(secretA, "msg_1", verifyAt, verifyBody)
	for _, header := range []string{
		"", " ", "v1,", strings.Replace(good, "v1,", "v2,", 1), strings.TrimPrefix(good, "v1,"),
		strings.Replace(good, "v1,", "v1a,", 1), "v1,not base64 at all!",
	} {
		if Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, header) {
			t.Errorf("header %q verified", header)
		}
	}
}

func TestNoSecretVerifiesNothing(t *testing.T) {
	header := Sign(secretA, "msg_1", verifyAt, verifyBody)
	if Verify(nil, "msg_1", verifyAt, verifyBody, header) {
		t.Fatal("a call verified without any secret")
	}
}

// A header with very many entries is read only up to maxSignatures, so a caller cannot make the
// server compare without end.
func TestASignaturePastTheFirstEightIsNotRead(t *testing.T) {
	good := Sign(secretA, "msg_1", verifyAt, verifyBody)
	wrong := Sign(secretB, "msg_1", verifyAt, verifyBody)
	header := strings.Repeat(wrong+" ", maxSignatures) + good
	if Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, header) {
		t.Fatal("a signature after the first eight was read")
	}
	header = strings.Repeat(wrong+" ", maxSignatures-1) + good
	if !Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, header) {
		t.Fatal("the eighth signature was not read")
	}
}

func TestASignatureOfTheSecretVerifies(t *testing.T) {
	header := Sign(secretA, "msg_1", verifyAt, verifyBody)
	if !Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, header) {
		t.Fatal("the signature of the secret did not verify")
	}
}

// During a change of secret the sender signs with both, and either of the receiver's secrets
// verifies, in any order (Standard Webhooks, several signatures separated by a space).
func TestAnyOfTheSecretsVerifiesAnyOfTheSignatures(t *testing.T) {
	both := Sign(secretB, "msg_1", verifyAt, verifyBody) + " " + Sign(secretA, "msg_1", verifyAt, verifyBody)
	if !Verify([][]byte{secretA}, "msg_1", verifyAt, verifyBody, both) {
		t.Fatal("the second signature was not read")
	}
	onlyB := Sign(secretB, "msg_1", verifyAt, verifyBody)
	if !Verify([][]byte{secretA, secretB}, "msg_1", verifyAt, verifyBody, onlyB) {
		t.Fatal("the second secret did not verify")
	}
}
