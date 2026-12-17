// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/worker"
)

// The Configuration page shows one tab per process (spec 118, D33; CSL-602, CSL-603, CSL-605):
// the nodes and the workers say which settings they started with, and the page marks a setting that
// must agree between the nodes and does not.

// The two kinds of process the page shows: a node of the server and a worker.
const (
	processNode   = "node"
	processWorker = "worker"
)

// ProcessSetting is one setting of a process, with where its value came from.
type ProcessSetting struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source string `json:"source"`
	// Differs marks a setting that must agree between the live nodes and does not.
	Differs bool `json:"differs"`
}

// ProcessConfig is the configuration of one live process.
type ProcessConfig struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Role    string `json:"role"`
	Version string `json:"version"`
	// This marks the node that answers the request.
	This   bool      `json:"this"`
	SeenAt time.Time `json:"seen_at"`
	// Reported says the process told its settings; one of an earlier release did not.
	Reported bool             `json:"reported"`
	Settings []ProcessSetting `json:"settings"`
}

// ProcessesArea is the configuration of every live process, and what the page needs to say about it.
type ProcessesArea struct {
	List []ProcessConfig `json:"list"`
	// MustAgree are the settings the live nodes must hold alike.
	MustAgree []string `json:"must_agree"`
	// Platform is the platform of the newest live worker, so the page names the file the platform
	// reads its settings from (CSL-606).
	Platform string `json:"platform"`
}

// nodeSettingsJSON is the list this process started with, as the node registry holds it.
func (a *App) nodeSettingsJSON() ([]byte, error) {
	list := make([]worker.Setting, 0, len(a.startedWith))
	for _, s := range a.startedWith {
		list = append(list, worker.Setting{Name: s.Name, Value: s.Value, Source: s.Source})
	}
	return json.Marshal(list)
}

// Processes reads the live nodes and the workers with their settings: one read of nodes and one of
// ops.workers, which is all the page costs (CSL-705).
func (a *App) Processes(ctx context.Context) (any, error) {
	return readProcesses(ctx, a.pools, a.nodeID.String())
}

// readProcesses is Processes for the node named this.
func readProcesses(ctx context.Context, q db.Querier, this string) (ProcessesArea, error) {
	out := ProcessesArea{List: []ProcessConfig{}, MustAgree: config.MustAgree, Platform: worker.PlatformUnknown}
	nodes, err := readNodeSettings(ctx, q, this)
	if err != nil {
		return out, err
	}
	var lists [][]config.Setting
	for _, n := range nodes {
		lists = append(lists, asConfig(n.Settings))
	}
	differ := config.Disagreeing(lists...)
	for i := range nodes {
		markDiffering(nodes[i].Settings, differ)
	}
	out.List = append(out.List, nodes...)
	workers, err := worker.List(ctx, q)
	if err != nil && !worker.IsMissingTable(err) {
		return out, err
	}
	for _, w := range workers {
		if !w.Live {
			continue
		}
		out.Platform = w.Platform
		out.List = append(out.List, ProcessConfig{ID: w.ID, Kind: processWorker, Role: processWorker, Version: w.Version,
			SeenAt: w.SeenAt, Reported: w.Settings != nil, Settings: asProcess(w.Settings)})
	}
	return out, nil
}

// readNodeSettings reads the live nodes, the one that answers first and the others oldest first.
func readNodeSettings(ctx context.Context, q db.Querier, this string) ([]ProcessConfig, error) {
	rows, err := q.Query(ctx, `SELECT id::text, role, version, last_seen_at, settings FROM nodes
		WHERE last_seen_at > now() - make_interval(secs => $1) ORDER BY (id::text = $2) DESC, started_at, id`,
		nodeLiveWindow.Seconds(), this)
	if err != nil {
		return nil, fmt.Errorf("app: read the nodes: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProcessConfig, error) {
		p := ProcessConfig{Kind: processNode}
		var settings []byte
		if err := r.Scan(&p.ID, &p.Role, &p.Version, &p.SeenAt, &settings); err != nil {
			return p, err
		}
		p.This = p.ID == this
		p.Reported = settings != nil
		p.Settings = []ProcessSetting{}
		if settings != nil {
			var list []worker.Setting
			if err := json.Unmarshal(settings, &list); err != nil {
				return p, fmt.Errorf("app: read the settings of node %s: %v", p.ID, err)
			}
			p.Settings = asProcess(list)
		}
		return p, nil
	})
}

// asProcess turns a reported list into the page's rows.
func asProcess(list []worker.Setting) []ProcessSetting {
	out := make([]ProcessSetting, 0, len(list))
	for _, s := range list {
		out = append(out, ProcessSetting{Name: s.Name, Value: s.Value, Source: s.Source})
	}
	return out
}

// asConfig turns the rows of a node back into settings to compare.
func asConfig(list []ProcessSetting) []config.Setting {
	out := make([]config.Setting, 0, len(list))
	for _, s := range list {
		out = append(out, config.Setting{Name: s.Name, Value: s.Value, Source: s.Source})
	}
	return out
}

// markDiffering sets Differs on the settings of list that are named in names.
func markDiffering(list []ProcessSetting, names []string) {
	for i := range list {
		list[i].Differs = slices.Contains(names, list[i].Name)
	}
}
