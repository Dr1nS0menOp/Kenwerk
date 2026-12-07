// SPDX-License-Identifier: Apache-2.0

package storage

import (
	"bytes"
	"testing"
)

// Each layer of the cascade is checked on its own: a chunk whose inner layer was changed and
// whose outer layer was then sealed again, as someone who broke only XChaCha20-Poly1305 could,
// still fails; and so does one whose outer layer was changed (spec 112, D14).
func TestEachLayerOfACascadedChunkIsCheckedOnItsOwn(t *testing.T) {
	chunks, _, err := cascadeKeys(bytes.Repeat([]byte{1}, dataKeySize), bytes.Repeat([]byte{2}, cascadeSaltSize))
	if err != nil {
		t.Fatal(err)
	}
	aad := chunkAAD(3, false)
	sealed := chunks.seal(3, []byte("a chunk of a file"), aad)
	if got, err := chunks.open(nil, 3, sealed, aad); err != nil || string(got) != "a chunk of a file" {
		t.Fatalf("a whole chunk: %q %v", got, err)
	}

	inner, err := chunks.outer.Open(nil, indexNonce(chunks.outer.NonceSize(), 3), sealed, aad)
	if err != nil {
		t.Fatal(err)
	}
	inner[0] ^= 1
	// #nosec G407 -- the nonce is the chunk index under a key of this file alone, as the product seals.
	resealed := chunks.outer.Seal(nil, indexNonce(chunks.outer.NonceSize(), 3), inner, aad)
	if _, err := chunks.open(nil, 3, resealed, aad); err == nil {
		t.Fatal("a changed inner layer opened")
	}

	outer := bytes.Clone(sealed)
	outer[len(outer)-1] ^= 1
	if _, err := chunks.open(nil, 3, outer, aad); err == nil {
		t.Fatal("a changed outer layer opened")
	}
	if _, err := chunks.open(nil, 4, sealed, chunkAAD(4, false)); err == nil {
		t.Fatal("a chunk opened at another position")
	}
}
