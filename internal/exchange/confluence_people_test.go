// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

const mentionOfAda = `<p>Ask <ac:link><ri:user ri:userkey="u-ada"/></ac:link> about it.</p>`

// adaBackup is a page that mentions one account, restricted to that account.
func adaBackup() (*testutil.ConfluenceBackup, int64) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ada", "acc-ada")
	page := b.Page("Plans", 0, 0, "u-ada", mentionOfAda)
	b.Restrict(page, "View", "u-ada", "")
	return b, page
}

func accountOf(t *testing.T, p *cfPlanner, key string) ConfluenceAccount {
	t.Helper()
	list, _ := p.accountReport()
	for _, a := range list {
		if a.Account == key {
			return a
		}
	}
	t.Fatalf("account %q is not listed: %+v", key, list)
	return ConfluenceAccount{}
}

func TestAnAccountIsFoundByUserKeyUserNameOrAccountId(t *testing.T) {
	d := newDirectory()
	d.add("u-1", "Ada.Lovelace", "ada.lovelace", "acc-1")
	d.add("u-2", "grace", "grace", "")
	for _, name := range []string{"u-1", "Ada.Lovelace", "ada.lovelace", "ADA.LOVELACE", "acc-1"} {
		if got := d.accountOf(name); got != "acc-1" {
			t.Errorf("%q is account %q, want acc-1", name, got)
		}
	}
	if got := d.accountOf("u-2"); got != "grace" {
		t.Errorf("an account without an account id is known by its user name, not %q", got)
	}
	if got := d.accountOf("stranger"); got != "stranger" {
		t.Errorf("an unknown account is known by the name it was found under, not %q", got)
	}
	if got := d.accountOf(""); got != "" {
		t.Errorf("nobody has no account, not %q", got)
	}
}

func TestARowOfUserMappingWithoutAKeyNamesNobody(t *testing.T) {
	d := newDirectory()
	d.add("", "ghost", "ghost", "acc-ghost")
	if got := d.accountOf("ghost"); got != "ghost" || len(d.known) != 0 {
		t.Fatalf("a row without a key was taken in: %q, %d known", got, len(d.known))
	}
}

func TestAMappedAccountIsTheAuthorAndTheSubjectOfItsRestriction(t *testing.T) {
	b, _ := adaBackup()
	ada := uuid.New()
	x, p := plannerOf(t, b, map[string]uuid.UUID{"acc-ada": ada}, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if plan.page.CreatedBy != ada || plan.page.Versions[0].AuthorID != ada {
		t.Fatal("the mapped account did not become the author")
	}
	want := cfRestrictionPlan{kind: "view", subjectType: permissions.SubjectUser, subject: ada}
	if len(plan.restrictions) != 1 || plan.restrictions[0] != want || p.counts.closedPages != 0 {
		t.Fatalf("%+v, closed %d", plan.restrictions, p.counts.closedPages)
	}
	if !strings.Contains(string(plan.page.Versions[0].Document), ada.String()) {
		t.Fatalf("the mention is not the person: %s", plan.page.Versions[0].Document)
	}
}

func TestAnUnmappedAccountClosesThePageToTheImporterAndIsCounted(t *testing.T) {
	b, _ := adaBackup()
	x, p := plannerOf(t, b, nil, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restrictions) != 1 || plan.restrictions[0].subject != p.importer {
		t.Fatalf("%+v", plan.restrictions)
	}
	if p.counts.closedPages != 1 {
		t.Fatalf("closed %d", p.counts.closedPages)
	}
	a := accountOf(t, p, "acc-ada")
	if got := [3]int{a.Pages, a.Restrictions, a.Mentions}; got != [3]int{1, 1, 1} || a.UserKey != "u-ada" {
		t.Fatalf("%+v", a)
	}
	if a.Mapped || a.Named {
		t.Fatalf("an account nobody chose is listed as chosen: %+v", a)
	}
}

func TestANameIsTextAndOpensNothing(t *testing.T) {
	b, _ := adaBackup()
	x, p := plannerOf(t, b, nil, nil)
	p.names = map[string]string{"acc-ada": "Ada L."}
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	doc := string(plan.page.Versions[0].Document)
	if !strings.Contains(doc, "@Ada L.") || strings.Contains(doc, `"mention"`) {
		t.Fatalf("a name must be text, never a mention: %s", doc)
	}
	if plan.page.CreatedBy != p.importer {
		t.Fatal("a name made the account an author")
	}
	if len(plan.restrictions) != 1 || plan.restrictions[0].subject != p.importer || p.counts.unmatched != 1 {
		t.Fatalf("a name opened a restriction: %+v", plan.restrictions)
	}
	if a := accountOf(t, p, "acc-ada"); !a.Named || a.Mapped {
		t.Fatalf("%+v", a)
	}
}

func TestAPersonMatchedHereWinsOverAName(t *testing.T) {
	b, _ := adaBackup()
	ada := uuid.New()
	x, p := plannerOf(t, b, map[string]uuid.UUID{"acc-ada": ada}, nil)
	p.names = map[string]string{"acc-ada": "Ada L."}
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if doc := string(plan.page.Versions[0].Document); strings.Contains(doc, "Ada L.") {
		t.Fatalf("the name was used for a person: %s", doc)
	}
	if a := accountOf(t, p, "acc-ada"); !a.Mapped || a.Named {
		t.Fatalf("%+v", a)
	}
}

func TestAPageCountsOnceForAnAccountHoweverOftenItIsMet(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ada", "acc-ada")
	page := b.Page("Plans", 0, 0, "u-ada", strings.Repeat(mentionOfAda, 5))
	b.Version(page, 1, "Plans", "u-ada", "2024-01-01 10:00:00", "<p>old</p>")
	b.Comment(page, 0, "u-ada", "<p>one</p>")
	b.Comment(page, 0, "u-ada", "<p>two</p>")
	x, p := plannerOf(t, b, nil, nil)
	if _, err := p.plan(x.pages[0]); err != nil {
		t.Fatal(err)
	}
	a := accountOf(t, p, "acc-ada")
	if a.Pages != 1 || a.Mentions != 1 || a.Comments != 2 {
		t.Fatalf("%+v", a)
	}
}

func TestTheListOfAccountsIsLimitedAndTheRestIsCounted(t *testing.T) {
	b, _ := adaBackup()
	_, p := plannerOf(t, b, nil, nil)
	for i := range maxListedAccounts + 5 {
		p.stats.of("a" + strconv.Itoa(i)).pages = i
	}
	list, people := p.accountReport()
	if len(list) != maxListedAccounts || people.More != 5 || people.Accounts != maxListedAccounts+5 {
		t.Fatalf("%d listed, %+v", len(list), people)
	}
	if list[0].Pages < list[len(list)-1].Pages {
		t.Fatal("the busiest account is not first")
	}
}

func TestAnAccountWithATooLongKeyIsNotListedAndStaysUnmapped(t *testing.T) {
	stats := newAccountStats()
	long := strings.Repeat("k", maxAccountKeyBytes+1)
	if c := stats.of(long); c != nil || stats.over() != 1 {
		t.Fatalf("a key that cannot be shown was tracked: %v, over %d", c, stats.over())
	}
	if stats.of(long); stats.over() != 1 {
		t.Fatalf("the same account was counted twice: %d", stats.over())
	}
	if c := stats.of(""); c != nil {
		t.Fatal("nobody was tracked")
	}
}

func TestTheAccountsTheListHoldsAreBoundedWhateverTheBackupHolds(t *testing.T) {
	stats := newAccountStats()
	for i := range maxTrackedAccounts + 3 {
		stats.of("k" + strconv.Itoa(i))
	}
	if len(stats.by) != maxTrackedAccounts || stats.over() != 3 {
		t.Fatalf("%d tracked, %d over", len(stats.by), stats.over())
	}
	// An account that is met again after the list was full still counts once.
	stats.of("k" + strconv.Itoa(maxTrackedAccounts))
	if stats.over() != 3 {
		t.Fatalf("an account met twice was counted twice: %d", stats.over())
	}
	// Past as many again the accounts left out are no longer counted, so the count is a lower bound.
	for i := range 2 * maxTrackedAccounts {
		stats.of("l" + strconv.Itoa(i))
	}
	if stats.over() != maxTrackedAccounts {
		t.Fatalf("the accounts left out are not bounded: %d", stats.over())
	}
}

func TestANameWithMarkupOrWithoutWordsIsRefused(t *testing.T) {
	known := map[string]bool{"acc": true}
	for _, bad := range []string{"", "   ", "<b>Ada</b>", "Ada\nLovelace", strings.Repeat("a", maxDisplayNameRunes+1)} {
		if _, err := cleanAccountNames(known, map[string]string{"acc": bad}); !isKind(err, apperr.KindInvalid) {
			t.Errorf("%q was taken: %v", bad, err)
		}
	}
	got, err := cleanAccountNames(known, map[string]string{"acc": "  Ada L.  "})
	if err != nil || got["acc"] != "Ada L." {
		t.Fatalf("%v %v", got, err)
	}
}

func TestAnAccountThatIsNotInTheBackupIsRefusedWhenTheReportListsAccounts(t *testing.T) {
	// The keys that are refused for their form are in the report, so only their form refuses them.
	tooLong := strings.Repeat("k", maxAccountKeyBytes+1)
	known := map[string]bool{"acc": true, "": true, tooLong: true, "a\xffb": true}
	if _, err := cleanAccountNames(known, map[string]string{"other": "Ada"}); !isKind(err, apperr.KindInvalid) {
		t.Fatalf("an unknown account was named: %v", err)
	}
	for name, key := range map[string]string{"an empty account": "", "a long account": tooLong, "an account that is no text": "a\xffb"} {
		if err := checkAccountKeys(known, []string{key}); !isKind(err, apperr.KindInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := checkAccountKeys(nil, []string{"anything"}); err != nil {
		t.Fatalf("a run without a list cannot check names: %v", err)
	}
}

func TestTooManyNamesAreRefused(t *testing.T) {
	names := make(map[string]string, maxMappedAccounts+1)
	for i := range maxMappedAccounts + 1 {
		names["k"+strconv.Itoa(i)] = "Name"
	}
	if _, err := cleanAccountNames(nil, names); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("%v", err)
	}
}

func TestTooManyMatchedAccountsAreRefused(t *testing.T) {
	accounts := make(map[string]uuid.UUID, maxMappedAccounts+1)
	for i := range maxMappedAccounts + 1 {
		accounts["k"+strconv.Itoa(i)] = uuid.New()
	}
	s := &Service{}
	if err := s.requireActivePeople(context.Background(), nil, accounts); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("%v", err)
	}
}

func TestChoicesThatAreSentReplaceAndChoicesThatAreNotKeepWhatWasStored(t *testing.T) {
	person := uuid.New()
	stored := ImportMapping{SpaceKey: "OLD", Accounts: map[string]uuid.UUID{"a": person}, Names: map[string]string{"b": "B"},
		JiraSites: map[string]string{"s": "https://jira.example.org"}}
	got := mergeConfluenceMapping(stored, ImportMapping{SpaceKey: "NEW"})
	if got.SpaceKey != "NEW" || got.Accounts["a"] != person || got.Names["b"] != "B" || got.JiraSites["s"] == "" {
		t.Fatalf("a request that only changes the key wiped the choices: %+v", got)
	}
	got = mergeConfluenceMapping(stored, ImportMapping{Names: map[string]string{}})
	if len(got.Names) != 0 || got.Accounts["a"] != person || got.SpaceKey != "OLD" {
		t.Fatalf("an empty set of names does not clear the names: %+v", got)
	}
}

func TestOnlyAWebAddressWithoutAUserOrAQueryIsAJiraSite(t *testing.T) {
	for _, bad := range []string{"", "ftp://jira.example.org", "jira.example.org", "https://user:pw@jira.example.org",
		"https://jira.example.org/?x=1", "https://jira.example.org/#top", "javascript:alert(1)", "https:///path"} {
		if _, err := cleanJiraSites(map[string]string{"server-1": bad}); !isKind(err, apperr.KindInvalid) {
			t.Errorf("%q was taken: %v", bad, err)
		}
	}
	if _, err := cleanJiraSites(map[string]string{"": "https://jira.example.org"}); !isKind(err, apperr.KindInvalid) {
		t.Error("a site without a server id was taken")
	}
	if _, err := cleanJiraSites(map[string]string{"bad id!": "https://jira.example.org"}); !isKind(err, apperr.KindInvalid) {
		t.Error("a server id with odd characters was taken")
	}
	got, err := cleanJiraSites(map[string]string{"server-1": " https://jira.example.org/jira/ "})
	if err != nil || got["server-1"] != "https://jira.example.org/jira" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestMoreThanFiftyJiraSitesAreRefused(t *testing.T) {
	sites := map[string]string{}
	for i := range maxJiraSites + 1 {
		sites["s"+strconv.Itoa(i)] = "https://jira.example.org"
	}
	if _, err := cleanJiraSites(sites); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("%v", err)
	}
}
