// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// maxProofAge is how old a signed call may be, by the protocol.
	maxProofAge = 20 * time.Minute
	// maxProofAhead is how far the clock of the engine may run ahead of this one.
	maxProofAhead = 5 * time.Minute
	// ticksAt1970 is 1970 in the engine's time: steps of 100 nanoseconds since the year 1.
	ticksAt1970    = 621_355_968_000_000_000
	ticksPerSecond = 10_000_000
)

var (
	errNoProof     = errors.New("officedocs: the call carries no proof")
	errProofTime   = errors.New("officedocs: the time of the proof is not valid, too old or ahead")
	errProofFailed = errors.New("officedocs: the proof does not fit the keys of the engine")
)

// signedCall is what a call carries to prove that the engine made it.
type signedCall struct {
	digest [sha256.Size]byte
	proof  []byte
	// oldProof is made with the engine's key before the current one, while a change of keys goes on.
	oldProof []byte
}

// readProof takes the proof from the headers of a call to address, the full address the engine
// called.
func readProof(h http.Header, token, address string, now time.Time) (signedCall, error) {
	proof, err := base64.StdEncoding.DecodeString(h.Get("X-WOPI-Proof"))
	if err != nil || len(proof) == 0 {
		return signedCall{}, errNoProof
	}
	ticks, err := strconv.ParseInt(h.Get("X-WOPI-TimeStamp"), 10, 64)
	if err != nil {
		return signedCall{}, errProofTime
	}
	sinceEpoch := ticks - ticksAt1970
	at := time.Unix(sinceEpoch/ticksPerSecond, sinceEpoch%ticksPerSecond*100)
	if at.Before(now.Add(-maxProofAge)) || at.After(now.Add(maxProofAhead)) {
		return signedCall{}, errProofTime
	}
	oldProof, err := base64.StdEncoding.DecodeString(h.Get("X-WOPI-ProofOld"))
	if err != nil {
		return signedCall{}, errNoProof
	}
	return signedCall{digest: sha256.Sum256(proofInput(token, address, ticks)), proof: proof, oldProof: oldProof}, nil
}

// proofInput is what the engine signs: the token, the address in capitals and the time, each after
// its length in four bytes.
func proofInput(token, address string, ticks int64) []byte {
	var out []byte
	moment := binary.BigEndian.AppendUint64(nil, uint64(ticks)) //nolint:gosec // G115: the protocol signs the eight bytes as they are
	for _, part := range [][]byte{[]byte(token), []byte(strings.ToUpper(address)), moment} {
		out = binary.BigEndian.AppendUint32(out, uint32(len(part))) //nolint:gosec // G115: a request line is at most 64 KiB
		out = append(out, part...)
	}
	return out
}

// proves says whether the engine with these keys made the call. While keys change, either side may be
// one key behind the other, so the three pairs of the protocol count.
func (k proofKeys) proves(call signedCall) bool {
	return verifies(k.current, call.digest, call.proof) ||
		verifies(k.current, call.digest, call.oldProof) ||
		verifies(k.previous, call.digest, call.proof)
}

func verifies(key *rsa.PublicKey, digest [sha256.Size]byte, signature []byte) bool {
	return key != nil && len(signature) > 0 && rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil
}
