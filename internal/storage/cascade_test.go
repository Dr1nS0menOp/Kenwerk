// SPDX-License-Identifier: Apache-2.0

package storage_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// cascadeStores are a store of before the switch and one of after it, over the same disk and keys.
func cascadeStores(t *testing.T) (string, *storage.Encrypted, *storage.Encrypted) {
	t.Helper()
	root := t.TempDir()
	disk, err := storage.NewDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	k := keyring(t)
	return root, storage.NewEncrypted(disk, k, singleLayer), storage.NewEncrypted(disk, k, cascade)
}

// A file of the cascade does not open when any part of it is changed: a byte of a chunk, the
// commitment to its key, the order of its chunks, or its length (spec 112, D14).
func TestTamperingWithEitherLayerOfACascadeFails(t *testing.T) {
	ctx := context.Background()
	const overhead = 32
	for name, tamper := range map[string]func(stored []byte) []byte{
		"a byte of a chunk": func(s []byte) []byte { s[len(s)-chunk] ^= 1; return s },
		"the commitment": func(s []byte) []byte {
			wrapped := int(s[4])<<8 | int(s[5])
			s[6+wrapped+16] ^= 1
			return s
		},
		"two chunks swapped": func(s []byte) []byte {
			end := len(s) - (10 + overhead)
			first, second := end-2*(chunk+overhead), end-(chunk+overhead)
			a := bytes.Clone(s[first:second])
			copy(s[first:second], s[second:end])
			copy(s[second:end], a)
			return s
		},
		"cut at a chunk border": func(s []byte) []byte { return s[:len(s)-(10+overhead)] },
		"the layout of DFE1":    func(s []byte) []byte { s[3] = '1'; return s },
	} {
		t.Run(name, func(t *testing.T) {
			root, _, after := cascadeStores(t)
			if _, err := after.Put(ctx, "attachments/a", bytes.NewReader(randomBytes(t, 3*chunk+10)), 1<<20); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "attachments", "a")
			stored, err := os.ReadFile(path) // #nosec G304 -- the file this test wrote in its own temporary folder.
			if err != nil {
				t.Fatal(err)
			}
			if string(stored[:4]) != "DFE2" {
				t.Fatalf("the file starts with %q", stored[:4])
			}
			if err := os.WriteFile(path, tamper(stored), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := readAll(t, after, "attachments/a"); !errors.Is(err, storage.ErrUnreadable) {
				t.Fatalf("a changed cascade gave %d bytes and %v", len(got), err)
			}
		})
	}
}

// The file key of a cascade is wrapped in both layers too, so a key of the keyring that seals
// with one layer only is no way in.
func TestTheKeyOfACascadedFileIsWrappedInBothLayers(t *testing.T) {
	_, _, after := cascadeStores(t)
	ctx := context.Background()
	if _, err := after.Put(ctx, "attachments/a", bytes.NewReader([]byte("secret")), 100); err != nil {
		t.Fatal(err)
	}
	wrapped, err := after.WrappedKey(ctx, "attachments/a")
	if err != nil {
		t.Fatal(err)
	}
	if !keys.Cascaded(wrapped) {
		t.Fatal("the key of a cascaded file is wrapped in one layer")
	}
}

// During the move, a file of before the switch still reads; the move puts it in the cascade
// with the same bytes, and a second move does nothing (spec 112, D15).
func TestOldFilesStillReadDuringTheMove(t *testing.T) {
	_, before, after := cascadeStores(t)
	ctx := context.Background()
	plain := randomBytes(t, 2*chunk+7)
	if _, err := before.Put(ctx, "attachments/old", bytes.NewReader(plain), 1<<20); err != nil {
		t.Fatal(err)
	}
	if cascaded, err := after.IsCascaded(ctx, "attachments/old"); err != nil || cascaded {
		t.Fatalf("written before the switch: cascaded %v, %v", cascaded, err)
	}
	if got, err := readAll(t, after, "attachments/old"); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("an old file during the move: %v", err)
	}
	if moved, err := after.MoveToCascade(ctx, "attachments/old"); err != nil || !moved {
		t.Fatalf("moved %v: %v", moved, err)
	}
	if cascaded, err := after.IsCascaded(ctx, "attachments/old"); err != nil || !cascaded {
		t.Fatalf("after the move: cascaded %v, %v", cascaded, err)
	}
	if got, err := readAll(t, before, "attachments/old"); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("the bytes after the move: %v", err)
	}
	if moved, err := after.MoveToCascade(ctx, "attachments/old"); err != nil || moved {
		t.Fatalf("a second move: %v %v", moved, err)
	}
}

// Every size around the chunk borders comes back whole from the cascade.
func TestSizesAtTheChunkBordersRoundTripInTheCascade(t *testing.T) {
	_, _, after := cascadeStores(t)
	ctx := context.Background()
	for _, n := range []int{0, 1, chunk - 1, chunk, chunk + 1, 3 * chunk} {
		plain := randomBytes(t, n)
		obj, err := after.Put(ctx, "attachments/x", bytes.NewReader(plain), int64(n))
		if err != nil || obj.Size != int64(n) {
			t.Fatalf("size %d: %+v %v", n, obj, err)
		}
		if got, err := readAll(t, after, "attachments/x"); err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d did not come back: %d bytes, %v", n, len(got), err)
		}
	}
}
