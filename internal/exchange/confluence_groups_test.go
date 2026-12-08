// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func TestGroupsConfirmedAreCheckedBeforeAnyLookup(t *testing.T) {
	id := uuid.New()
	// The names that are refused for their form are in the report, so only their form refuses them.
	known := map[string]bool{"readers": true, strings.Repeat("a", maxCellBytes+1): true, "a\xffb": true}
	for name, in := range map[string]map[string]uuid.UUID{
		"a group without a name":                {"": id},
		"a name that is too long":               {strings.Repeat("a", maxCellBytes+1): id},
		"a name that is no text":                {"a\xffb": id},
		"a group not in the backup":             {"strangers": id},
		"a group not in the backup in capitals": {"STRANGERS": id},
	} {
		if _, err := (&Service{}).checkGroups(context.Background(), known, in); !isKind(err, apperr.KindInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTooManyGroupsAreRefused(t *testing.T) {
	in := make(map[string]uuid.UUID, maxMappedGroups+1)
	for i := range maxMappedGroups + 1 {
		in["group "+strconv.Itoa(i)] = uuid.New()
	}
	if _, err := (&Service{}).checkGroups(context.Background(), nil, in); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("%v", err)
	}
}

func TestNoGroupIsConfirmedWhenNothingIsChosen(t *testing.T) {
	got, err := (&Service{}).confirmedGroups(context.Background(), ImportMapping{})
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

// groupsOfASpaceWithRestrictionsAndGrants is the list of groups of a backup in which "Readers" is
// restricted twice and granted once, "Ghosts" is granted and was confirmed, and two other names
// must not count: a permission that gives no access and the grant to everyone.
func groupsOfASpaceWithRestrictionsAndGrants(t *testing.T) (list []ConfluenceGroup, people ConfluencePeople, here uuid.UUID) {
	t.Helper()
	b := testutil.NewConfluenceBackup()
	page := b.Page("Secret", 0, 0, "u1", "<p>x</p>")
	b.Restrict(page, "View", "", "Readers")
	b.Restrict(page, "Edit", "", "readers")
	b.Grant("VIEWSPACE", "READERS", "", false)
	b.Grant("VIEWSPACE", "Ghosts", "", false)
	b.Grant("NOTAPERMISSION", "Strangers", "", false)
	b.Grant("VIEWSPACE", "", "", true)
	here, ghosts := uuid.New(), uuid.New()
	x, p := plannerOf(t, b, nil, map[string]uuid.UUID{"ghosts": ghosts})
	p.suggest = map[string]HereGroup{"readers": {ID: here, Name: "Readers"}, "ghosts": {ID: ghosts, Name: "Ghosts"}}
	if _, err := p.plan(x.pages[0]); err != nil {
		t.Fatal(err)
	}
	return p.groupReport(&people), people, here
}

func TestTheGroupsOfTheReportCountWhatEachRestrictsAndGrants(t *testing.T) {
	list, people, _ := groupsOfASpaceWithRestrictionsAndGrants(t)
	if len(list) != 2 || people.Groups != 2 || people.GroupsConfirmed != 1 || people.GroupsMore != 0 {
		t.Fatalf("%+v %+v", list, people)
	}
	if readers := list[0]; readers.Key != "readers" || readers.Restrictions != 2 || readers.Grants != 1 {
		t.Errorf("the busiest group: %+v", readers)
	}
	if other := list[1]; other.Key != "ghosts" || other.Grants != 1 {
		t.Errorf("the other group: %+v", other)
	}
}

func TestTheGroupsOfTheReportOfferOnlyTheSameNameAndShowWhatWasConfirmed(t *testing.T) {
	list, _, here := groupsOfASpaceWithRestrictionsAndGrants(t)
	if readers := list[0]; readers.Confirmed || readers.Suggested == nil || readers.Suggested.ID != here {
		t.Errorf("a group that is only offered: %+v", readers)
	}
	if other := list[1]; !other.Confirmed {
		t.Errorf("a group that was confirmed: %+v", other)
	}
}
func TestTheListOfGroupsIsLimitedAndTheRestIsCounted(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	for i := range maxListedGroups + 3 {
		b.Grant("VIEWSPACE", "group "+strconv.Itoa(i), "", false)
	}
	_, p := plannerOf(t, b, nil, nil)
	var people ConfluencePeople
	list := p.groupReport(&people)
	if len(list) != maxListedGroups || people.Groups != maxListedGroups+3 || people.GroupsMore != 3 {
		t.Fatalf("%d listed, %+v", len(list), people)
	}
}

func TestTheGroupsAnUnconfirmedRestrictionNamesAreBoundedWhateverTheBackupHolds(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Secret", 0, 0, "u1", "<p>x</p>")
	for i := range maxTrackedGroups + 10 {
		b.Restrict(page, "View", "", "group "+strconv.Itoa(i))
	}
	x, p := plannerOf(t, b, nil, nil)
	if _, err := p.plan(x.pages[0]); err != nil {
		t.Fatal(err)
	}
	if len(p.groupUse) != maxTrackedGroups {
		t.Fatalf("%d groups are tracked", len(p.groupUse))
	}
}
