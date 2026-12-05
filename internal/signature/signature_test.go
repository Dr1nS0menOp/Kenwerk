// SPDX-License-Identifier: Apache-2.0

package signature_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/signature"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// One key-generation vector of SLH-DSA-SHAKE-256s from NIST's ACVP server (tcId 91, as circl
// v1.6.5 ships it in sign/slhdsa/testdata). It goes through NewSigner, the path that derives the
// installation key, so a library that reads its seed in another order fails here (spec 112, D2).
func TestKeyGenerationMatchesTheACVPVector(t *testing.T) {
	seed := append(append(mustHex(t, "7D88445A7B0022F12E9E2D74755431505FF6DB1C38A8CE44864D34CFF1A12CE0"),
		mustHex(t, "FF2CD133AD00728EB29DD0CE881C41C640F2E28861555B59D4E0BAA0447BB542")...),
		mustHex(t, "87A133B92EB6C81771AE002819B4C0300FA63CD7181C805096BFB16067F52A45")...)
	want := mustHex(t, "87A133B92EB6C81771AE002819B4C0300FA63CD7181C805096BFB16067F52A45"+
		"CC785237C24D9235B6BC3194B79E5A9F953388EA745D7CFB87826A94E5B271D5")
	s, err := signature.NewSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Public(); got.Algorithm != signature.SLHDSASHAKE256s || !bytes.Equal(got.Key, want) {
		t.Fatalf("public key %x, want %x", got.Key, want)
	}
}

func TestASeedOfTheWrongSizeIsRefused(t *testing.T) {
	for _, n := range []int{0, signature.SeedSize - 1, signature.SeedSize + 1} {
		if _, err := signature.NewSigner(make([]byte, n)); err == nil {
			t.Fatalf("a seed of %d bytes was taken", n)
		}
	}
}

var testSigner = func() *signature.Signer {
	s, err := signature.NewSigner(bytes.Repeat([]byte{4}, signature.SeedSize))
	if err != nil {
		panic(err)
	}
	return s
}()

func TestASignatureVerifiesAndATamperedOneFails(t *testing.T) {
	msg := []byte("the head of the chain")
	sig, err := testSigner.Sign(signature.ContextCheckpoint, msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sig) != signature.Size {
		t.Fatalf("signature of %d bytes, want %d", len(sig), signature.Size)
	}
	public := testSigner.Public()
	if !public.Verify(signature.ContextCheckpoint, msg, sig) {
		t.Fatal("a good signature does not verify")
	}
	for name, bad := range map[string]func() ([]byte, []byte){
		"a flipped bit at the start": func() ([]byte, []byte) { s := bytes.Clone(sig); s[0] ^= 1; return msg, s },
		"a flipped bit at the end":   func() ([]byte, []byte) { s := bytes.Clone(sig); s[len(s)-1] ^= 0x80; return msg, s },
		"a cut signature":            func() ([]byte, []byte) { return msg, sig[:len(sig)-1] },
		"another message":            func() ([]byte, []byte) { return []byte("the head of the chain!"), sig },
		"no signature":               func() ([]byte, []byte) { return msg, nil },
	} {
		m, s := bad()
		if public.Verify(signature.ContextCheckpoint, m, s) {
			t.Errorf("%s verifies", name)
		}
	}
}

func TestSignaturesOfOnePurposeDoNotVerifyForAnother(t *testing.T) {
	msg := []byte("forty bytes of position and hash")
	sig, err := testSigner.Sign(signature.ContextCheckpoint, msg)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{signature.ContextAnchor, signature.ContextKeyEra, signature.ContextKeySwitch, signature.ContextBundle, ""} {
		if testSigner.Public().Verify(other, msg, sig) {
			t.Errorf("a checkpoint signature verifies as %q", other)
		}
	}
}

func TestAKeyOfTheWrongSizeOrAlgorithmNeverVerifies(t *testing.T) {
	msg := []byte("m")
	sig, err := testSigner.Sign(signature.ContextBundle, msg)
	if err != nil {
		t.Fatal(err)
	}
	good := testSigner.Public()
	for name, key := range map[string]signature.PublicKey{
		"short":             {Algorithm: signature.SLHDSASHAKE256s, Key: good.Key[:32]},
		"named ed25519":     {Algorithm: signature.Ed25519, Key: good.Key},
		"unknown algorithm": {Algorithm: "rsa", Key: good.Key},
		"empty":             {},
	} {
		if key.Valid() || key.Verify(signature.ContextBundle, msg, sig) {
			t.Errorf("a %s key verifies", name)
		}
	}
}

// Ed25519 signatures from before the switch stay verifiable (spec 112, D7).
func TestAnOldEd25519SignatureStillVerifies(t *testing.T) {
	private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, ed25519.SeedSize))
	msg := []byte("an old checkpoint")
	sig := ed25519.Sign(private, msg)
	public := signature.PublicKey{Algorithm: signature.Ed25519, Key: private.Public().(ed25519.PublicKey)}
	if !public.Verify("ignored", msg, sig) {
		t.Fatal("an old signature does not verify")
	}
	sig[3] ^= 1
	if public.Verify("ignored", msg, sig) {
		t.Fatal("a tampered old signature verifies")
	}
}

func TestTheIDOfAKeyIsShortAndStable(t *testing.T) {
	id := testSigner.Public().ID()
	if len(id) != 16 || id != testSigner.Public().ID() {
		t.Fatalf("id %q", id)
	}
}

func TestOnlyKnownAlgorithmsAreRead(t *testing.T) {
	for _, name := range []string{"ed25519", "slh-dsa-shake-256s"} {
		if _, err := signature.ParseAlgorithm(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := signature.ParseAlgorithm("slh-dsa-shake-256f"); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("an unknown algorithm was read: %v", err)
	}
}
