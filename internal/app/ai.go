// SPDX-License-Identifier: Apache-2.0

package app

import (
	"github.com/kenwerk/kenwerk/internal/ai"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// aiKeySetting is the setting of the environment that holds the key of the AI connection (spec 127).
const aiKeySetting = "AI_KEY"

// useAI builds the AI connection. Its calls go through a fence of their own that never reaches this
// machine, as those of the Nextcloud connection do, and that only the connection's client may widen
// to one host on the internal network (spec 127, D85).
func (a *App) useAI() {
	var lock *settings.Lock
	if a.cfg.AIKey != "" {
		lock = environmentLock(aiKeySetting, a.startedWith)
	}
	a.ai = ai.NewService(a.pools, ai.Options{Sealer: a.keyring, Outward: outward.NewService(a.pools, a.ruleCallOptions()),
		Identity: a.identity, Pages: a.pages, EnvironmentKey: a.cfg.AIKey, EnvironmentAddress: a.cfg.AIAddress,
		KeyLock: lock, MarkdownPlaces: a.markdownPlaces, Log: a.log})
}
