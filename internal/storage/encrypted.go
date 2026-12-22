// SPDX-License-Identifier: Apache-2.0

package storage

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Sealer wraps and unwraps the data key of one file. keys.Keyring is one.
type Sealer interface {
	Seal(plaintext []byte, context string) ([]byte, error)
	// SealCascade wraps with AES-256-GCM and then XChaCha20-Poly1305 (spec 112, D14). Open
	// opens what either made.
	SealCascade(plaintext []byte, context string) ([]byte, error)
	Open(sealed []byte, context string) ([]byte, error)
}

// ErrUnreadable means a stored file could not be decrypted: the key is wrong or missing, or
// the file was changed or cut short. Nothing of such a file is ever handed out.
var ErrUnreadable = errors.New("storage: the file cannot be decrypted")

// ErrNotEncrypted means a plain file was found after every file was encrypted, so it is refused.
var ErrNotEncrypted = errors.New("storage: the file is not encrypted")

// The layouts of an encrypted file. Every file has its own data key, wrapped by the
// key-encryption key and bound to the object key, so a file cannot be moved under another name.
// The body is cut in chunks, so memory does not grow with the file and a range read decrypts
// only the chunks it needs. The last chunk is sealed as the last, so a file cut at a chunk
// border does not open.
//
// DFE1 (SEC-725) seals each chunk with AES-256-GCM. DFE2 (spec 112, D14) seals each chunk with
// AES-256-GCM and the result again with XChaCha20-Poly1305, under two keys derived apart from
// the file key, and keeps a commitment to that key in the header: one broken cipher opens
// nothing.
var (
	magic        = []byte("DFE1")
	cascadeMagic = []byte("DFE2")
)

const (
	magicSize   = 4
	chunkPlain  = 64 << 10
	tagSize     = 16
	saltSize    = 8
	dataKeySize = 32
	// cascadeSaltSize is the salt of the derivation of the layer keys of a DFE2 file.
	cascadeSaltSize = 16
	// commitmentSize is the commitment to the file key in a DFE2 header.
	commitmentSize = 32
	// Sealed data keys are about 120 bytes; the limit keeps a damaged header from asking for much memory.
	maxWrappedKey = 1024
)

// The labels with which the keys of the two layers and the commitment are derived from the
// file key of a DFE2 file (spec 112, D14).
const (
	aesLayerLabel    = "kenwerk file layer aes-256-gcm v1"
	chachaLayerLabel = "kenwerk file layer xchacha20-poly1305 v1"
	commitmentLabel  = "kenwerk file key commitment v1"
)

// layout is how a file is encrypted.
type layout int

const (
	// singleLayer is DFE1: AES-256-GCM.
	singleLayer layout = iota + 1
	// cascadeLayers is DFE2: AES-256-GCM inside XChaCha20-Poly1305.
	cascadeLayers
)

// layoutOf reads the layout from the first bytes of a stored file; false for a plain file.
func layoutOf(head []byte) (layout, bool) {
	switch {
	case bytes.Equal(head, magic):
		return singleLayer, true
	case bytes.Equal(head, cascadeMagic):
		return cascadeLayers, true
	}
	return 0, false
}

// EncryptionState is what the store asks the installation. Each answer is read rarely and
// cached, and once true it stays true.
type EncryptionState struct {
	// EveryFileEncrypted says whether every stored file is encrypted, so plain ones are refused.
	EveryFileEncrypted func(ctx context.Context) (bool, error)
	// WriteCascade says whether new files are written as DFE2: from the switch of spec 112 on,
	// when no node of an older release, which cannot read them, runs any more (D15).
	WriteCascade func(ctx context.Context) (bool, error)
}

// Encrypted stores files encrypted, on top of another store. It still reads plain files written
// before encryption, until every file has been encrypted; after that it refuses them. It reads
// DFE1 and DFE2 files alike.
type Encrypted struct {
	inner        Store
	sealer       Sealer
	allDone      *stickyFlag
	writeCascade *stickyFlag
}

// recheckState is how long an answer of the EncryptionState is kept.
const recheckState = time.Minute

// stickyFlag caches a yes-or-no question that, once yes, stays yes.
type stickyFlag struct {
	ask func(ctx context.Context) (bool, error)

	mu        sync.Mutex
	yes       bool
	checkedAt time.Time
}

func (s *stickyFlag) get(ctx context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.yes || time.Since(s.checkedAt) < recheckState {
		return s.yes, nil
	}
	yes, err := s.ask(ctx)
	if err != nil {
		return false, err
	}
	s.yes, s.checkedAt = yes, time.Now()
	return yes, nil
}

func (s *stickyFlag) set() {
	s.mu.Lock()
	s.yes = true
	s.mu.Unlock()
}

// NewEncrypted wraps a store. state says when plain files are refused and when new files are
// written in the cascade.
func NewEncrypted(inner Store, sealer Sealer, state EncryptionState) *Encrypted {
	return &Encrypted{inner: inner, sealer: sealer,
		allDone: &stickyFlag{ask: state.EveryFileEncrypted}, writeCascade: &stickyFlag{ask: state.WriteCascade}}
}

func keyContext(key string) string { return "storage-file:" + key }

// MaxCiphertext is the most a file of n plain bytes takes when stored, in either layout.
func MaxCiphertext(n int64) int64 {
	chunks := n / chunkPlain
	if n%chunkPlain != 0 || n == 0 {
		chunks++
	}
	return magicSize + 2 + maxWrappedKey + cascadeSaltSize + commitmentSize + n + chunks*2*tagSize
}

// Put encrypts r while it is stored, in the cascade once the installation writes it. Size and
// SHA256 describe the plain file.
func (e *Encrypted) Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (Object, error) {
	cascade, err := e.writeCascade.get(ctx)
	if err != nil {
		return Object{}, fmt.Errorf("storage: check the layout to write: %v", err)
	}
	l := singleLayer
	if cascade {
		l = cascadeLayers
	}
	return e.put(ctx, key, r, maxBytes, l)
}

func (e *Encrypted) put(ctx context.Context, key string, r io.Reader, maxBytes int64, l layout) (Object, error) {
	header, chunks, err := newFileCipher(l, e.sealer, keyContext(key))
	if err != nil {
		return Object{}, err
	}
	enc := newEncryptingReader(r, header, chunks, maxBytes)
	if _, err := e.inner.Put(ctx, key, enc, MaxCiphertext(maxBytes)); err != nil {
		if errors.Is(err, errTooLargePlain) || errors.Is(err, ErrTooLarge) {
			return Object{}, ErrTooLarge
		}
		return Object{}, err
	}
	return Object{Size: enc.plainSize, SHA256: enc.hash.Sum(nil)}, nil
}

// Open decrypts a stored file. A wrong key, a changed file or a file cut short fails here, before
// any of it is read, so a caller can still answer with an error instead of half a file.
func (e *Encrypted) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	f, err := e.inner.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	head := make([]byte, magicSize)
	n, err := readUpTo(f, head)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	l, encrypted := layoutOf(head[:n])
	if !encrypted {
		return e.openPlain(ctx, f)
	}
	d, err := openDecrypting(f, e.sealer, keyContext(key), l)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return d, nil
}

func (e *Encrypted) openPlain(ctx context.Context, f io.ReadSeekCloser) (io.ReadSeekCloser, error) {
	done, err := e.allDone.get(ctx)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("storage: check encryption state: %v", err)
	}
	if done {
		_ = f.Close()
		return nil, ErrNotEncrypted
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// storedLayout reads the layout of a stored file from its first bytes only.
func (e *Encrypted) storedLayout(ctx context.Context, key string) (layout, bool, error) {
	f, err := e.inner.Open(ctx, key)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, magicSize)
	n, err := readUpTo(f, head)
	if err != nil {
		return 0, false, err
	}
	l, encrypted := layoutOf(head[:n])
	return l, encrypted, nil
}

// IsEncrypted says whether a stored file is already encrypted, in either layout.
func (e *Encrypted) IsEncrypted(ctx context.Context, key string) (bool, error) {
	_, encrypted, err := e.storedLayout(ctx, key)
	return encrypted, err
}

// IsCascaded says whether a stored file is in the cascade of spec 112 (DFE2).
func (e *Encrypted) IsCascaded(ctx context.Context, key string) (bool, error) {
	l, _, err := e.storedLayout(ctx, key)
	return l == cascadeLayers, err
}

// EncryptInPlace rewrites one plain stored file encrypted, under the same key. The new file
// replaces the old one at once, so readers see either the whole old or the whole new file.
func (e *Encrypted) EncryptInPlace(ctx context.Context, key string) error {
	f, err := e.inner.Open(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = e.Put(ctx, key, f, size)
	return err
}

// WrappedKey returns the sealed data key from the header of a stored file, without opening
// it, so a caller can see which key-encryption key protects the file. A plain file gives
// ErrNotEncrypted, a damaged header ErrUnreadable.
func (e *Encrypted) WrappedKey(ctx context.Context, key string) ([]byte, error) {
	f, err := e.inner.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, magicSize)
	n, err := readUpTo(f, head)
	if err != nil {
		return nil, err
	}
	if _, encrypted := layoutOf(head[:n]); !encrypted {
		return nil, ErrNotEncrypted
	}
	return readWrappedKey(f)
}

// readWrappedKey reads the length and the bytes of the wrapped key that follow the magic.
func readWrappedKey(f io.Reader) ([]byte, error) {
	var length [2]byte
	if _, err := io.ReadFull(f, length[:]); err != nil {
		return nil, ErrUnreadable
	}
	size := int(binary.BigEndian.Uint16(length[:]))
	if size == 0 || size > maxWrappedKey {
		return nil, ErrUnreadable
	}
	wrapped := make([]byte, size)
	if _, err := io.ReadFull(f, wrapped); err != nil {
		return nil, ErrUnreadable
	}
	return wrapped, nil
}

// Reseal encrypts a stored file again under the same name with a new data key, which the
// current key-encryption key wraps. It reads the file through Open, so a file that does not
// decrypt is left as it is. The new file replaces the old one at once.
func (e *Encrypted) Reseal(ctx context.Context, key string) error {
	f, size, err := e.openWhole(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = e.Put(ctx, key, f, size)
	return err
}

// MoveToCascade seals a stored file again in the cascade (DFE2), under the same name, and
// reports false when it was in the cascade already. Like Reseal, a file that does not decrypt
// is left as it is, and the new file replaces the old one at once.
func (e *Encrypted) MoveToCascade(ctx context.Context, key string) (bool, error) {
	if cascaded, err := e.IsCascaded(ctx, key); err != nil || cascaded {
		return false, err
	}
	f, size, err := e.openWhole(ctx, key)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	if _, err := e.put(ctx, key, f, size, cascadeLayers); err != nil {
		return false, err
	}
	return true, nil
}

// openWhole opens a stored file at its start and says its plain size.
func (e *Encrypted) openWhole(ctx context.Context, key string) (io.ReadSeekCloser, int64, error) {
	f, err := e.Open(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, size, nil
}

// MarkEveryFileEncrypted tells this store at once that plain files are now refused.
func (e *Encrypted) MarkEveryFileEncrypted() { e.allDone.set() }

// Delete removes a file.
func (e *Encrypted) Delete(ctx context.Context, key string) error { return e.inner.Delete(ctx, key) }

// List names the stored files. Sizes are the stored sizes, a little larger than the plain files.
func (e *Encrypted) List(ctx context.Context) ([]Listed, error) { return e.inner.List(ctx) }

// Healthy checks the store below.
func (e *Encrypted) Healthy(ctx context.Context) error { return e.inner.Healthy(ctx) }

// Space passes on the room of the store below, when it knows it.
func (e *Encrypted) Space(ctx context.Context) (free, total uint64, err error) {
	s, ok := e.inner.(Spacer)
	if !ok {
		return 0, 0, errors.New("storage: the store does not know its room")
	}
	return s.Space(ctx)
}

var errTooLargePlain = errors.New("storage: plain file too large")

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkAAD(index uint64, last bool) []byte {
	aad := make([]byte, 9)
	binary.BigEndian.PutUint64(aad, index)
	if last {
		aad[8] = 1
	}
	return aad
}

// maxChunks keeps the counter in the nonce of DFE1 from wrapping: 2^32 chunks of 64 KiB is 256 TiB.
const maxChunks = 1 << 32

// chunkCipher seals and opens the chunks of one file.
type chunkCipher interface {
	seal(index uint64, plain, aad []byte) []byte
	open(dst []byte, index uint64, sealed, aad []byte) ([]byte, error)
	// overhead is how much larger a sealed chunk is than its plain bytes.
	overhead() int
}

// gcmChunks is DFE1: the nonce is the file's random salt and the chunk index.
type gcmChunks struct {
	aead cipher.AEAD
	salt []byte
}

func (g gcmChunks) nonce(index uint64) []byte {
	nonce := make([]byte, 12)
	copy(nonce, g.salt)
	binary.BigEndian.PutUint32(nonce[saltSize:], uint32(index)) // #nosec G115 -- index stays below maxChunks.
	return nonce
}

func (g gcmChunks) seal(index uint64, plain, aad []byte) []byte {
	return g.aead.Seal(nil, g.nonce(index), plain, aad)
}

func (g gcmChunks) open(dst []byte, index uint64, sealed, aad []byte) ([]byte, error) {
	return g.aead.Open(dst, g.nonce(index), sealed, aad)
}

func (gcmChunks) overhead() int { return tagSize }

// cascadeChunks is DFE2: each layer has a key of its own, derived for this file only, so the
// chunk index alone is a nonce that never repeats under a key.
type cascadeChunks struct {
	inner cipher.AEAD // AES-256-GCM
	outer cipher.AEAD // XChaCha20-Poly1305
}

func indexNonce(size int, index uint64) []byte {
	nonce := make([]byte, size)
	binary.BigEndian.PutUint64(nonce[size-8:], index)
	return nonce
}

// seal seals a chunk in both layers. gosec takes indexNonce for a fixed nonce; it is the chunk
// index, which never repeats under the keys of one file (spec 112, D14).
func (c cascadeChunks) seal(index uint64, plain, aad []byte) []byte {
	inner := c.inner.Seal(nil, indexNonce(c.inner.NonceSize(), index), plain, aad) // #nosec G407 -- see above.
	return c.outer.Seal(nil, indexNonce(c.outer.NonceSize(), index), inner, aad)   // #nosec G407 -- see above.
}

func (c cascadeChunks) open(dst []byte, index uint64, sealed, aad []byte) ([]byte, error) {
	inner, err := c.outer.Open(nil, indexNonce(c.outer.NonceSize(), index), sealed, aad)
	if err != nil {
		return nil, err
	}
	return c.inner.Open(dst, indexNonce(c.inner.NonceSize(), index), inner, aad)
}

func (cascadeChunks) overhead() int { return 2 * tagSize }

// cascadeKeys derives the keys of both layers and the commitment from a file key and its salt.
func cascadeKeys(fileKey, salt []byte) (cascadeChunks, []byte, error) {
	derive := func(label string) ([]byte, error) { return hkdf.Key(sha256.New, fileKey, salt, label, 32) }
	aesKey, err := derive(aesLayerLabel)
	if err != nil {
		return cascadeChunks{}, nil, err
	}
	chachaKey, err := derive(chachaLayerLabel)
	if err != nil {
		return cascadeChunks{}, nil, err
	}
	commitment, err := derive(commitmentLabel)
	if err != nil {
		return cascadeChunks{}, nil, err
	}
	inner, err := newGCM(aesKey)
	if err != nil {
		return cascadeChunks{}, nil, err
	}
	outer, err := chacha20poly1305.NewX(chachaKey)
	if err != nil {
		return cascadeChunks{}, nil, err
	}
	return cascadeChunks{inner: inner, outer: outer}, commitment, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return b, err
}

// newFileCipher makes a new data key, wraps it, and gives the header of the stored file and the
// cipher of its chunks.
func newFileCipher(l layout, sealer Sealer, context string) ([]byte, chunkCipher, error) {
	dataKey, err := randomBytes(dataKeySize)
	if err != nil {
		return nil, nil, err
	}
	seal, head, saltLen := sealer.Seal, magic, saltSize
	if l == cascadeLayers {
		seal, head, saltLen = sealer.SealCascade, cascadeMagic, cascadeSaltSize
	}
	wrapped, err := seal(dataKey, context)
	if err != nil {
		return nil, nil, fmt.Errorf("storage: seal the file key: %v", err)
	}
	if len(wrapped) > maxWrappedKey {
		return nil, nil, errors.New("storage: sealed file key too large")
	}
	salt, err := randomBytes(saltLen)
	if err != nil {
		return nil, nil, err
	}
	header := append([]byte(nil), head...)
	header = binary.BigEndian.AppendUint16(header, uint16(len(wrapped))) // #nosec G115 -- at most maxWrappedKey.
	header = append(append(header, wrapped...), salt...)
	if l == singleLayer {
		aead, err := newGCM(dataKey)
		return header, gcmChunks{aead: aead, salt: salt}, err
	}
	chunks, commitment, err := cascadeKeys(dataKey, salt)
	return append(header, commitment...), chunks, err
}

// encryptingReader turns a plain stream into the stored layout while it is read.
type encryptingReader struct {
	src     io.Reader
	chunks  chunkCipher
	out     bytes.Buffer
	buf     []byte
	next    []byte
	index   uint64
	ended   bool
	maxSize int64

	plainSize int64
	hash      hash.Hash
}

func newEncryptingReader(src io.Reader, header []byte, chunks chunkCipher, maxSize int64) *encryptingReader {
	r := &encryptingReader{src: src, chunks: chunks, maxSize: maxSize, hash: sha256.New(),
		buf: make([]byte, 0, chunkPlain), next: make([]byte, 0, chunkPlain)}
	r.out.Write(header)
	return r
}

func (r *encryptingReader) Read(p []byte) (int, error) {
	for r.out.Len() == 0 {
		if r.ended {
			return 0, io.EOF
		}
		if err := r.fill(); err != nil {
			return 0, err
		}
	}
	return r.out.Read(p)
}

// fill reads one chunk ahead, so it knows whether the chunk in hand is the last one.
func (r *encryptingReader) fill() error {
	if len(r.buf) == 0 && r.index == 0 {
		chunk, err := r.readChunk()
		if err != nil {
			return err
		}
		r.buf = append(r.buf[:0], chunk...)
	}
	more, err := r.readChunk()
	if err != nil {
		return err
	}
	last := len(more) == 0
	if r.index >= maxChunks {
		return errTooLargePlain
	}
	r.out.Write(r.chunks.seal(r.index, r.buf, chunkAAD(r.index, last)))
	r.index++
	r.buf = append(r.buf[:0], more...)
	r.ended = last
	return nil
}

// readUpTo fills buf from r, or reads less when r ends first, and says how much. Only io.EOF itself is
// the end, as for io.Copy: io.ReadFull gives io.ErrUnexpectedEOF both for a short end and for a source
// that broke off, such as an HTTP body, so its answer cannot tell a whole file from a part of one.
func readUpTo(r io.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := r.Read(buf[n:])
		n += m
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// readChunk reads up to one full chunk of plain bytes, counting and hashing them.
func (r *encryptingReader) readChunk() ([]byte, error) {
	r.next = r.next[:chunkPlain]
	n, err := readUpTo(r.src, r.next)
	if err != nil {
		return nil, err
	}
	r.plainSize += int64(n)
	if r.plainSize > r.maxSize {
		return nil, errTooLargePlain
	}
	r.hash.Write(r.next[:n])
	return r.next[:n], nil
}

// decrypting reads a stored file as its plain bytes, one chunk at a time.
type decrypting struct {
	f          io.ReadSeekCloser
	chunks     chunkCipher
	cipherSize int64  // the stored size of a full chunk
	body       int64  // where the first chunk starts
	count      uint64 // how many chunks
	size       int64  // plain size
	pos        int64

	cached int64 // index of the chunk in plain, or -1
	plain  []byte
}

// openFileCipher reads the rest of the header after the magic, unwraps the data key, and gives
// the cipher of the chunks and where they start.
func openFileCipher(f io.Reader, sealer Sealer, context string, l layout) (chunkCipher, int64, error) {
	wrapped, err := readWrappedKey(f)
	if err != nil {
		return nil, 0, err
	}
	dataKey, err := sealer.Open(wrapped, context)
	if err != nil {
		return nil, 0, ErrUnreadable
	}
	saltLen := saltSize
	if l == cascadeLayers {
		saltLen = cascadeSaltSize + commitmentSize
	}
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(f, salt); err != nil {
		return nil, 0, ErrUnreadable
	}
	body := int64(magicSize + 2 + len(wrapped) + saltLen)
	if l == singleLayer {
		aead, err := newGCM(dataKey)
		if err != nil {
			return nil, 0, ErrUnreadable
		}
		return gcmChunks{aead: aead, salt: salt}, body, nil
	}
	chunks, commitment, err := cascadeKeys(dataKey, salt[:cascadeSaltSize])
	if err != nil || subtle.ConstantTimeCompare(commitment, salt[cascadeSaltSize:]) != 1 {
		return nil, 0, ErrUnreadable
	}
	return chunks, body, nil
}

func openDecrypting(f io.ReadSeekCloser, sealer Sealer, context string, l layout) (*decrypting, error) {
	chunks, body, err := openFileCipher(f, sealer, context, l)
	if err != nil {
		return nil, err
	}
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	overhead := int64(chunks.overhead())
	cipherSize := chunkPlain + overhead
	stored := end - body
	if stored < overhead {
		return nil, ErrUnreadable
	}
	count := (stored + cipherSize - 1) / cipherSize
	lastLen := stored - (count-1)*cipherSize
	if lastLen < overhead {
		return nil, ErrUnreadable
	}
	d := &decrypting{f: f, chunks: chunks, cipherSize: cipherSize, body: body, count: uint64(count),
		size: (count-1)*chunkPlain + lastLen - overhead, cached: -1}
	// Opening the last chunk proves the key, and that the file was not cut short.
	if _, err := d.chunk(count - 1); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *decrypting) chunk(index int64) ([]byte, error) {
	if index == d.cached {
		return d.plain, nil
	}
	last := uint64(index) == d.count-1
	length := d.cipherSize
	if last {
		length = d.size - index*chunkPlain + int64(d.chunks.overhead())
	}
	if _, err := d.f.Seek(d.body+index*d.cipherSize, io.SeekStart); err != nil {
		return nil, err
	}
	sealed := make([]byte, length)
	if _, err := io.ReadFull(d.f, sealed); err != nil {
		return nil, ErrUnreadable
	}
	plain, err := d.chunks.open(d.plain[:0], uint64(index), sealed, chunkAAD(uint64(index), last))
	if err != nil {
		d.cached = -1
		return nil, ErrUnreadable
	}
	d.plain, d.cached = plain, index
	return plain, nil
}

func (d *decrypting) Read(p []byte) (int, error) {
	if d.pos >= d.size {
		return 0, io.EOF
	}
	index := d.pos / chunkPlain
	plain, err := d.chunk(index)
	if err != nil {
		return 0, err
	}
	n := copy(p, plain[d.pos-index*chunkPlain:])
	d.pos += int64(n)
	return n, nil
}

func (d *decrypting) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = d.pos + offset
	case io.SeekEnd:
		next = d.size + offset
	default:
		return 0, errors.New("storage: invalid whence")
	}
	if next < 0 {
		return 0, errors.New("storage: negative position")
	}
	d.pos = next
	return next, nil
}

func (d *decrypting) Close() error { return d.f.Close() }
