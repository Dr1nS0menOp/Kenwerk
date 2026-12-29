// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestEveryWayToTheHostOfTheEditorReachesTheRelay(t *testing.T) {
	const editor = "https://office.example.com"
	for host, want := range map[string]bool{
		"office.example.com": true, "OFFICE.example.com": true, "office.example.com.": true,
		"office.example.com:443": true, "office.example.com:8080": true, "office.example.com.:8080": true,
		"wiki.example.com": false, "example.com": false, "office.example.com.elsewhere.example": false, "": false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		if got := reaches(r, editor); got != want {
			t.Errorf("%q reaches the relay: %v, want %v", host, got, want)
		}
		if reaches(r, "") {
			t.Errorf("%q reaches the relay of an editor that is not set", host)
		}
	}
}

func TestTheOriginOfKenwerkIsReadAsABrowserSendsIt(t *testing.T) {
	for address, want := range map[string]string{
		"https://Wiki.Example.com:443/": "https://wiki.example.com",
		"http://wiki.example.com:80":    "http://wiki.example.com",
		"http://localhost:8080":         "http://localhost:8080",
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := originAsSent(u); got != want {
			t.Errorf("%s is sent as %s, want %s", address, got, want)
		}
	}
}
