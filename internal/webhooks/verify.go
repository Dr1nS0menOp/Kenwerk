// SPDX-License-Identifier: Apache-2.0

package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// maxSignatures bounds how many entries of a signature header are compared, so a caller cannot
// make the receiver compare without end. A sender that changes its secret sends two.
const maxSignatures = 8

// Verify says whether header holds a signature of the Standard Webhooks format that one of the
// secrets made over id, at and body: the inverse of Sign (spec 121, PLT-179). The MAC is computed
// once per secret over the raw bytes, and every comparison takes the same time whatever it finds
// (hmac.Equal). Only the scheme v1 counts, and only the first maxSignatures entries are read.
func Verify(secrets [][]byte, id string, at time.Time, body []byte, header string) bool {
	if len(secrets) == 0 {
		return false
	}
	wanted := make([][]byte, 0, len(secrets))
	for _, secret := range secrets {
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte(id + "." + strconv.FormatInt(at.Unix(), 10) + "."))
		mac.Write(body)
		wanted = append(wanted, mac.Sum(nil))
	}
	entries := strings.Fields(header)
	if len(entries) > maxSignatures {
		entries = entries[:maxSignatures]
	}
	verified := false
	for _, entry := range entries {
		encoded, ok := strings.CutPrefix(entry, "v1,")
		if !ok {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			continue
		}
		for _, want := range wanted {
			// Every pair is compared, also after a match, so the time taken does not tell which
			// signature or secret held.
			if hmac.Equal(got, want) {
				verified = true
			}
		}
	}
	return verified
}
