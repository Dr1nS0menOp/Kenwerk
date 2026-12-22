// SPDX-License-Identifier: Apache-2.0

package app

import (
	"github.com/kenwerk/kenwerk/internal/nextcloud"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// nextcloudSecretSetting is the setting of the environment that holds the client secret of the
// Nextcloud connection (spec 127).
const nextcloudSecretSetting = "NEXTCLOUD_CLIENT_SECRET"

// useNextcloud builds the Nextcloud connection. Its calls go through a fence of their own that
// never reaches this machine, like the calls of rules, and that only the connection's client may
// widen to one host on the internal network (spec 127, D25).
func (a *App) useNextcloud() {
	var lock *settings.Lock
	if a.cfg.NextcloudClientSecret != "" {
		lock = environmentLock(nextcloudSecretSetting, a.startedWith)
	}
	a.nextcloud = nextcloud.NewService(a.pools, nextcloud.Options{Sealer: a.keyring,
		Outward: outward.NewService(a.pools, a.nextcloudOptions()), Identity: a.identity, PublicOrigin: a.cfg.PublicOrigin(),
		EnvironmentSecret: a.cfg.NextcloudClientSecret, SecretLock: lock, Log: a.log})
}

// nextcloudOptions is what the Nextcloud connection may reach: what the calls of rules may.
func (a *App) nextcloudOptions() outward.Options { return a.ruleCallOptions() }
