// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package worker

// room is unknown where the worker does not run: it runs on Linux only.
func room(string) (free, total uint64, err error) { return 0, 0, nil }
