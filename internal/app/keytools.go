// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// KeyTools is what the key commands need, without starting a server: the database, the
// stored files and the keys of this installation (spec 034).
type KeyTools struct {
	Pool    *pgxpool.Pool
	Store   *storage.Encrypted
	Keyring *keys.Keyring
}

// OpenKeyTools loads the keys as they are on disk now, including a key on its way in or out.
// It never creates a key: a missing key file is an error.
func OpenKeyTools(ctx context.Context, cfg config.Config) (*KeyTools, error) {
	keyring, err := keys.LoadOrCreate(cfg.KeyFile(), false)
	if err != nil {
		return nil, err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	disk, err := storage.NewDisk(filepath.Join(cfg.DataDir, "objects"))
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &KeyTools{Pool: pool, Store: storage.NewEncrypted(disk, keyring, encryptionState(pool)), Keyring: keyring}, nil
}

// Close lets go of the database.
func (t *KeyTools) Close() { t.Pool.Close() }
