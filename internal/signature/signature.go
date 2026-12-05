// SPDX-License-Identifier: Apache-2.0

// Package signature is how Kenwerk signs and verifies (spec 112). Everything new is signed with
// SLH-DSA-SHAKE-256s (FIPS 205, category 5), through cloudflare/circl; the algorithm is never
// written here. Ed25519 is only verified, for signatures made before the switch, and this
// package cannot sign with it at all.
package signature

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/cloudflare/circl/sign/slhdsa"
)

// Algorithm names a signature algorithm as it is stored beside a key or signature.
type Algorithm string

// The algorithms Kenwerk knows. Ed25519 is only ever verified.
const (
	Ed25519         Algorithm = "ed25519"
	SLHDSASHAKE256s Algorithm = "slh-dsa-shake-256s"
)

// parameterSet is the SLH-DSA parameter set every new signature uses (spec 112, D1).
const parameterSet = slhdsa.SHAKE_256s

// The sizes of SLH-DSA-SHAKE-256s (FIPS 205, table 2).
const (
	// SeedSize is what key generation reads: SK.seed, SK.prf and PK.seed of 32 bytes each.
	SeedSize = 3 * 32
	// PublicKeySize is the length of a public key.
	PublicKeySize = 64
	// Size is the length of a signature.
	Size = 29792
)

// The contexts of FIPS 205: each purpose signs under its own, so a signature made for one
// never verifies for another (spec 112, D4).
const (
	ContextCheckpoint = "kenwerk/audit-checkpoint/v2"
	ContextAnchor     = "kenwerk/audit-anchor/v2"
	ContextKeyEra     = "kenwerk/audit-key-era/v2"
	ContextKeySwitch  = "kenwerk/audit-key-switch/v2"
	ContextBundle     = "kenwerk/bundle/v3"
)

// ErrUnknownAlgorithm means a stored key names an algorithm this release does not know.
var ErrUnknownAlgorithm = errors.New("signature: unknown algorithm")

// PublicKey is a public key with its algorithm.
type PublicKey struct {
	Algorithm Algorithm
	Key       []byte
}

// Valid says whether the key has the size of its algorithm.
func (p PublicKey) Valid() bool {
	switch p.Algorithm {
	case Ed25519:
		return len(p.Key) == ed25519.PublicKeySize
	case SLHDSASHAKE256s:
		return len(p.Key) == PublicKeySize
	default:
		return false
	}
}

// Equal says whether two keys are the same key of the same algorithm.
func (p PublicKey) Equal(other PublicKey) bool {
	return p.Algorithm == other.Algorithm && bytes.Equal(p.Key, other.Key)
}

// ID is the short name of a key: the start of the SHA-256 of its bytes, which shows nothing
// secret and tells keys apart.
func (p PublicKey) ID() string {
	sum := sha256.Sum256(p.Key)
	return hex.EncodeToString(sum[:8])
}

// Verify checks sig over message. An SLH-DSA signature is checked under the FIPS 205 context
// of its purpose. An Ed25519 signature comes from before the switch, when the purpose was part
// of the message itself, so context is not used for it. A key of the wrong size never
// verifies, and never panics.
func (p PublicKey) Verify(context string, message, sig []byte) bool {
	if !p.Valid() {
		return false
	}
	switch p.Algorithm {
	case Ed25519:
		return len(sig) == ed25519.SignatureSize && ed25519.Verify(p.Key, message, sig)
	case SLHDSASHAKE256s:
		var key slhdsa.PublicKey
		key.ID = parameterSet
		if err := key.UnmarshalBinary(p.Key); err != nil {
			return false
		}
		return len(sig) == Size && slhdsa.Verify(&key, slhdsa.NewMessage(message), sig, []byte(context))
	default:
		return false
	}
}

// Signer signs with an SLH-DSA-SHAKE-256s key. It is the only kind of signer there is.
type Signer struct {
	private slhdsa.PrivateKey
	public  PublicKey
}

// NewSigner makes the key that seed determines: SK.seed, SK.prf and PK.seed, in that order, as
// FIPS 205 key generation (algorithm 21) reads them. The same seed always gives the same key,
// which is how a key is derived from master.key or a backup key (spec 112, D3).
func NewSigner(seed []byte) (*Signer, error) {
	if len(seed) != SeedSize {
		return nil, fmt.Errorf("signature: a seed has %d bytes, got %d", SeedSize, len(seed))
	}
	public, private, err := slhdsa.GenerateKey(bytes.NewReader(seed), parameterSet)
	if err != nil {
		return nil, fmt.Errorf("signature: generate the key: %w", err)
	}
	raw, err := public.MarshalBinary()
	if err != nil {
		return nil, fmt.Errorf("signature: read the public key: %w", err)
	}
	return &Signer{private: private, public: PublicKey{Algorithm: SLHDSASHAKE256s, Key: raw}}, nil
}

// Public is the public key of the signer.
func (s *Signer) Public() PublicKey {
	return PublicKey{Algorithm: s.public.Algorithm, Key: bytes.Clone(s.public.Key)}
}

// Sign signs message under the context of its purpose. Signing is hedged: FIPS 205's
// randomized variant, with fresh randomness each time (spec 112, D5).
func (s *Signer) Sign(context string, message []byte) ([]byte, error) {
	sig, err := slhdsa.SignRandomized(&s.private, rand.Reader, slhdsa.NewMessage(message), []byte(context))
	if err != nil {
		return nil, fmt.Errorf("signature: sign: %w", err)
	}
	return sig, nil
}

// switchLabel starts the message of the endorsement of the switch, so it can be taken for
// nothing else the old key ever signed.
const switchLabel = "kenwerk installation key switch v1\x00"

// SwitchMessage is what the old Ed25519 installation key signs once to vouch for its SLH-DSA
// successor: the label, the algorithm and the new public key (spec 112, D6).
func SwitchMessage(next PublicKey) []byte {
	out := append([]byte(switchLabel), next.Algorithm...)
	out = append(out, 0)
	return append(out, next.Key...)
}

// VerifyEndorsement checks that legacy, an Ed25519 key, vouched for next.
func VerifyEndorsement(legacy, next PublicKey, endorsement []byte) bool {
	return legacy.Algorithm == Ed25519 && next.Algorithm == SLHDSASHAKE256s && next.Valid() &&
		legacy.Verify("", SwitchMessage(next), endorsement)
}

// ParseAlgorithm reads an algorithm as it is stored.
func ParseAlgorithm(name string) (Algorithm, error) {
	switch Algorithm(name) {
	case Ed25519, SLHDSASHAKE256s:
		return Algorithm(name), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnknownAlgorithm, name)
	}
}
