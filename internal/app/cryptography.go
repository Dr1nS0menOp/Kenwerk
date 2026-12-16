// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"time"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/signature"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// CryptographyPage is what the page Cryptography shows (spec 112, D20): what protects the
// installation as it is in force now. It holds no secret: key ids are hashes of public keys or
// of a key's own id.
type CryptographyPage struct {
	Signing   CryptoSigning   `json:"signing"`
	Files     CryptoFiles     `json:"files"`
	Secrets   CryptoSecrets   `json:"secrets"`
	Passwords CryptoPasswords `json:"passwords"`
	// Symmetric are the hashes and MACs that stay as they are (D22).
	Symmetric []CryptoUse `json:"symmetric"`
	// Outgoing is what each outgoing destination negotiated the last time (D19).
	Outgoing []tlsnote.Seen `json:"outgoing"`
	Incoming CryptoIncoming `json:"incoming"`
}

// The reasons the switch to SLH-DSA has not happened yet.
const (
	switchWaitsForOlderNodes    = "older_nodes"
	switchWaitsForBackupService = "backup_service"
	switchWaitsForCheckpoint    = "next_checkpoint"
)

// CryptoSigning is the signature of the audit log, its keys and bundles.
type CryptoSigning struct {
	Algorithm      signature.Algorithm `json:"algorithm"`
	Standard       string              `json:"standard"`
	Category       int                 `json:"category"`
	PublicKeyBytes int                 `json:"public_key_bytes"`
	SignatureBytes int                 `json:"signature_bytes"`
	Switched       bool                `json:"switched"`
	// FromSeq is the position in the audit log from which SLH-DSA signs, once switched.
	FromSeq *int64 `json:"from_seq"`
	// WaitingFor says what the switch waits for, while it has not happened.
	WaitingFor string             `json:"waiting_for,omitempty"`
	Keys       []audit.SigningKey `json:"keys"`
}

// CryptoFiles are the layers of stored files and how far the move of older files got.
type CryptoFiles struct {
	Layers        []string `json:"layers"`
	KeyCommitment string   `json:"key_commitment"`
	// WritingCascade says new files are written in both layers.
	WritingCascade bool            `json:"writing_cascade"`
	Move           CascadeProgress `json:"move"`
}

// CascadeProgress is where the move of older files into the cascade stands (D15).
type CascadeProgress struct {
	Seen  int64      `json:"seen"`
	Total int64      `json:"total"`
	Moved int64      `json:"moved"`
	AllAt *time.Time `json:"all_at"`
}

// CryptoSecrets is how secrets are sealed, by which key, and how far the move of older secrets
// into both layers got (D16).
type CryptoSecrets struct {
	// Layers are what a secret written now is sealed with: both layers from the switch on.
	Layers []string `json:"layers"`
	// WritingCascade says new secrets are written in both layers.
	WritingCascade bool                   `json:"writing_cascade"`
	Move           SecretsCascadeProgress `json:"move"`
	FileKeyWrap    string                 `json:"file_key_wrap"`
	KeyID          string                 `json:"key_id"`
	KeysLoaded     int                    `json:"keys_loaded"`
}

// SecretsCascadeProgress is what the move of older secrets into both layers did: how many it
// moved, and, after the last pass that looked at every secret, when that was and how many it
// left in one layer because they do not open.
type SecretsCascadeProgress struct {
	Moved     int64      `json:"moved"`
	Left      int64      `json:"left"`
	CheckedAt *time.Time `json:"checked_at"`
}

// The layers of a sealed value, before and from the switch.
var (
	oneLayer   = []string{"aes-256-gcm"}
	bothLayers = []string{"aes-256-gcm", "xchacha20-poly1305"}
)

// CryptoPasswords are the parameters of Argon2id for a password stored now.
type CryptoPasswords struct {
	Algorithm string `json:"algorithm"`
	MemoryKiB uint32 `json:"memory_kib"`
	Time      uint32 `json:"time"`
	Threads   uint8  `json:"threads"`
	SaltBytes uint32 `json:"salt_bytes"`
	KeyBytes  uint32 `json:"key_bytes"`
}

// CryptoUse is one use of a symmetric primitive.
type CryptoUse struct {
	Use       string `json:"use"`
	Algorithm string `json:"algorithm"`
	Bits      int    `json:"bits"`
}

// CryptoIncoming is what Kenwerk knows of incoming TLS: the proxy in front decides it.
type CryptoIncoming struct {
	TerminatedBy   string `json:"terminated_by"`
	PublicHTTPS    bool   `json:"public_https"`
	TrustedProxies int    `json:"trusted_proxies"`
}

// symmetricUses are fixed by the code, not by configuration (spec 112, D22).
var symmetricUses = []CryptoUse{
	{Use: "session_tokens", Algorithm: "sha-256", Bits: 256},
	{Use: "webhook_signatures", Algorithm: "hmac-sha-256", Bits: 256},
	{Use: "fingerprints", Algorithm: "hmac-sha-256", Bits: 256},
	{Use: "key_derivation", Algorithm: "hkdf-sha-256", Bits: 256},
	{Use: "audit_chain", Algorithm: "sha-256", Bits: 256},
}

// Cryptography reads the page Cryptography.
func (a *App) Cryptography(ctx context.Context) (any, error) {
	signing, err := a.cryptoSigning(ctx)
	if err != nil {
		return nil, err
	}
	move, err := a.readCascadeProgress(ctx)
	if err != nil {
		return nil, err
	}
	secretsMove, err := a.readSecretsCascadeProgress(ctx)
	if err != nil {
		return nil, err
	}
	outgoing, err := tlsnote.Read(ctx, a.pools)
	if err != nil {
		return nil, err
	}
	secretLayers := oneLayer
	if signing.Switched {
		secretLayers = bothLayers
	}
	p := identity.DefaultParams
	return CryptographyPage{
		Signing: signing,
		Files: CryptoFiles{Layers: bothLayers, KeyCommitment: "hkdf-sha-256",
			WritingCascade: signing.Switched, Move: move},
		Secrets: CryptoSecrets{Layers: secretLayers, WritingCascade: signing.Switched, Move: secretsMove,
			FileKeyWrap: "aes-256-gcm+xchacha20-poly1305", KeyID: a.keyring.KeyID(), KeysLoaded: len(a.keyring.KeyIDs())},
		Passwords: CryptoPasswords{Algorithm: "argon2id", MemoryKiB: p.Memory, Time: p.Time, Threads: p.Threads,
			SaltBytes: p.SaltLen, KeyBytes: p.KeyLen},
		Symmetric: symmetricUses,
		Outgoing:  outgoing,
		Incoming: CryptoIncoming{TerminatedBy: "proxy", PublicHTTPS: a.cfg.SecureCookies(),
			TrustedProxies: len(a.cfg.TrustedProxies)},
	}, nil
}

// cryptoSigning reads the algorithm in force, the keys, and what the switch waits for.
func (a *App) cryptoSigning(ctx context.Context) (CryptoSigning, error) {
	out := CryptoSigning{Algorithm: signature.SLHDSASHAKE256s, Standard: "FIPS 205", Category: 5,
		PublicKeyBytes: signature.PublicKeySize, SignatureBytes: signature.Size}
	roots, err := InstallationRoots(a.keyring)
	if err != nil {
		return out, err
	}
	overview, err := audit.ReadOverview(ctx, a.pools, roots)
	if err != nil {
		return out, err
	}
	out.Keys = overview.Keys
	switched, from, err := audit.Switched(ctx, a.pools)
	if err != nil {
		return out, err
	}
	if switched {
		out.Switched, out.FromSeq = true, &from
		return out, nil
	}
	out.WaitingFor, err = a.switchWaitsFor(ctx)
	return out, err
}

// switchWaitsFor names what holds the switch back, in the order switchSigning asks.
func (a *App) switchWaitsFor(ctx context.Context) (string, error) {
	if _, backupSigns, err := audit.KeyInForce(ctx, a.pools); err != nil || backupSigns {
		return switchWaitsForBackupService, err
	}
	older, err := ReleaseBeforePostQuantumRuns(ctx, a.pools)
	if err != nil || older {
		return switchWaitsForOlderNodes, err
	}
	return switchWaitsForCheckpoint, nil
}

// readCascadeProgress reads where the move of older files stands.
func (a *App) readCascadeProgress(ctx context.Context) (CascadeProgress, error) {
	var p CascadeProgress
	err := a.pools.QueryRow(ctx, "SELECT cascade_seen, cascade_total, cascade_moved, cascade_all_at FROM storage_state").
		Scan(&p.Seen, &p.Total, &p.Moved, &p.AllAt)
	if err != nil {
		return p, fmt.Errorf("app: read the cascade progress: %v", err)
	}
	return p, nil
}

// readSecretsCascadeProgress reads what the move of older secrets did.
func (a *App) readSecretsCascadeProgress(ctx context.Context) (SecretsCascadeProgress, error) {
	var p SecretsCascadeProgress
	err := a.pools.QueryRow(ctx, "SELECT secrets_moved, secrets_left, secrets_checked_at FROM storage_state").
		Scan(&p.Moved, &p.Left, &p.CheckedAt)
	if err != nil {
		return p, fmt.Errorf("app: read the progress of secrets: %v", err)
	}
	return p, nil
}
