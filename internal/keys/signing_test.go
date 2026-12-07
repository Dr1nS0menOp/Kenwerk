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

// checkOuterLayer fails unless a cascaded value fails on any change to either layer, when cut,
// and under another key.
func checkOuterLayer(t *testing.T, k *Keyring, sealed []byte, context string) {
	t.Helper()
	for i := 1 + idSize; i < len(sealed); i += 7 {
		bad := bytes.Clone(sealed)
		bad[i] ^= 1
		if _, err := k.Open(bad, context); err == nil {
			t.Fatalf("a change at byte %d was accepted", i)
		}
	}
	if _, err := k.Open(sealed[:len(sealed)-1], context); err == nil {
		t.Fatal("a cut value was accepted")
	}
	if _, err := k.Open(sealed[:1+idSize+3], context); err == nil {
		t.Fatal("a value without its outer layer was accepted")
	}
	other, _ := New(bytes.Repeat([]byte{8}, kekSize))
	if _, err := other.Open(sealed, context); !errors.Is(err, ErrNoKey) {
		t.Fatalf("another key: %v", err)
	}
}

// checkInnerLayer fails unless the inner layer of a cascaded value is checked on its own. Only
// the outer layer is new: the inner value under it is the normal sealed layout, so taking the
// outer layer off with the right key and sealing a changed inner value again must still fail,
// in the inner layer.
func checkInnerLayer(t *testing.T, k *Keyring, sealed []byte, context string) {
	t.Helper()
	inner, err := openOuter(k.current.kek, sealed[1+idSize:], context)
	if err != nil {
		t.Fatal(err)
	}
	outer, _ := outerAEAD(k.current.kek)
	nonce := make([]byte, outer.NonceSize())
	head := append([]byte{cascadeFormat}, k.current.id[:]...)
	unchanged := outer.Seal(append(bytes.Clone(head), nonce...), nonce, inner, []byte(context))
	if _, err := k.Open(unchanged, context); err != nil {
		t.Fatalf("the inner layer under a new outer layer does not open: %v", err)
	}
	inner[len(inner)-1] ^= 1
	changed := outer.Seal(append(head, nonce...), nonce, inner, []byte(context))
	if _, err := k.Open(changed, context); err == nil {
		t.Fatal("a changed inner layer under a good outer layer was accepted")
	}
}

func TestACascadedValueFailsOnTampering(t *testing.T) {
	k := fixedRoot(t)
	sealed, err := k.SealCascade([]byte("file key"), "storage-file:a")
	if err != nil {
		t.Fatal(err)
	}
	checkOuterLayer(t, k, sealed, "storage-file:a")
}

func TestTheInnerLayerOfACascadedValueIsCheckedOnItsOwn(t *testing.T) {
	k := fixedRoot(t)
	sealed, _ := k.SealCascade([]byte("file key"), "c")
	checkInnerLayer(t, k, sealed, "c")
}

// Until the switch of spec 112 Seal writes one layer, which a node of the release before reads;
// from it on, both layers. Values of either layout and of the layout before key ids open both
// before and after (D16).
func TestSealWritesBothLayersOnlyFromTheSwitchOn(t *testing.T) {
	k := fixedRoot(t)
	before, err := k.Seal([]byte("seed"), "totp:1")
	if err != nil {
		t.Fatal(err)
	}
	if before[0] != format || Cascaded(before) || k.SealsInCascade() {
		t.Fatalf("before the switch Seal wrote format %d", before[0])
	}
	k.SealInCascadeFromNowOn()
	after, err := k.Seal([]byte("seed"), "totp:1")
	if err != nil {
		t.Fatal(err)
	}
	if !Cascaded(after) || !k.SealsInCascade() || !k.SealedWithCurrent(after) {
		t.Fatalf("after the switch Seal wrote format %d", after[0])
	}
	checkOpensTo(t, k, "seed", before, after)
}

// checkOpensTo fails unless each sealed value opens to plain under "totp:1".
func checkOpensTo(t *testing.T, k *Keyring, plain string, sealed ...[]byte) {
	t.Helper()
	for _, s := range sealed {
		if got, err := k.Open(s, "totp:1"); err != nil || string(got) != plain {
			t.Fatalf("format %d: %q %v", s[0], got, err)
		}
	}
}

// A secret Seal makes after the switch fails on a change to either of its layers (D16).
func TestASecretSealedAfterTheSwitchFailsOnAChangeToEitherLayer(t *testing.T) {
	k := fixedRoot(t)
	k.SealInCascadeFromNowOn()
	sealed, err := k.Seal([]byte("webhook secret"), "webhook-secret")
	if err != nil {
		t.Fatal(err)
	}
	checkOuterLayer(t, k, sealed, "webhook-secret")
	checkInnerLayer(t, k, sealed, "webhook-secret")
}

// SealedAsNow says whether a value needs sealing again: it does when another key sealed it, and
// after the switch also when it has one layer only.
func TestSealedAsNowAsksForTheCurrentKeyAndAfterTheSwitchBothLayers(t *testing.T) {
	k := fixedRoot(t)
	one, _ := k.Seal([]byte("v"), "c")
	both, _ := k.SealCascade([]byte("v"), "c")
	other, _ := New(bytes.Repeat([]byte{8}, kekSize))
	foreign, _ := other.SealCascade([]byte("v"), "c")
	if !k.SealedAsNow(one) || !k.SealedAsNow(both) || k.SealedAsNow(foreign) {
		t.Fatal("before the switch a value of the current key in either layout is as now, of another key not")
	}
	k.SealInCascadeFromNowOn()
	if k.SealedAsNow(one) || !k.SealedAsNow(both) || k.SealedAsNow(foreign) {
		t.Fatal("after the switch only a value of the current key in both layers is as now")
	}
}
