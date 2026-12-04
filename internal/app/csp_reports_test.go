// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// A browser sends a report of the policy without a session, and need not say that it comes
// from this site; the route takes it all the same (SEC-255).
func TestABrowserReportOfThePolicyIsTakenWithoutASession(t *testing.T) {
	e := newEnv(t)
	report := `[{"type":"csp-violation","body":{"documentURL":"http://localhost/","effectiveDirective":"img-src","blockedURL":"data"}}]`
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/api/v1/csp-reports", strings.NewReader(report))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/reports+json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("the report was refused: %d", resp.StatusCode)
	}
}
