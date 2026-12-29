// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/connections"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// The office editor of the connections (spec 126, wave OF3): how each node puts it in force, and how
// the worker finds out whether people can use it.

// officeEditorHelper is the name of the office editor among the helpers.
const officeEditorHelper = "office_editor"

const (
	// officeCheckEvery is how often the worker looks while the editor is not ready, and a node that
	// does not know its engine asks it.
	officeCheckEvery = 30 * time.Second
	// officeReadyFor is how long a check that went well holds before the next one.
	officeReadyFor = 55 * time.Second
	// officeCheckAge is how old a check, or a call of the engine, may be to count. The engine calls
	// at each check, and a node says so with its next heartbeat.
	officeCheckAge = 3 * time.Minute
	// officeCallTimeout bounds one request to an engine at a typed address.
	officeCallTimeout = 10 * time.Second
)

// officeListenerUnknowing is the state of a node whose listener is open while it has not read what
// the engine offers, so no document opens there.
const officeListenerUnknowing = "engine_unknown"

// The reasons the editor is not ready that no engine can give, beside those of officedocs.
const (
	officeNotChecked   officedocs.Reason = "not_checked"
	officeListenerShut officedocs.Reason = "listener_down"
	officeNodeUnaware  officedocs.Reason = "engine_unknown_on_a_node"
	officeNeverCalled  officedocs.Reason = "engine_does_not_call"
)

// officeEditorUse is the engine this node uses.
type officeEditorUse struct {
	mu    sync.Mutex
	from  connections.OfficeEditor
	typed bool
	// changed wakes the node to ask a new engine what it offers.
	changed chan struct{}
}

// useOfficeEditor puts the engine of the connections in force on this node. The same engine stays as
// it is, with what Kenwerk read from it, because any change of the connections comes through here.
func (a *App) useOfficeEditor(v connections.Values) {
	a.officeEditor.mu.Lock()
	defer a.officeEditor.mu.Unlock()
	if a.officeEditor.from == v.OfficeEditor && a.officeEditor.typed == v.OfficeEditorTyped {
		return
	}
	a.officeEditor.from, a.officeEditor.typed = v.OfficeEditor, v.OfficeEditorTyped
	if v.OfficeEditor.Engine == "" {
		a.office.UseEngine(nil)
		return
	}
	address, err := url.Parse(v.OfficeEditor.URL)
	if err != nil { // checked when it was saved, so this is a row somebody changed by hand
		a.log.Error("the address of the office editor cannot be read; the editor stays off", "error", err)
		a.office.UseEngine(nil)
		return
	}
	engine := officedocs.NewWOPI(address, a.cfg.EngineCallsAt())
	if v.OfficeEditorTyped {
		engine.Through(a.outwardOptions().Client(officeCallTimeout))
	}
	a.office.UseEngine(engine)
	select {
	case a.officeEditor.changed <- struct{}{}:
	default: // the node will look already
	}
}

// followOfficeEngine keeps what this node knows of its engine up to date until ctx ends, so that a
// person who opens a document never waits for it.
func (a *App) followOfficeEngine(ctx context.Context) {
	lastSaid := ""
	for {
		said := ""
		if err := a.office.ReadEngine(ctx); err != nil && ctx.Err() == nil {
			said = err.Error()
		}
		if said != "" && said != lastSaid {
			a.log.Warn("the office editor does not say what it offers", "error", said)
		}
		lastSaid = said
		wait := officeCheckEvery
		if a.office.KnowsEngine() {
			wait = 2 * officeCheckEvery
		}
		select {
		case <-ctx.Done():
			return
		case <-a.officeEditor.changed:
		case <-time.After(wait):
		}
	}
}

// officeListenerState is what this node says about the engine with its heartbeat.
func (a *App) officeListenerState() string {
	state := a.EngineListenerState()
	if state == engineListenerUp && a.office.HasEngine() && !a.office.KnowsEngine() {
		return officeListenerUnknowing
	}
	return state
}

// sinceOfficeCall is how many seconds ago the engine in force last proved a call to this node; nil
// is never. An age and no moment, because the clocks of a node and of the database may differ.
func (a *App) sinceOfficeCall() *float64 {
	at, called := a.office.LastProvedCall()
	if !called {
		return nil
	}
	age := max(time.Since(at).Seconds(), 0)
	return &age
}

// checkOfficeEditor is the worker's task that finds out whether people can use the office editor. It
// runs often while the editor is not ready, and every minute once it is. Its row goes when the
// editor is off.
func (a *App) checkOfficeEditor(ctx context.Context) error {
	editor := a.connections.InForce().OfficeEditor
	if editor.Engine == "" {
		_, err := a.pools.Exec(ctx, "DELETE FROM helper_health WHERE name = $1", officeEditorHelper)
		return err
	}
	var fresh bool
	if err := a.pools.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM helper_health
		WHERE name = $1 AND ok AND address = $2 AND checked_at > now() - make_interval(secs => $3))`,
		officeEditorHelper, editor.URL, officeReadyFor.Seconds()).Scan(&fresh); err != nil || fresh {
		return err
	}
	reason, cause := a.office.CheckEngine(ctx)
	if cause != nil {
		a.log.Warn("the office editor is not ready", "reason", reason, "error", cause)
	}
	if reason == "" {
		var err error
		if reason, err = a.officeNodesReason(ctx); err != nil {
			return err
		}
	}
	_, err := a.pools.Exec(ctx, `INSERT INTO helper_health (name, ok, detail, address, checked_at, last_ok_at)
		VALUES ($1, $2, $3, $4, now(), CASE WHEN $2 THEN now() END)
		ON CONFLICT (name) DO UPDATE SET ok = EXCLUDED.ok, detail = EXCLUDED.detail, address = EXCLUDED.address,
			checked_at = EXCLUDED.checked_at, last_ok_at = COALESCE(EXCLUDED.last_ok_at,
				CASE WHEN helper_health.address = EXCLUDED.address THEN helper_health.last_ok_at END)`,
		officeEditorHelper, reason == "", string(reason), editor.URL)
	return err
}

// officeNodesReason says what is wrong on the nodes, empty for nothing: the engine must reach every
// node that serves people, because it calls the one its address leads to.
func (a *App) officeNodesReason(ctx context.Context) (officedocs.Reason, error) {
	var shut, unaware, called bool
	err := a.pools.QueryRow(ctx, `SELECT
			COALESCE(bool_or(role <> 'worker' AND office_listener NOT IN ($1, $2)), true),
			COALESCE(bool_or(role <> 'worker' AND office_listener = $2), false),
			COALESCE(bool_or(office_called_at > now() - make_interval(secs => $3)), false)
		FROM nodes WHERE last_seen_at > now() - make_interval(secs => $4)`,
		engineListenerUp, officeListenerUnknowing, officeCheckAge.Seconds(), nodeLiveWindow.Seconds()).Scan(&shut, &unaware, &called)
	switch {
	case err != nil:
		return "", err
	case shut:
		return officeListenerShut, nil
	case unaware:
		return officeNodeUnaware, nil
	case !called:
		return officeNeverCalled, nil
	}
	return "", nil
}

// The states of the office editor.
const (
	OfficeEditorNotSet       = "not_set"
	OfficeEditorWaiting      = "waiting"
	OfficeEditorReady        = "ready"
	OfficeEditorNotAnswering = "not_answering"
)

// OfficeEditorState is the office editor as the administration shows it.
type OfficeEditorState struct {
	State string `json:"state"`
	// Reason says in a word why it is not ready; empty when it is, or when none is set.
	Reason    string     `json:"reason"`
	CheckedAt *time.Time `json:"checked_at"`
	// OpenDocuments is how many documents people have open now.
	OpenDocuments int `json:"open_documents"`
}

// OfficeEditorState says whether people can use the office editor, from the last check of the worker.
func (a *App) OfficeEditorState(ctx context.Context) (OfficeEditorState, error) {
	helpers, err := a.HelperStates(ctx)
	if err != nil {
		return OfficeEditorState{}, err
	}
	state := a.officeEditorIn(helpers)
	state.OpenDocuments, err = a.office.CountOpen(ctx)
	return state, err
}

// officeEditorIn finds the state of the office editor among what the last checks found. A check of
// another engine, or one that is too old, says nothing about this one.
func (a *App) officeEditorIn(helpers []HelperState) OfficeEditorState {
	editor := a.connections.InForce().OfficeEditor
	if editor.Engine == "" {
		return OfficeEditorState{State: OfficeEditorNotSet}
	}
	i := slices.IndexFunc(helpers, func(h HelperState) bool { return h.Name == officeEditorHelper && h.address == editor.URL })
	if i < 0 {
		return OfficeEditorState{State: OfficeEditorWaiting, Reason: string(officeNotChecked)}
	}
	h := helpers[i]
	state := OfficeEditorState{State: OfficeEditorReady, Reason: h.Detail, CheckedAt: &h.CheckedAt}
	switch {
	case h.lastOK == nil:
		state.State = OfficeEditorWaiting
	case !h.OK:
		state.State = OfficeEditorNotAnswering
	case h.stale:
		state.State, state.Reason = OfficeEditorNotAnswering, string(officeNotChecked)
	}
	return state
}

// waitsForOfficeEditor says that a helper is an office editor that was never ready yet. It is being
// set up, so it is no helper that is down.
func waitsForOfficeEditor(h HelperState) bool {
	return h.Name == officeEditorHelper && !h.OK && h.lastOK == nil
}

// scanHelper reads one row of HelperStates.
func scanHelper(r pgx.CollectableRow) (HelperState, error) {
	var h HelperState
	err := r.Scan(&h.Name, &h.OK, &h.Detail, &h.CheckedAt, &h.address, &h.lastOK, &h.stale)
	return h, err
}
