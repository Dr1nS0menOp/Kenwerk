// SPDX-License-Identifier: Apache-2.0

package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/kenwerk/kenwerk/internal/storage"
)

var errSource = errors.New("the source failed")

// storesUnderTest gives every store an installation can write to: the disk, and the encrypted
// store in both layouts.
func storesUnderTest(t *testing.T) map[string]storage.Store {
	t.Helper()
	disk, _, single := newStores(t)
	cascadeDisk, _, _ := newStores(t)
	return map[string]storage.Store{
		"disk":          disk,
		"single layer":  single,
		"cascade":       storage.NewEncrypted(cascadeDisk, keyring(t), cascade),
		"guarded store": storage.NewGuarded(storage.NewEncrypted(cascadeDisk, keyring(t), cascade)),
	}
}

// brokenAfter gives n bytes and then the error, on a read of its own.
func brokenAfter(plain []byte, err error) io.Reader {
	return io.MultiReader(bytes.NewReader(plain), iotest.ErrReader(err))
}

// storesNothing hands s sources that give n bytes and then want, in several ways of reading.
func storesNothing(t *testing.T, s storage.Store, n int, want error) {
	t.Helper()
	ctx := context.Background()
	for how, r := range map[string]io.Reader{
		"error on its own":     brokenAfter(randomBytes(t, n), want),
		"error with the bytes": iotest.DataErrReader(brokenAfter(randomBytes(t, n), want)),
		"half a buffer a time": iotest.HalfReader(brokenAfter(randomBytes(t, n), want)),
	} {
		obj, err := s.Put(ctx, "attachments/broken", r, 1<<20)
		if !errors.Is(err, want) || obj.Size != 0 || obj.SHA256 != nil {
			t.Errorf("%s: got %+v and %v", how, obj, err)
		}
		if _, err := s.Open(ctx, "attachments/broken"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("%s: something was stored: %v", how, err)
		}
	}
}

// A source that fails because its context ended gives the error of the context, so a request the
// browser gave up on is told from a fault.
func TestASourceThatFailsWithItsContextGivesTheErrorOfTheContext(t *testing.T) {
	for name, s := range storesUnderTest(t) {
		ctx, cancel := context.WithCancel(context.Background())
		r := io.MultiReader(bytes.NewReader(randomBytes(t, 100)), cancellingReader(cancel))
		if _, err := s.Put(ctx, "attachments/left", r, 1<<20); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// cancellingReader ends a context in the read that fails, as the body of a request does.
type cancellingReader context.CancelFunc

func (c cancellingReader) Read([]byte) (int, error) {
	c()
	return 0, io.ErrUnexpectedEOF
}

// A source that breaks off is not a file: the error comes back, whatever it is and wherever the
// source stopped, and nothing is stored under the key.
func TestASourceThatBreaksOffStoresNothing(t *testing.T) {
	ctx := context.Background()
	for name, s := range storesUnderTest(t) {
		for _, want := range []error{io.ErrUnexpectedEOF, errSource, fmt.Errorf("the line dropped: %w", io.EOF)} {
			for _, n := range []int{0, 1, 3, 4, 100, chunk - 1, chunk, chunk + 1, 100_000, 2*chunk - 1, 2 * chunk, 3*chunk + 7} {
				t.Run(fmt.Sprintf("%s, %d bytes, %v", name, n, want), func(t *testing.T) { storesNothing(t, s, n, want) })
			}
		}
		if listed, err := s.List(ctx); err != nil || len(listed) != 0 {
			t.Errorf("%s: something remains: %v %v", name, listed, err)
		}
	}
}

// A file that is written over keeps its earlier bytes when the new source breaks off.
func TestASourceThatBreaksOffLeavesTheEarlierFile(t *testing.T) {
	ctx := context.Background()
	earlier := randomBytes(t, chunk+9)
	for name, s := range storesUnderTest(t) {
		if _, err := s.Put(ctx, "attachments/kept", bytes.NewReader(earlier), 1<<20); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Put(ctx, "attachments/kept", brokenAfter(randomBytes(t, 100_000), io.ErrUnexpectedEOF), 1<<20); err == nil {
			t.Errorf("%s: a source that broke off was stored", name)
		}
		if got, err := readAll(t, s, "attachments/kept"); err != nil || !bytes.Equal(got, earlier) {
			t.Errorf("%s: the earlier file is not whole: %d bytes, %v", name, len(got), err)
		}
	}
}

// A whole file of any size around the chunk size comes back as it went in, however its source hands
// out the bytes: the end with the last bytes, one byte or half a buffer at a time.
func TestAWholeFileIsStoredHoweverItsSourceHandsItOut(t *testing.T) {
	ctx := context.Background()
	shapes := map[string]func(io.Reader) io.Reader{
		"at once":              func(r io.Reader) io.Reader { return r },
		"end with the bytes":   iotest.DataErrReader,
		"one byte at a time":   iotest.OneByteReader,
		"half a buffer a time": iotest.HalfReader,
	}
	for name, s := range storesUnderTest(t) {
		for _, n := range []int{0, 1, 3, 4, 5, chunk - 1, chunk, chunk + 1, 2*chunk - 1, 2 * chunk, 2*chunk + 1, 3 * chunk} {
			plain := randomBytes(t, n)
			sum := sha256.Sum256(plain)
			for how, shape := range shapes {
				obj, err := s.Put(ctx, "attachments/whole", shape(bytes.NewReader(plain)), int64(n))
				if err != nil || obj.Size != int64(n) || !bytes.Equal(obj.SHA256, sum[:]) {
					t.Fatalf("%s, %d bytes, %s: %+v %v", name, n, how, obj, err)
				}
				if got, err := readAll(t, s, "attachments/whole"); err != nil || !bytes.Equal(got, plain) {
					t.Fatalf("%s, %d bytes, %s: %d bytes came back, %v", name, n, how, len(got), err)
				}
			}
		}
	}
}

// brokenStore is a store whose objects break off after their first bytes when they are read.
type brokenStore struct {
	storage.Store
	after int64
}

type brokenObject struct {
	io.ReadSeekCloser
	r io.Reader
}

func (b brokenObject) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b brokenStore) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	f, err := b.Store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	return brokenObject{f, io.MultiReader(io.LimitReader(f, b.after), iotest.ErrReader(io.ErrUnexpectedEOF))}, nil
}

// A stored file whose first bytes cannot be read is not taken for a plain one: that would hand out
// or encrypt again a file that is encrypted already.
func TestAStoredFileWhoseStartCannotBeReadIsNotTakenForAPlainOne(t *testing.T) {
	ctx := context.Background()
	disk, _, _ := newStores(t)
	keys := keyring(t)
	if _, err := storage.NewEncrypted(disk, keys, singleLayer).Put(ctx, "attachments/a", bytes.NewReader([]byte("secret")), 100); err != nil {
		t.Fatal(err)
	}
	enc := storage.NewEncrypted(brokenStore{disk, 2}, keys, singleLayer)
	if _, err := enc.Open(ctx, "attachments/a"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("open: %v", err)
	}
	if encrypted, err := enc.IsEncrypted(ctx, "attachments/a"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("is encrypted: %v %v", encrypted, err)
	}
	if _, err := enc.WrappedKey(ctx, "attachments/a"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("wrapped key: %v", err)
	}
}
