// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package worker

// handOver changes nothing where the worker does not run: it runs on Linux only.
func handOver(_, _ string) error { return nil }
