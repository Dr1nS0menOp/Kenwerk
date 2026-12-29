// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"
)

func TestCapabilitiesSayWhatIsOnAndNothingMore(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := e.team("ENG")
	if resp, _ := e.do(http.DefaultClient, http.MethodGet, "/api/v1/system/capabilities", ""); resp.StatusCode != 401 {
		t.Fatalf("a stranger: %d", resp.StatusCode)
	}
	got := owner.ok("GET", "/api/v1/system/capabilities", nil)
	for _, part := range []string{"pdf_export", "office_preview", "office_documents", "drawing", "collaboration"} {
		if got[part] != false {
			t.Fatalf("%s is not set up, so it must say false: %v", part, got)
		}
	}
	// The four helpers, the four experimental parts of spec 069, publishing of spec 073, guided
	// templates of spec 074, the security overview of spec 088, the header and footer of spec
	// 089, the rule cards of spec 091, the virus scanner of spec 111, suggest mode of spec 105, the
	// Nextcloud connection and the AI of spec 127, the office editor of spec 126, and the whiteboards of
	// spec 128, each only a yes or no.
	if len(got) != 19 {
		t.Fatalf("only whether a part is on, never where it runs: %v", got)
	}
	for part, on := range got {
		if _, ok := on.(bool); !ok {
			t.Fatalf("%s says more than on or off: %v", part, on)
		}
	}
	e.app.Exchange().SetPDFHelper("http://helper.invalid")
	defer e.app.Exchange().SetPDFHelper("")
	got = owner.ok("GET", "/api/v1/system/capabilities", nil)
	if got["pdf_export"] != true || got["office_preview"] != false {
		t.Fatalf("with a PDF helper, office files still need their own (spec 115, D4): %v", got)
	}
	e.app.Exchange().SetOfficeHelper("http://office.invalid", "")
	defer e.app.Exchange().SetOfficeHelper("", "")
	if got = owner.ok("GET", "/api/v1/system/capabilities", nil); got["office_preview"] != true {
		t.Fatalf("with an office helper: %v", got)
	}
}
