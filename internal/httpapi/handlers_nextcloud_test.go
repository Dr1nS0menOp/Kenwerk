// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kenwerk/kenwerk/internal/nextcloud"
)

func TestEveryLandingOfANextcloudReturnIsAFixedPath(t *testing.T) {
	want := map[nextcloud.LandingKind]string{
		nextcloud.LandingLinkFailed:  nextcloud.PathLinkFailed,
		nextcloud.LandingLinkConfirm: nextcloud.PathLinkConfirm,
		nextcloud.LandingCheckWorked: nextcloud.PathCheckWorked,
		nextcloud.LandingCheckFailed: nextcloud.PathCheckFailed,
		// A kind nobody defined ends at a failed link, never at an address of its own.
		nextcloud.LandingKind(-1): nextcloud.PathLinkFailed,
		nextcloud.LandingKind(99): nextcloud.PathLinkFailed,
	}
	for kind, path := range want {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, nextcloud.CallbackPath+"?return=https://evil.example/", nil)
		redirectToLanding(rec, r, kind)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusFound || got != path {
			t.Errorf("landing %d answered %d and went to %q, want %q", kind, rec.Code, got, path)
		}
	}
}
