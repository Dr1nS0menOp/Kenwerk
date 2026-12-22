// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A token that asks the connection route to put the host of a site on the list of hosts is refused
// before the module is asked anything: the list is set in a browser only. The module is absent from
// the server, so a call that got past the refusal would panic and fail the test.
func TestATokenIsRefusedWhenItAsksTheConnectionRouteToPutAHostOnTheList(t *testing.T) {
	s := &Server{}
	body := `{"address":"https://example.atlassian.net","email":"a@example.com","token":"made-up","allow_hosts":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/confluence-connections", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), ctxPrincipal, &identity.Principal{ViaToken: true}))
	rec := httptest.NewRecorder()
	s.handleSiteConnect(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "session_only") {
		t.Fatalf("a token that asked for a host on the list: %d %s", rec.Code, rec.Body.String())
	}
}
