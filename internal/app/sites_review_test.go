// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// A review that nobody ends in time may lead to an obsolete state. No person withdraws the page then.
func TestAPageThatAReviewWithdrawsByTimeLeavesTheSiteAndItsLink(t *testing.T) {
	dir := t.TempDir()
	e := newEnvWith(t, func(c *config.Config) { c.PublishDir = dir })
	root := e.user("admin@example.com", identity.AllGlobalPermissions...)
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/export-policy", map[string]any{"rules": []any{}, "limits": map[string]any{
		"max_export_mib": 100, "max_import_mib": 100, "public_sites_enabled": true, "public_links_enabled": true}})
	w := newReviewWorld(e, "LATE")
	flow := w.workflowOf("Late is withdrawn", dueDef(review("all", 0, entry("user", w.r1.id)), 2, 0, "withdrawn"))
	page := w.reviewedPage(flow, "Procedure")
	if code, out := w.answer(w.r1, page, "approve"); code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, out)
	}
	s := &siteEnv{env: e, dir: dir, owner: w.admin, admin: root, space: w.space, home: page}
	s.site = w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/sites", map[string]any{"name": siteName})["id"].(string)
	s.choose(page)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+page+"/public-link", map[string]any{})
	s.deliver()
	if !strings.Contains(s.live("procedure.html"), "text of Procedure") {
		t.Fatal("the page is not on the site")
	}

	w.publishAs(w.author, page, "Procedure", "newer text", false)
	w.step(page, "submit")
	s.deliver()
	passDue(e, page)
	e.dueJob()
	if state := w.state(page); state != "withdrawn" {
		t.Fatalf("the state is %s", state)
	}
	s.deliver()
	if strings.Contains(s.live("procedure.html"), "text of Procedure") {
		t.Error("the page is still on the site")
	}
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("its public link is open: %d on record, %d folders", live, folders)
	}
}
