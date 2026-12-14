// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// mixWindow is the window of the service in the tests of the mix: small, so every kind of item
// and every tie falls at the end of a window.
const mixWindow = 10

// A tie is a run of versions written at one moment. Where the ties fall decides whether a
// window can be cut through one.
const (
	momentsDistinct  = "every version at its own moment"
	momentsAllTied   = "every version at one moment"
	momentsAcrossEnd = "a tie across the end of the window"
	momentsAtEnd     = "a tie ending exactly at the end of the window"
)

var allMoments = []string{momentsDistinct, momentsAllTied, momentsAcrossEnd, momentsAtEnd}

// moment gives the time of the version written rank-th, counting from the oldest of total
// versions, in the arrangement of ties the test asks for.
func moment(arrangement string, rank, total int) time.Time {
	fromNewest := total - 1 - rank
	tied := epoch.Add(1000 * time.Minute)
	switch arrangement {
	case momentsAllTied:
		return epoch
	case momentsAcrossEnd:
		// Eight distinct versions, then a tie of six that holds the end of a window of ten.
		if fromNewest < 8 {
			return epoch.Add(2000*time.Minute + time.Duration(rank)*time.Minute)
		}
		if fromNewest < 14 {
			return tied
		}
	case momentsAtEnd:
		// Five distinct versions, then a tie of five that ends exactly at the end of the window.
		if fromNewest < 5 {
			return epoch.Add(2000*time.Minute + time.Duration(rank)*time.Minute)
		}
		if fromNewest < mixWindow {
			return tied
		}
	}
	return epoch.Add(time.Duration(rank) * time.Minute)
}

// mixUnit is one thing the world writes: a page, or a release run with its pages.
type mixUnit struct {
	kind     string
	versions int
	// pages is how many pages of a release run, and scope its scope.
	pages int
	scope string
}

// The kinds of unit of the mix.
const (
	unitPlain     = "a page of the open space"
	unitElsewhere = "a page of another open space"
	unitSilent    = "a page whose newest version was silent"
	unitPending   = "a controlled page with a version waiting above its current one"
	unitHidden    = "a page of a space the reader cannot see"
	unitHome      = "the home page of the published space"
	unitRun       = "a release run"
	// unitRestricted is a page of the open space that only its author may view: a restriction
	// takes a page away from a person who may view the space.
	unitRestricted = "a page of the open space restricted to its author"
	// unitShared is a page of a space the guest may not view, with a restriction that names the
	// guest. A restriction only narrows who sees a page, so the guest sees nothing of it; a rule
	// of sharing a page directly would show it.
	unitShared = "a page of another space, restricted to the guest"
)

// mixPlan is the order in which the world writes its units, oldest first.
func mixPlan() []mixUnit {
	plan := []mixUnit{{kind: unitHome, versions: 1}}
	// after maps the index of a plain unit to the unit written right after it.
	after := map[int]mixUnit{
		15: {kind: unitRun, versions: 6, pages: 6, scope: "space"},
		25: {kind: unitRun, versions: 3, pages: 3, scope: "branch"},
		30: {kind: unitRun, versions: 2, pages: 2, scope: "page"},
		// Far from the newest versions, whose ties the arrangements place.
		10: {kind: unitRestricted, versions: 2},
		14: {kind: unitShared, versions: 2},
		22: {kind: unitRestricted, versions: 1},
		28: {kind: unitShared, versions: 1},
	}
	for i := range 40 {
		switch i % 8 {
		case 0, 1, 2, 3:
			plan = append(plan, mixUnit{kind: unitPlain, versions: 1 + i%2})
		case 4:
			plan = append(plan, mixUnit{kind: unitElsewhere, versions: 1})
		case 5:
			plan = append(plan, mixUnit{kind: unitSilent, versions: 2})
		case 6:
			plan = append(plan, mixUnit{kind: unitPending, versions: 2})
		case 7:
			plan = append(plan, mixUnit{kind: unitHidden, versions: 1})
		}
		if extra, ok := after[i]; ok {
			plan = append(plan, extra)
		}
	}
	return plan
}

// mix is a world that holds every kind of item the recent feed filters.
type mix struct {
	*world
	reader, author, guest    uuid.UUID
	open, elsewhere, hidden  uuid.UUID
	published, draft         uuid.UUID
	arrangement              string
	total, rank              int
	workflow, pair, homePage uuid.UUID
}

// newMix writes the plan into a world, with the ties of the arrangement.
func newMix(t *testing.T, arrangement string) *mix {
	t.Helper()
	m := &mix{world: newWorld(t, mixWindow), arrangement: arrangement}
	m.reader, m.author = m.person("reader"), m.person("author")
	m.open, m.elsewhere = m.space("OPEN", true), m.space("ELSE", true)
	m.hidden, m.published, m.draft = m.space("SHUT", false), m.space("PUB", true), m.space("DRAFT", false)
	m.guest = m.guestOf(m.open, m.published)
	m.workflow, m.pair = uuid.New(), uuid.New()
	m.exec(`INSERT INTO workflows (id, space_id, name, created_by) VALUES ($1, $2, 'Review', $3)`, m.workflow, m.open, m.author)
	m.exec(`INSERT INTO space_pairs (id, draft_space_id, published_space_id, created_by) VALUES ($1, $2, $3, $4)`,
		m.pair, m.draft, m.published, m.author)
	plan := mixPlan()
	for _, u := range plan {
		m.total += u.versions
	}
	for i, u := range plan {
		m.write(i, u)
	}
	m.exec("ANALYZE pages, page_versions")
	return m
}

// version is one version of a page and when it was written.
type version struct {
	number int
	at     time.Time
	silent bool
}

// nextVersions gives the versions of a unit, each at the moment of the next rank.
func (m *mix) nextVersions(count int, silentLast bool) []version {
	out := make([]version, count)
	for i := range out {
		out[i] = version{number: i + 1, at: moment(m.arrangement, m.rank, m.total), silent: silentLast && i == count-1}
		m.rank++
	}
	return out
}

// page writes a published page with its versions, the current one being current.
func (m *mix) page(space uuid.UUID, title string, versions []version, current int) uuid.UUID {
	m.t.Helper()
	id := uuid.New()
	m.exec(`INSERT INTO pages (id, origin_instance_id, space_id, title, status, current_version, created_by, updated_by)
		VALUES ($1, $2, $3, $4, 'published', $5, $6, $6)`, id, m.instance, space, title, current, m.author)
	for _, v := range versions {
		m.exec(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, silent, created_at)
			VALUES (gen_random_uuid(), $1, $2, $3, $4, '{"type":"doc","content":[]}', 1, $5, $6, $7)`,
			m.instance, id, v.number, title, m.author, v.silent, v.at)
	}
	return id
}

// write puts one unit of the plan into the world.
func (m *mix) write(index int, u mixUnit) {
	m.t.Helper()
	title := fmt.Sprintf("Unit %02d", index)
	switch u.kind {
	case unitHome:
		m.homePage = m.page(m.published, "Home of the published space", m.nextVersions(1, false), 1)
		m.exec("UPDATE spaces SET home_page_id = $1 WHERE id = $2", m.homePage, m.published)
	case unitPlain:
		m.page(m.open, title, m.nextVersions(u.versions, false), u.versions)
	case unitElsewhere:
		m.page(m.elsewhere, title, m.nextVersions(u.versions, false), u.versions)
	case unitSilent:
		m.page(m.open, title, m.nextVersions(u.versions, true), u.versions)
	case unitPending:
		id := m.page(m.open, title, m.nextVersions(u.versions, false), u.versions-1)
		m.exec(`INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, approved_version, approved_by, governed_by)
			VALUES ($1, $2, 1, 'approved', 'approved', $3, $4, 'space')`, id, m.workflow, u.versions-1, m.author)
	case unitHidden:
		m.page(m.hidden, title, m.nextVersions(u.versions, false), u.versions)
	case unitRestricted:
		id := m.page(m.open, restrictedTitle(index), m.nextVersions(u.versions, false), u.versions)
		m.restrictView(id, m.author)
	case unitShared:
		id := m.page(m.elsewhere, sharedTitle(index), m.nextVersions(u.versions, false), u.versions)
		m.restrictView(id, m.guest)
	case unitRun:
		m.release(title, u)
	}
}

// The titles of the pages nobody reads in the feed, which the tests look for.
const (
	restrictedPrefix = "Restricted "
	sharedPrefix     = "Shared "
)

func restrictedTitle(index int) string { return fmt.Sprintf("%s%02d", restrictedPrefix, index) }
func sharedTitle(index int) string     { return fmt.Sprintf("%s%02d", sharedPrefix, index) }

// restrictView lets only the person see the page, of those who may view its space. The rule
// reads the restriction through the tree of pages, in which every page is its own ancestor.
func (m *mix) restrictView(page, person uuid.UUID) {
	m.t.Helper()
	m.exec(`INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)`, page)
	m.exec(`INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id) VALUES ($1, 'view', 'user', $2)`, page, person)
}

// guestOf is a guest who may view the spaces, and no other.
func (m *mix) guestOf(spaces ...uuid.UUID) uuid.UUID {
	m.t.Helper()
	guest := m.person("guest")
	m.exec(`UPDATE users SET type = 'guest' WHERE id = $1`, guest)
	for _, space := range spaces {
		m.exec(`INSERT INTO space_grants (space_id, subject_type, subject_id, permission) VALUES ($1, 'user', $2, 'space.view')`, space, guest)
	}
	return guest
}

// release writes the pages a run of a release made in the published space, and the run.
func (m *mix) release(title string, u mixUnit) {
	m.t.Helper()
	run := uuid.New()
	var finished time.Time
	var twins []uuid.UUID
	for i := range u.pages {
		versions := m.nextVersions(1, false)
		finished = versions[0].at
		twins = append(twins, m.page(m.published, fmt.Sprintf("%s twin %d", title, i), versions, 1))
	}
	m.exec(`INSERT INTO release_runs (id, pair_id, scope, status, note, actor_id, finished_at)
		VALUES ($1, $2, $3, 'done', $4, $5, $6)`, run, m.pair, u.scope, "Release of "+title, m.author, finished)
	for _, twin := range twins {
		m.exec(`INSERT INTO release_run_pages (run_id, draft_page_id, draft_version, twin_page_id, twin_version, action, outcome)
			VALUES ($1, $2, 1, $3, 1, 'make', 'released')`, run, uuid.New(), twin)
	}
}

// args are the arguments of a read of the reader's feed.
func (m *mix) args(limit int, space *uuid.UUID, credential []uuid.UUID) changesArgs {
	return m.argsOf(m.reader, limit, space, credential)
}

// argsOf are the arguments of a read of the feed of a person.
func (m *mix) argsOf(person uuid.UUID, limit int, space *uuid.UUID, credential []uuid.UUID) changesArgs {
	return changesArgs{UserID: person, Limit: limit, Space: space, Spaces: credential}
}

// The mix has every kind of item in the feed of the reader: if one went missing, the tests
// below would prove less than they say.
func TestTheMixHoldsEveryKindOfItemOfTheRecentFeed(t *testing.T) {
	m := newMix(t, momentsDistinct)
	all, err := m.service.collect(context.Background(), changesSQL, m.args(200, nil, nil).list()...)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, item := range all {
		kinds[item.Kind]++
		if item.SpaceKey == "SHUT" {
			t.Errorf("%s is of a space the reader cannot see", item.Title)
		}
		if isOfARestrictedPage(item) {
			t.Errorf("%s is a page the reader may not view", item.Title)
		}
	}
	m.checkWhatTheGuestSees(t)
	for _, kind := range []string{"created", "changed", "approved", "released"} {
		if kinds[kind] == 0 {
			t.Errorf("no item of kind %q in %v", kind, kinds)
		}
	}
	if kinds["released"] != 2 {
		t.Errorf("%d released items, want the runs of scope space and branch, not the run of one page", kinds["released"])
	}
}

// isOfARestrictedPage says whether an item is of a page that neither reader of the mix may view.
func isOfARestrictedPage(item Item) bool {
	return strings.HasPrefix(item.Title, restrictedPrefix) || strings.HasPrefix(item.Title, sharedPrefix)
}

// checkWhatTheGuestSees fails the test when the feed of the guest holds an item of a space the
// guest has no grant on, or of a restricted page, or none of the two spaces the guest may view.
func (m *mix) checkWhatTheGuestSees(t *testing.T) {
	t.Helper()
	items, err := m.service.collect(context.Background(), changesSQL, m.argsOf(m.guest, 200, nil, nil).list()...)
	if err != nil {
		t.Fatal(err)
	}
	spaces := map[string]int{}
	for _, item := range items {
		spaces[item.SpaceKey]++
		if isOfARestrictedPage(item) {
			t.Errorf("%s is a page the guest may not view", item.Title)
		}
	}
	if spaces["OPEN"] == 0 || spaces["PUB"] == 0 || len(spaces) != 2 {
		t.Errorf("the guest sees %v, want items of OPEN and PUB and of no other space", spaces)
	}
}

// spaceName says which space of the mix a feed is of, for the name of a test: OPEN has more
// pages than a window, PUB too, with the release runs, and ELSE fewer, which the credential
// of some of the tests does not allow.
func (m *mix) spaceName(space *uuid.UUID) string {
	switch space {
	case nil:
		return "none"
	case &m.open:
		return "open"
	case &m.published:
		return "published"
	default:
		return "elsewhere"
	}
}

// The read by pages is the other way to the same rows: the last step reads it for a reader of a
// few pages. Here it is read directly, whatever the walk would have chosen, so the silent versions
// and the version waiting for approval of every arrangement of the mix are in what it must leave
// out or skip, which the walk reaches only when its windows hold too little (spec 122, D14).
func TestTheReadByPagesIsTheWholeFeedWhateverItsLimitAndSpace(t *testing.T) {
	ctx := context.Background()
	for _, arrangement := range allMoments {
		t.Run(arrangement, func(t *testing.T) {
			m := newMix(t, arrangement)
			for name, person := range map[string]uuid.UUID{"member": m.reader, "guest": m.guest} {
				for _, limit := range []int{1, 3, 20, 200} {
					for _, space := range []*uuid.UUID{nil, &m.open, &m.published, &m.elsewhere} {
						for _, credential := range [][]uuid.UUID{nil, {m.open, m.published}, {m.elsewhere}} {
							a := m.argsOf(person, limit, space, credential)
							want, err := m.service.collect(ctx, changesSQL, a.list()...)
							if err != nil {
								t.Fatal(err)
							}
							got, err := m.service.collect(ctx, pagesChangesSQL, a.list()...)
							if err != nil {
								t.Fatal(err)
							}
							if !slices.Equal(keys(got), keys(want)) {
								t.Errorf("%s, limit %d, space %s, credential of %d spaces: the read by pages is not the whole feed\n got  %v\n want %v",
									name, limit, m.spaceName(space), len(credential), keys(got), keys(want))
							}
						}
					}
				}
			}
		})
	}
}

// The window is a way to the same rows. Whatever the limit, the space, the limit of the
// credential and the way the moments of the versions fall, the feed the service gives is the feed
// of the query that reads every version, over release runs, silent versions, a version waiting
// for approval and the pages of a space the reader cannot see.
func TestRecentIsTheWholeFeedWhateverItsItemsLimitsAndTies(t *testing.T) {
	for _, arrangement := range allMoments {
		t.Run(arrangement, func(t *testing.T) {
			m := newMix(t, arrangement)
			for _, limit := range []int{1, 3, 20} {
				for _, space := range []*uuid.UUID{nil, &m.open, &m.published, &m.elsewhere} {
					for _, credential := range [][]uuid.UUID{nil, {m.open, m.published}, {m.elsewhere}} {
						// A credential of one small space is the case of a reader of a few pages,
						// whose last step reads by pages: one limit shows it.
						if len(credential) == 1 && limit != 3 {
							continue
						}
						name := fmt.Sprintf("limit %d, space %s, credential of %d spaces", limit, m.spaceName(space), len(credential))
						t.Run(name, func(t *testing.T) {
							m.t = t
							m.sameFeed(m.args(limit, space, credential))
						})
					}
				}
			}
			for _, limit := range []int{3, 20} {
				for _, space := range []*uuid.UUID{nil, &m.open, &m.elsewhere} {
					t.Run(fmt.Sprintf("a guest, limit %d, space %s", limit, m.spaceName(space)), func(t *testing.T) {
						m.t = t
						m.sameFeed(m.argsOf(m.guest, limit, space, nil))
					})
				}
			}
			t.Run("a cursor with a time and no page", func(t *testing.T) {
				m.t = t
				var before time.Time
				if err := m.pool.QueryRow(context.Background(),
					"SELECT created_at FROM page_versions ORDER BY created_at DESC OFFSET 30 LIMIT 1").Scan(&before); err != nil {
					t.Fatal(err)
				}
				a := m.args(3, nil, nil)
				a.Before = &before
				m.sameFeed(a)
			})
		})
	}
}
