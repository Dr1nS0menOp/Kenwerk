// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func loadOfficeEditor(public, address, host string) (Config, error) {
	return Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": public,
		"KENWERK_OFFICE_EDITOR_URL": address, "KENWERK_OFFICE_EDITOR_HOST": host}))
}

func TestAnOfficeEditorThatCannotWorkRefusesTheStart(t *testing.T) {
	const public, engine = "https://wiki.example.com", "http://office-editor:9980"
	for name, c := range map[string]struct{ address, host, blamed string }{
		"no host name":                 {engine, "", "OFFICE_EDITOR_HOST"},
		"no address":                   {"", "office.example.com", "OFFICE_EDITOR_HOST"},
		"an address without a scheme":  {"office-editor:9980", "office.example.com", "OFFICE_EDITOR_URL"},
		"an address with a path":       {engine + "/office", "office.example.com", "OFFICE_EDITOR_URL"},
		"a whole address as host name": {engine, "https://office.example.com", "OFFICE_EDITOR_HOST"},
		"Kenwerk's own host":           {engine, "Wiki.example.com", "OFFICE_EDITOR_HOST"},
		"Kenwerk's host, another port": {engine, "wiki.example.com:8443", "OFFICE_EDITOR_HOST"},
		"what is no host name":         {engine, "office!.example.com", "OFFICE_EDITOR_HOST"},
	} {
		if _, err := loadOfficeEditor(public, c.address, c.host); err == nil || !strings.Contains(err.Error(), c.blamed) {
			t.Errorf("%s: want an error that names %s, got %v", name, c.blamed, err)
		}
	}
}

func TestTheEngineCallsTheListenerOrTheAddressThatWasSet(t *testing.T) {
	load := func(address string) (Config, error) {
		return Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": "https://wiki.example.com",
			"KENWERK_WOPI_URL": address}))
	}
	for address, want := range map[string]string{"": "http://127.0.0.1:8081", "http://kenwerk:8081/": "http://kenwerk:8081"} {
		if c, err := load(address); err != nil || c.EngineCallsAt().String() != want {
			t.Errorf("%q: want %s, got %s %v", address, want, c.EngineCallsAt(), err)
		}
	}
	for _, bad := range []string{"kenwerk:8081", "http://kenwerk:8081/wopi", "http://me:pw@kenwerk:8081"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "WOPI_URL") {
			t.Errorf("%s: want a WOPI_URL error, got %v", bad, err)
		}
	}
}

func TestTheOfficeEditorOfTheEnvironment(t *testing.T) {
	c, err := loadOfficeEditor("https://wiki.example.com", "", "")
	if err != nil || c.OfficeEditorURL != "" || c.OfficeEditorOrigin() != "" {
		t.Fatalf("without the settings there is none: %q %q %v", c.OfficeEditorURL, c.OfficeEditorOrigin(), err)
	}
	c, err = loadOfficeEditor("https://wiki.example.com", "http://office-editor:9980/", "Office.example.com:443")
	if err != nil || c.OfficeEditorURL != "http://office-editor:9980" || c.OfficeEditorOrigin() != "https://office.example.com" {
		t.Fatalf("%q %q %v", c.OfficeEditorURL, c.OfficeEditorOrigin(), err)
	}
	c, err = loadOfficeEditor("http://localhost:8080", "http://office-editor:9980", "office.localhost:8080")
	if err != nil || c.OfficeEditorOrigin() != "http://office.localhost:8080" {
		t.Fatalf("the editor follows the scheme of Kenwerk: %q %v", c.OfficeEditorOrigin(), err)
	}
}
