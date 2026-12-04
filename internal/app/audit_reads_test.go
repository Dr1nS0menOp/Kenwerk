// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
)

// onlyEvent returns the one audit event of action, and fails when there is not exactly one.
func onlyEvent(e *env, action string) audit.Stored {
	e.t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: action, Limit: 10})
	if err != nil {
		e.t.Fatal(err)
	}
	if len(events) != 1 {
		e.t.Fatalf("%s: want one event, got %d", action, len(events))
	}
	return events[0]
}

// Reading or exporting the audit log records every filter it was read with, so an auditor
// can tell later what was looked at.
func TestReadingTheAuditLogRecordsEveryFilter(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	space, _ := root.space("ENG")
	filters := url.Values{"actor_id": {root.id}, "action": {"space.created"}, "object_type": {"space"},
		"object_id": {space}, "space_id": {space}, "result": {"success"},
		"since": {"2026-01-01T00:00:00Z"}, "until": {"2099-01-01T00:00:00Z"}}
	want := map[string]any{"filter_actor_id": root.id, "filter_action": "space.created", "filter_object_type": "space",
		"filter_object_id": space, "filter_space_id": space, "filter_result": "success",
		"filter_since": "2026-01-01T00:00:00Z", "filter_until": "2099-01-01T00:00:00Z"}

	root.want(200, "GET", "/api/v1/admin/audit-events?"+filters.Encode(), nil)
	root.want(200, "GET", "/api/v1/admin/audit-events/export?"+filters.Encode(), nil)
	for _, action := range []string{"audit.viewed", "audit.exported"} {
		got := onlyEvent(e, action).Details
		for key, value := range want {
			if got[key] != value {
				t.Errorf("%s: %s is %v, want %v", action, key, got[key], value)
			}
		}
	}
}

// A space administrator who reads the audit of a space leaves an event in that space.
func TestReadingTheAuditOfASpaceLeavesAnEvent(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	viewer.want(403, "GET", "/api/v1/spaces/"+space+"/audit", nil)
	if e.auditActions("space.audit_viewed") != 0 {
		t.Fatal("a refused read was recorded as a read")
	}
	owner.want(200, "GET", "/api/v1/spaces/"+space+"/audit", nil)
	got := onlyEvent(e, "space.audit_viewed")
	if got.ActorID != owner.id || got.SpaceID != space || got.ObjectType != "space" || got.ObjectID != space {
		t.Fatalf("the read of a space's audit: %+v", got)
	}
}
