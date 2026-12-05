// SPDX-License-Identifier: Apache-2.0

package keys

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kenwerk/kenwerk/internal/signature"
)

func TestSealOpen(t *testing.T) {
	k, err := LoadOrCreate(filepath.Join(t.TempDir(), "sub", "key"), true)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("totp seed")
	a, err := k.Seal(secret, "totp:1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := k.Seal(secret, "totp:1")
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same secret must differ")
	}
	if bytes.Contains(a, secret) {
		t.Fatal("the secret is readable in the sealed value")
	}
	got, err := k.Open(a, "totp:1")
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := k.Open(a, "totp:2"); err == nil {
		t.Fatal("a value opened under another context")
	}
	a[len(a)-1] ^= 1
	if _, err := k.Open(a, "totp:1"); err == nil {
		t.Fatal("a changed value was accepted")
	}
	if _, err := k.Open([]byte{9, 9}, "x"); err == nil {
		t.Fatal("garbage was accepted")
	}
	other, _ := LoadOrCreate(filepath.Join(t.TempDir(), "key"), true)
	b2, _ := k.Seal(secret, "c")
	if _, err := other.Open(b2, "c"); err == nil {
		t.Fatal("another key opened the value")
	}
}

func TestKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if _, err := LoadOrCreate(path, false); err == nil {
		t.Fatal("a missing key must be an error when create is false")
	}
	k1, err := LoadOrCreate(path, true)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key file is readable by others: %v", info.Mode())
	}
	k2, err := LoadOrCreate(path, true)
	if err != nil || !bytes.Equal(k1.current.kek, k2.current.kek) {
		t.Fatal("the key must survive a restart")
	}
	checkSameSigner(t, k1, k2)
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(path, true); err == nil {
		t.Fatal("a damaged key file must be refused, not replaced")
	}
}

// checkSameSigner checks that two keyrings of one key file sign as one installation.
func checkSameSigner(t *testing.T, k1, k2 *Keyring) {
	t.Helper()
	s1, _ := k1.InstallationSigner()
	s2, _ := k2.InstallationSigner()
	if !s1.Public().Equal(s2.Public()) {
		t.Fatal("the signing key must be stable")
	}
	msg := []byte("checkpoint")
	sig, err := s2.Sign(signature.ContextCheckpoint, msg)
	if err != nil || !s1.Public().Verify(signature.ContextCheckpoint, msg, sig) {
		t.Fatalf("signature does not verify: %v", err)
	}
}
