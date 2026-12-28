// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"log/slog"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/config"
)

// newAssistants builds the authorization server for the apps of assistants (spec 096, MC4b). Its
// key comes from the key file, so every node signs and checks the same codes and tokens.
func (a *App) newAssistants(cfg config.Config, log *slog.Logger) (*assistants.Service, error) {
	options, err := a.assistantOptions(cfg, log)
	if err != nil {
		return nil, err
	}
	s, err := assistants.NewService(options)
	if err != nil {
		return nil, fmt.Errorf("app: the authorization server for assistants: %w", err)
	}
	return s, nil
}

func (a *App) assistantOptions(cfg config.Config, log *slog.Logger) (assistants.Options, error) {
	key, err := a.keyring.AssistantTokenKey()
	if err != nil {
		return assistants.Options{}, fmt.Errorf("app: the key of assistants: %w", err)
	}
	return assistants.Options{Pool: a.pools, Origin: cfg.PublicOrigin(), TokenKey: key,
		Settings: a.settings, Outward: a.outwardOptions(), Log: log}, nil
}
