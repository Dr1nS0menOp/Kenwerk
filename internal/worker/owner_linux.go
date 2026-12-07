// SPDX-License-Identifier: Apache-2.0

//go:build linux

package worker

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// handOver gives dir and everything in it to the owner of target, the backup folder, so the
// operator who owns that folder restores from it with scripts/restore.sh.
func handOver(dir, target string) error {
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("the owner of the backup folder cannot be read")
	}
	uid, gid := int(st.Uid), int(st.Gid)
	if uid == os.Geteuid() && gid == os.Getegid() {
		return nil // already ours, as on a package's own folder
	}
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, uid, gid)
	})
}
