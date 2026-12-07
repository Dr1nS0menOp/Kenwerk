// SPDX-License-Identifier: Apache-2.0

package worker

// LocalTarget is the backup folder as a target (spec 118, D7), with its room; none when the
// folder cannot be read, because a target the worker cannot measure is no target to offer.
func LocalTarget(folder string) []Target {
	free, total, err := room(folder)
	if err != nil {
		return []Target{}
	}
	return []Target{{Name: "local", Kind: "folder", FreeBytes: free, TotalBytes: total}}
}
