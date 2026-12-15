// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/search"
)

// The search remembers which spaces a person may view (spec 122, PF2f). These tests hold that memory
// to what it may never do: show anything a person may no longer see, or anything a limited key may
// not reach. Each asks twice before it changes anything, so the memory is filled.

type memoWorld struct {
	e             *env
	owner, reader *user
	space, other  string
	page, offPage string
}

func newMemoWorld(t *testing.T, word string) memoWorld {
	t.Helper()
	e := newEnv(t)
	w := memoWorld{e: e}
	w.owner = e.user("memo-owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	w.reader = e.user("memo-reader@example.com", identity.PermUseProduct)
	var home, otherHome string
	w.space, home = w.owner.space("MEMA")
	w.other, otherHome = w.owner.space("MEMB")
	w.owner.grant(w.space, "user", w.reader.id, permissions.TemplateViewer)
	w.owner.grant(w.other, "user", w.reader.id, permissions.TemplateViewer)
	w.page = w.owner.page(w.space, home, word+" in the first space", "text")
	w.offPage = w.owner.page(w.other, otherHome, word+" in the second space", "text")
	return w
}

func titlesOfSearch(t *testing.T, u *user, word string) []string {
	t.Helper()
	got := titlesIn(u.ok("GET", "/api/v1/search?q="+url.QueryEscape(word), nil), "results")
	slices.Sort(got)
	return got
}

func titlesOfQuickSearch(t *testing.T, u *user, word string) []string {
	t.Helper()
	got := titlesIn(u.ok("GET", "/api/v1/search/quick?q="+url.QueryEscape(word), nil), "pages")
	slices.Sort(got)
	return got
}

func TestASearchStopsAtOnceWhenAGrantIsTakenAwayAfterTheSpacesWereRemembered(t *testing.T) {
	w := newMemoWorld(t, "memorevoked")
	for range 2 {
		if got := titlesOfSearch(t, w.reader, "memorevoked"); len(got) != 2 {
			t.Fatalf("before: %v", got)
		}
	}
	w.e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", w.other, w.reader.id)
	if got := titlesOfSearch(t, w.reader, "memorevoked"); len(got) != 1 || got[0] != "memorevoked in the first space" {
		t.Fatalf("after the grant of one space was taken away: %v", got)
	}
	if got := titlesOfQuickSearch(t, w.reader, "memorevoked"); len(got) != 1 {
		t.Fatalf("quick search after the grant of one space was taken away: %v", got)
	}
	w.e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", w.space, w.reader.id)
	if got := titlesOfSearch(t, w.reader, "memorevoked"); len(got) != 0 {
		t.Fatalf("after both grants were taken away: %v", got)
	}
}

func TestASearchFollowsAGrantGivenAfterTheSpacesWereRemembered(t *testing.T) {
	w := newMemoWorld(t, "memogiven")
	w.e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", w.other, w.reader.id)
	for range 2 {
		if got := titlesOfSearch(t, w.reader, "memogiven"); len(got) != 1 {
			t.Fatalf("before: %v", got)
		}
	}
	w.e.sql(`INSERT INTO space_grants (space_id, subject_type, subject_id, permission)
		SELECT $1, subject_type, subject_id, permission FROM space_grants WHERE space_id = $2 AND subject_id = $3`, w.other, w.space, w.reader.id)
	if got := titlesOfSearch(t, w.reader, "memogiven"); len(got) != 2 {
		t.Fatalf("after the grant: %v", got)
	}
}

// A restriction moves no generation, so the pages it hides are never part of what is remembered.
func TestASearchHidesAPageAtOnceWhenItIsRestrictedAndShowsItWhenItIsLifted(t *testing.T) {
	w := newMemoWorld(t, "memorestricted")
	for range 2 {
		if got := titlesOfSearch(t, w.reader, "memorestricted"); len(got) != 2 {
			t.Fatalf("before: %v", got)
		}
	}
	w.owner.restrict(w.page, "view", w.owner.id)
	if got := titlesOfSearch(t, w.reader, "memorestricted"); len(got) != 1 {
		t.Fatalf("restricted: %v", got)
	}
	if got := titlesOfQuickSearch(t, w.reader, "memorestricted"); len(got) != 1 {
		t.Fatalf("quick search of a restricted page: %v", got)
	}
	w.owner.restrict(w.page, "view")
	if got := titlesOfSearch(t, w.reader, "memorestricted"); len(got) != 2 {
		t.Fatalf("lifted: %v", got)
	}
}

// searched asks one search service for the pages of a word, as the person, the way a node does.
func searched(t *testing.T, s *search.Service, person, word string) search.Results {
	t.Helper()
	out, err := s.Search(context.Background(), uuid.MustParse(person), search.Query{Text: word, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fillAndCompare fills the memory of the node's search service with two searches, applies the
// change, and demands that the memory and a service that has none give the same answer, which is the
// answer the test expects.
func fillAndCompare(t *testing.T, w memoWorld, word string, change func(), want int) {
	t.Helper()
	node := w.e.app.Search()
	for range 2 {
		if got := searched(t, node, w.reader.id, word); got.Total != 2 {
			t.Fatalf("before the change: %d found", got.Total)
		}
	}
	change()
	remembered := searched(t, node, w.reader.id, word)
	fresh := searched(t, search.NewService(w.e.app.Pool()), w.reader.id, word)
	if remembered.Total != fresh.Total || remembered.Total != want {
		t.Fatalf("after the change the node found %d, a service with no memory %d, wanted %d", remembered.Total, fresh.Total, want)
	}
}

func TestASearchFollowsASpaceThatIsArchivedTrashedAndBroughtBack(t *testing.T) {
	for _, status := range []string{"archived", "trashed"} {
		t.Run(status, func(t *testing.T) {
			w := newMemoWorld(t, "memostatus"+status)
			fillAndCompare(t, w, "memostatus"+status, func() {
				w.e.sql("UPDATE spaces SET status = $1 WHERE id = $2", status, w.other)
			}, 1)
			w.e.sql("UPDATE spaces SET status = 'active' WHERE id = $1", w.other)
			if got := searched(t, w.e.app.Search(), w.reader.id, "memostatus"+status); got.Total != 2 {
				t.Fatalf("after the space was brought back: %d found", got.Total)
			}
		})
	}
}

func TestASearchFollowsAGroupMembershipThatChangesAfterTheSpacesWereRemembered(t *testing.T) {
	w := newMemoWorld(t, "memogroup")
	group, err := w.e.app.Identity().CreateGroup(context.Background(), identity.SystemCaller("test"), identity.NewGroup{Name: "Memo readers"})
	if err != nil {
		t.Fatal(err)
	}
	w.e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", w.other, w.reader.id)
	w.owner.grant(w.other, "group", group.ID.String(), permissions.TemplateViewer)
	w.e.sql("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", group.ID, w.reader.id)
	fillAndCompare(t, w, "memogroup", func() {
		w.e.sql("DELETE FROM group_members WHERE group_id = $1 AND user_id = $2", group.ID, w.reader.id)
	}, 1)
	w.e.sql("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", group.ID, w.reader.id)
	if got := searched(t, w.e.app.Search(), w.reader.id, "memogroup"); got.Total != 2 {
		t.Fatalf("after the person joined the group again: %d found", got.Total)
	}
}

func TestASearchFindsNothingOnceThePersonIsDisabledOrHasExpired(t *testing.T) {
	changes := map[string]string{
		"disabled": "UPDATE users SET status = 'disabled' WHERE id = $1",
		"expired":  "UPDATE users SET expires_at = now() - interval '1 minute' WHERE id = $1",
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			w := newMemoWorld(t, "memoperson"+name)
			fillAndCompare(t, w, "memoperson"+name, func() { w.e.sql(change, w.reader.id) }, 0)
		})
	}
}

func TestASearchFindsNothingOnceThePersonMayNoLongerUseTheProduct(t *testing.T) {
	w := newMemoWorld(t, "memoproduct")
	fillAndCompare(t, w, "memoproduct", func() {
		w.e.sql("DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission = $2", w.reader.id, identity.PermUseProduct)
	}, 0)
}

// Two nodes keep a memory each. One change reaches both, because the database says in every search
// whether the generation a memory was read under is still the current one.
func TestTwoSearchServicesBothFollowAChangeMadeAfterTheyRemembered(t *testing.T) {
	w := newMemoWorld(t, "memotwonodes")
	nodes := []*search.Service{w.e.app.Search(), search.NewService(w.e.app.Pool())}
	for _, node := range nodes {
		for range 2 {
			if got := searched(t, node, w.reader.id, "memotwonodes"); got.Total != 2 {
				t.Fatalf("before: %d found", got.Total)
			}
		}
	}
	w.e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", w.other, w.reader.id)
	for i, node := range nodes {
		if got := searched(t, node, w.reader.id, "memotwonodes"); got.Total != 1 {
			t.Fatalf("node %d found %d after the grant was taken away", i, got.Total)
		}
	}
}

// The memory only narrows what a search picks. When it is wider than the truth, which a missed
// generation would make, every row the search returns, its total and its mark of a cut-off still
// come from the rule of visible pages. The grant is taken away with the triggers off, so that the
// generation stays and the memory keeps the space.
func TestAMemoryWiderThanTheTruthStillShowsAndCountsOnlyWhatMayBeSeen(t *testing.T) {
	w := newMemoWorld(t, "memowider")
	node := w.e.app.Search()
	for range 2 {
		if got := searched(t, node, w.reader.id, "memowider"); got.Total != 2 {
			t.Fatalf("before: %d found", got.Total)
		}
	}
	before := w.e.scalar("SELECT n::text FROM permission_generation")
	w.e.sql(`DO $$ BEGIN SET LOCAL session_replication_role = replica;
		DELETE FROM space_grants WHERE space_id = '` + w.other + `' AND subject_id = '` + w.reader.id + `'; END $$`)
	if after := w.e.scalar("SELECT n::text FROM permission_generation"); after != before {
		t.Fatalf("the generation moved from %s to %s, so the memory was not left wider than the truth", before, after)
	}
	got := searched(t, node, w.reader.id, "memowider")
	if got.Total != 1 || got.Capped || len(got.Results) != 1 {
		t.Fatalf("a stale memory showed %d results, a total of %d, capped %v", len(got.Results), got.Total, got.Capped)
	}
	if titles := titlesOfQuickSearch(t, w.reader, "memowider"); len(titles) != 1 {
		t.Fatalf("the box with a stale memory showed %v", titles)
	}
}

// A key limited to one space asks the same person's questions, and never gets what the person's
// own remembered spaces would give it.
func TestASearchOfAKeyLimitedToASpaceNeverGetsTheSpacesOfItsPerson(t *testing.T) {
	w := newMemoWorld(t, "memolimited")
	limited := w.e.tokenWith(w.reader, []string{"read"}, w.space)
	for range 2 {
		if got := titlesOfSearch(t, w.reader, "memolimited"); len(got) != 2 {
			t.Fatalf("the person: %v", got)
		}
	}
	status, out := w.e.doToken(limited, "GET", "/api/v1/search?q=memolimited", nil)
	if status != 200 {
		t.Fatalf("the key: %d %s", status, out)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(out), &body); err != nil {
		t.Fatalf("the key's answer: %v", err)
	}
	if got := titlesIn(body, "results"); len(got) != 1 || got[0] != "memolimited in the first space" {
		t.Fatalf("the limited key found %v", got)
	}
	if got := titlesOfSearch(t, w.reader, "memolimited"); len(got) != 2 {
		t.Fatalf("the person after the key: %v", got)
	}
}
