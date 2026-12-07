// SPDX-License-Identifier: Apache-2.0

package keys

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"sync"

	"github.com/kenwerk/kenwerk/internal/signature"
)

// The labels with which the signing keys are derived from the root (spec 112, D3). The first
// is the Ed25519 key of every release before spec 112; it only verifies now.
const (
	legacySigningLabel       = "kenwerk audit checkpoint signing v1"
	installationSigningLabel = "kenwerk installation signing slh-dsa-shake-256s v1"
)

// signerCache keeps the installation's SLH-DSA key once it is made: generating it takes about
// 0.2 s (spec 112, D3).
type signerCache struct {
	mu     sync.Mutex
	signer *signature.Signer
}

// InstallationSigner is the installation's own SLH-DSA-SHAKE-256s key, derived from the root of
// master.key. It signs checkpoints and anchors where no backup service does, endorses the
// backup service's key, and signs bundles. Replacing the KEK keeps the root, so it keeps this
// key too.
func (k *Keyring) InstallationSigner() (*signature.Signer, error) {
	if k.cache == nil {
		return deriveSigner(k.root, installationSigningLabel)
	}
	k.cache.mu.Lock()
	defer k.cache.mu.Unlock()
	if k.cache.signer == nil {
		s, err := deriveSigner(k.root, installationSigningLabel)
		if err != nil {
			return nil, err
		}
		k.cache.signer = s
	}
	return k.cache.signer, nil
}

func deriveSigner(secret []byte, label string) (*signature.Signer, error) {
	seed, err := hkdf.Key(sha256.New, secret, nil, label, signature.SeedSize)
	if err != nil {
		return nil, err
	}
	return signature.NewSigner(seed)
}

func (k *Keyring) legacyKey() (ed25519.PrivateKey, error) {
	seed, err := hkdf.Key(sha256.New, k.root, nil, legacySigningLabel, ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// LegacyInstallationKey is the Ed25519 key that signed checkpoints, anchors and bundles before
// spec 112. Only its public half leaves this package: it verifies that history, read-only.
func (k *Keyring) LegacyInstallationKey() (signature.PublicKey, error) {
	private, err := k.legacyKey()
	if err != nil {
		return signature.PublicKey{}, err
	}
	public, _ := private.Public().(ed25519.PublicKey)
	return signature.PublicKey{Algorithm: signature.Ed25519, Key: public}, nil
}

// InstallationKeys are the installation's two public keys: the Ed25519 key of the history
// before the switch, and the SLH-DSA key that signs from the switch on.
type InstallationKeys struct {
	Legacy  signature.PublicKey
	Current signature.PublicKey
}

// PublicKeys gives both installation keys, which every verification starts from.
func (k *Keyring) PublicKeys() (InstallationKeys, error) {
	legacy, err := k.LegacyInstallationKey()
	if err != nil {
		return InstallationKeys{}, err
	}
	current, err := k.InstallationSigner()
	if err != nil {
		return InstallationKeys{}, err
	}
	return InstallationKeys{Legacy: legacy, Current: current.Public()}, nil
}

// SwitchEndorsement is the old Ed25519 key vouching for the new SLH-DSA installation key, once
// (spec 112, D6). It is the only Ed25519 signature this release makes, and its message is fixed
// by the new key alone, so it is the same bytes every time it is asked for: the audit chain and
// every bundle carry this one endorsement.
func (k *Keyring) SwitchEndorsement() ([]byte, error) {
	current, err := k.InstallationSigner()
	if err != nil {
		return nil, err
	}
	private, err := k.legacyKey()
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(private, signature.SwitchMessage(current.Public())), nil
}
