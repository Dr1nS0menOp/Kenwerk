// SPDX-License-Identifier: Apache-2.0

package signature_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// endorsementFile is the one place where Kenwerk makes an Ed25519 signature: the old key's
// endorsement of the new one at the switch (spec 112, D6).
const endorsementFile = "internal/keys/signing.go"

// ed25519Signing matches every way to make an Ed25519 signature or a key that could.
var ed25519Signing = regexp.MustCompile(`ed25519\.(Sign|NewKeyFromSeed|GenerateKey)\b|\.Sign\(rand|crypto\.Hash\(0\)`)

// Nothing in the product signs with Ed25519 any more, except the endorsement of the switch: a
// new signature is always SLH-DSA (spec 112, D1).
func TestEd25519SignsOnlyTheEndorsementOfTheSwitch(t *testing.T) {
	root, err := os.OpenRoot("../..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	found, err := filesSigningWithEd25519(root.FS())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != endorsementFile {
		t.Fatalf("Ed25519 signs in %v; only %s may, for the endorsement of the switch", found, endorsementFile)
	}
}

// filesSigningWithEd25519 lists the Go files of the product, tests left out, that make an
// Ed25519 signature or key.
func filesSigningWithEd25519(fsys fs.FS) ([]string, error) {
	var found []string
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return skipOutsideGo(d.Name())
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, err := fs.ReadFile(fsys, path)
		if err == nil && ed25519Signing.Match(body) {
			found = append(found, path)
		}
		return err
	})
	return found, err
}

// skipOutsideGo skips the folders that hold no Go code of the product.
func skipOutsideGo(name string) error {
	switch name {
	case "node_modules", ".git", "web", "docs":
		return fs.SkipDir
	}
	return nil
}
