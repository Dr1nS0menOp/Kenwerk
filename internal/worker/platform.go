// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"fmt"
	"slices"
)

// EnvPlatform names the platform outright; compose.yaml sets it (spec 118, D5).
const EnvPlatform = "KENWERK_WORKER_PLATFORM"

// DetectPlatform says which platform the worker runs on: the one named in
// KENWERK_WORKER_PLATFORM, or else what the environment shows. A name that is no platform is an
// error, because a wrong platform would show the operator the wrong commands.
func DetectPlatform(lookup func(string) (string, bool), exists func(path string) bool) (string, error) {
	if named, ok := lookup(EnvPlatform); ok && named != "" {
		if !slices.Contains([]string{PlatformCompose, PlatformKubernetes, PlatformSystemd}, named) {
			return "", fmt.Errorf("%s must be compose, kubernetes or systemd, not %q", EnvPlatform, named)
		}
		return named, nil
	}
	switch {
	case present(lookup, "KUBERNETES_SERVICE_HOST"):
		return PlatformKubernetes, nil
	case present(lookup, "INVOCATION_ID"):
		// systemd gives every unit it starts an invocation id.
		return PlatformSystemd, nil
	case exists("/.dockerenv"):
		return PlatformCompose, nil
	}
	return PlatformUnknown, nil
}

func present(lookup func(string) (string, bool), name string) bool {
	v, ok := lookup(name)
	return ok && v != ""
}

// Holdings are what a worker holds, from which its capabilities follow.
type Holdings struct {
	// Owner says the worker holds the owner of the tables.
	Owner bool
	// Key says the backup key can be read and the backup folder is in order: a folder, and not
	// the key's own.
	Key bool
	// MasterKeyElsewhere says the installation's master.key is not the data folder's own, as
	// when it comes from a Kubernetes Secret: a restore could not put it back.
	MasterKeyElsewhere bool
}

// CapabilitiesOf lists what a worker that holds h can do (spec 118, D6). Without the backup key
// it makes no backup, restores nothing and signs no checkpoint (CSL-433, CSL-904); with the
// master key outside the data folder it restores nothing (spec 120, D11).
func CapabilitiesOf(h Holdings) []string {
	out := []string{CapabilityEventsCheck}
	if h.Owner {
		out = append(out, CapabilityMigrate)
	}
	if h.Key && h.Owner {
		out = append(out, CapabilityBackup, CapabilityCheckpoint)
		if !h.MasterKeyElsewhere {
			out = append(out, CapabilityRestore)
		}
	}
	slices.Sort(out)
	return out
}
