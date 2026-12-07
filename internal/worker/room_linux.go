// SPDX-License-Identifier: Apache-2.0

//go:build linux

package worker

import "syscall"

// room is the free and the whole space of the file system of dir, as an unprivileged process
// may use it.
func room(dir string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	// Bsize is signed on some architectures, but a block size is never negative.
	size := uint64(st.Bsize) // #nosec G115 -- a block size is never negative.
	return st.Bavail * size, st.Blocks * size, nil
}
