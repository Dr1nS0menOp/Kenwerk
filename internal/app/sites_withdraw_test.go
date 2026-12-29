// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileAt reads a file below a folder. An empty answer means it is not there.
func fileAt(path ...string) string {
	data, err := os.ReadFile(filepath.Join(path...)) //nolint:gosec // G304: a file in the folder of the test
	if err != nil {
		return ""
	}
	return string(data)
}

func (s *siteEnv) withdraw(site string) {
	s.t.Helper()
	s.owner.want(http.StatusNoContent, "POST", "/api/v1/sites/"+site+"/withdraw", map[string]any{})
}

// twoSites publishes the same two pages on two sites, and gives the folder of each by its id.
func (s *siteEnv) twoSites() map[string]string {
	s.t.Helper()
	const secondName = "Second docs"
	other := s.owner.page(s.space, nil, "Other", "other words")
	second := s.owner.ok("POST", "/api/v1/spaces/"+s.space+"/sites", map[string]any{"name": secondName})["id"].(string)
	folders := map[string]string{}
	for id, name := range map[string]string{s.site: siteName, second: secondName} {
		s.owner.want(http.StatusNoContent, "PUT", "/api/v1/sites/"+id+"/pages", map[string]any{"page_ids": []string{s.home, other}})
		s.owner.want(http.StatusAccepted, "POST", "/api/v1/sites/"+id+"/publish", map[string]any{"confirm": name})
		folders[id] = filepath.Join(s.dir, s.scalar(`SELECT target FROM public_sites WHERE id = $1`, id))
	}
	if err := s.runBuilds(); err != nil {
		s.t.Fatal(err)
	}
	return folders
}

// Two sites have to be built. While the first is being built, a person withdraws the other.
func TestAWithdrawalHoldsWhileTheSiteWaitsForItsBuild(t *testing.T) {
	builds := map[string]func(s *siteEnv) func(context.Context) error{
		"when its time has come": func(s *siteEnv) func(context.Context) error {
			s.sql(`UPDATE public_sites SET build_requested = now()`)
			return s.app.Sites().RunDue
		},
		"without a page that closed": func(s *siteEnv) func(context.Context) error {
			s.owner.restrict(s.home, "view", s.owner.id)
			s.sql(`DELETE FROM outbox_events`)
			return s.app.Sites().Enforce
		},
	}
	for name, prepare := range builds {
		t.Run(name, func(t *testing.T) {
			s := siteSetup(t)
			folders := s.twoSites()
			s.deliver()
			work := prepare(s)
			var waiting string
			s.holding("file_quarantine", func() error { return work(context.Background()) }, func() {
				waiting = s.scalar(`SELECT id::text FROM public_sites WHERE id NOT IN (SELECT site_id FROM public_site_builds WHERE state = 'building')`)
				s.withdraw(waiting)
			})
			if fileAt(folders[waiting], "live", "other.html") != "" || !strings.Contains(fileAt(folders[waiting], "live", "index.html"), "withdrawn") {
				t.Error("the site that a person withdrew is back")
			}
		})
	}
}

func TestAWithdrawalHoldsOverABuildThatWasAskedForBefore(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.asksForABuild()
	s.withdraw(s.site)
	if err := s.runBuilds(); err != nil {
		t.Fatal(err)
	}
	if s.live("welcome.html") != "" {
		t.Fatal("the site that a person withdrew is back")
	}
	s.publish()
	if !strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("a person cannot publish a withdrawn site again")
	}
}

func TestABuildThatAPersonAskedForGoesOnWhenTheRuleTookTheSiteDownMeanwhile(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(s.home, other)
	s.publish()
	s.asksForABuild()
	s.outOfTime()
	if err := s.runBuilds(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.live("other.html"), "other words") || s.live("welcome.html") != "" {
		t.Error("the site is not back without the closed page")
	}
}
