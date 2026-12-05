// SPDX-License-Identifier: Apache-2.0

package keys

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/kenwerk/kenwerk/internal/signature"
)

func fixedRoot(t *testing.T) *Keyring {
	t.Helper()
	k, err := New(bytes.Repeat([]byte{7}, kekSize))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// The installation key of a fixed root never changes: not with another version of the
// library, nor with a change to the derivation, both of which would orphan every signature an
// installation made (spec 112, D3).
func TestTheInstallationKeyOfAFixedRootIsPinned(t *testing.T) {
	keys, err := fixedRoot(t).PublicKeys()
	if err != nil {
		t.Fatal(err)
	}
	if keys.Current.Algorithm != signature.SLHDSASHAKE256s || keys.Legacy.Algorithm != signature.Ed25519 {
		t.Fatalf("algorithms %s and %s", keys.Current.Algorithm, keys.Legacy.Algorithm)
	}
	const current = "1e112ca0a62ad8868b038bf001dedeebd99fdfa22cdd35f361d11dd60bc73110" +
		"cc54822c7e79d237c038f6e3fa48b80c4944d1a2bafedb7a6620f42e63f62f00"
	const legacy = "c170787b94c557cfdae664e463c55bf03409860355f8d5b195f7aa6950c0de0d"
	if got := hex.EncodeToString(keys.Current.Key); got != current {
		t.Errorf("SLH-DSA installation key %s", got)
	}
	if got := hex.EncodeToString(keys.Legacy.Key); got != legacy {
		t.Errorf("Ed25519 installation key %s", got)
	}
}

// The old key vouches for the new one, with the same bytes every time: one endorsement, which
// the chain and every bundle carry (spec 112, D6).
func TestTheEndorsementOfTheSwitchVerifiesAndIsAlwaysTheSame(t *testing.T) {
	k := fixedRoot(t)
	keys, _ := k.PublicKeys()
	a, err := k.SwitchEndorsement()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := k.SwitchEndorsement()
	if !bytes.Equal(a, b) {
		t.Fatal("the endorsement differs between calls")
	}
	if !signature.VerifyEndorsement(keys.Legacy, keys.Current, a) {
		t.Fatal("the endorsement does not verify")
	}
	other, _ := New(bytes.Repeat([]byte{8}, kekSize))
	otherKeys, _ := other.PublicKeys()
	if signature.VerifyEndorsement(keys.Legacy, otherKeys.Current, a) {
		t.Fatal("the endorsement vouches for another key")
	}
	if signature.VerifyEndorsement(otherKeys.Legacy, keys.Current, a) {
		t.Fatal("another old key verifies the endorsement")
	}
	a[10] ^= 1
	if signature.VerifyEndorsement(keys.Legacy, keys.Current, a) {
		t.Fatal("a changed endorsement verifies")
	}
}

func TestTheInstallationKeyIsMadeOnce(t *testing.T) {
	k := fixedRoot(t)
	a, _ := k.InstallationSigner()
	b, _ := k.InstallationSigner()
	if a != b {
		t.Fatal("the key is derived again on every call")
	}
}

// A cascaded value opens, names its key, and opens under its own context only.
func TestACascadedValueOpensUnderItsOwnContext(t *testing.T) {
	k := fixedRoot(t)
	sealed, err := k.SealCascade([]byte("file key"), "storage-file:a")
	if err != nil {
		t.Fatal(err)
	}
	if !Cascaded(sealed) || !k.SealedWithCurrent(sealed) {
		t.Fatal("a cascaded value is not known as one of the current key")
	}
	got, err := k.Open(sealed, "storage-file:a")
	if err != nil || string(got) != "file key" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := k.Open(sealed, "storage-file:b"); err == nil {
		t.Fatal("a cascaded value opened under another context")
	}
}

// A cascaded value fails on any change to either layer, when cut, and under another key.
func TestACascadedValueFailsOnTampering(t *testing.T) {
	k := fixedRoot(t)
	sealed, err := k.SealCascade([]byte("file key"), "storage-file:a")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1 + idSize; i < len(sealed); i += 7 {
		bad := bytes.Clone(sealed)
		bad[i] ^= 1
		if _, err := k.Open(bad, "storage-file:a"); err == nil {
			t.Fatalf("a change at byte %d was accepted", i)
		}
	}
	if _, err := k.Open(sealed[:len(sealed)-1], "storage-file:a"); err == nil {
		t.Fatal("a cut value was accepted")
	}
	if _, err := k.Open(sealed[:1+idSize+3], "storage-file:a"); err == nil {
		t.Fatal("a value without its outer layer was accepted")
	}
	other, _ := New(bytes.Repeat([]byte{8}, kekSize))
	if _, err := other.Open(sealed, "storage-file:a"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("another key: %v", err)
	}
}

// Only the outer layer is new: the inner value under it is the normal sealed layout, so taking
// the outer layer off with the right key and sealing a changed inner value again must still
// fail, in the inner layer.
func TestTheInnerLayerOfACascadedValueIsCheckedOnItsOwn(t *testing.T) {
	k := fixedRoot(t)
	sealed, _ := k.SealCascade([]byte("file key"), "c")
	inner, err := openOuter(k.current.kek, sealed[1+idSize:], "c")
	if err != nil {
		t.Fatal(err)
	}
	inner[len(inner)-1] ^= 1
	outer, _ := outerAEAD(k.current.kek)
	nonce := make([]byte, outer.NonceSize())
	resealed := append(append([]byte{cascadeFormat}, k.current.id[:]...), nonce...)
	resealed = outer.Seal(resealed, nonce, inner, []byte("c"))
	if _, err := k.Open(resealed, "c"); err == nil {
		t.Fatal("a changed inner layer under a good outer layer was accepted")
	}
}
