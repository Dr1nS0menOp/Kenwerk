// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/plaintext"
)

// Limits of the people step (spec 119, D17, D19 and D32).
const (
	maxListedAccounts   = 2000
	maxTrackedAccounts  = 50_000
	maxMappedAccounts   = 5000
	maxAccountKeyBytes  = 200
	maxDisplayNameRunes = 100
	maxShownIdentity    = maxAccountKeyBytes
)

// cfIdentity is how the backup names one account.
type cfIdentity struct{ userKey, username, aaid string }

// cfDirectory knows the accounts of user_mapping, and tells which account a name belongs to. An
// account is known by one key: its account id, else its user name, else its user key (D20).
type cfDirectory struct {
	byKey  map[string]string
	byName map[string]string
	known  map[string]cfIdentity
}

func newDirectory() *cfDirectory {
	return &cfDirectory{byKey: map[string]string{}, byName: map[string]string{}, known: map[string]cfIdentity{}}
}

// add reads one row of user_mapping. A row without a user key names nobody the rest of the
// backup can point at, so it is left out.
func (d *cfDirectory) add(userKey, username, lowerName, aaid string) {
	if userKey == "" {
		return
	}
	account := firstOf(aaid, username, userKey)
	d.byKey[userKey] = account
	d.known[account] = cfIdentity{userKey: userKey, username: username, aaid: aaid}
	for _, name := range []string{username, lowerName, aaid} {
		if name != "" {
			d.byName[strings.ToLower(name)] = userKey
		}
	}
}

// accountOf is the key of the account that a user key, an account id or a user name names. A
// name the directory does not know is its own key, so an account that user_mapping lacks is still
// listed and still mapped under the name it was found by.
func (d *cfDirectory) accountOf(name string) string {
	if name == "" {
		return ""
	}
	if account, ok := d.byKey[name]; ok {
		return account
	}
	if key, ok := d.byName[strings.ToLower(name)]; ok {
		return d.byKey[key]
	}
	return name
}

// identityOf is what the backup says of an account, for the list the administrator maps.
func (d *cfDirectory) identityOf(account string) cfIdentity {
	if id, ok := d.known[account]; ok {
		return id
	}
	return cfIdentity{}
}

func (x *cfIndex) readUser(r tableRow) error {
	x.directory.add(x.intern(r.text("user_key")), r.text("username"), r.text("lower_username"), r.text("aaid"))
	return nil
}

// accountCounts is what one account touches in the backup.
type accountCounts struct{ pages, comments, restrictions, mentions int }

// accountStats counts, for each account, what it touches. It stops tracking new accounts past
// a limit, so a crafted backup with endless accounts cannot grow it (D32).
type accountStats struct {
	by   map[string]*accountCounts
	over int
}

func newAccountStats() *accountStats { return &accountStats{by: map[string]*accountCounts{}} }

func (s *accountStats) of(account string) *accountCounts {
	if account == "" {
		return nil
	}
	if c, ok := s.by[account]; ok {
		return c
	}
	// An account whose key is too long to show is not listed, so no key in the list is ever cut.
	if len(s.by) >= maxTrackedAccounts || len(account) > maxAccountKeyBytes {
		s.over++
		return nil
	}
	c := &accountCounts{}
	s.by[account] = c
	return c
}

// Which part of a page an account was met in, so a page counts once for each (D17).
const (
	metAsAuthor uint8 = 1 << iota
	metAsMention
)

// touched is the accounts met on the page being planned, and how.
type touched map[string]uint8

func (t touched) add(account string, how uint8) {
	if account != "" {
		t[account] |= how
	}
}

// settle adds a finished page to the counts: once for each account, however often it was met.
func (s *accountStats) settle(t touched) {
	for account, how := range t {
		c := s.of(account)
		if c == nil {
			continue
		}
		if how&metAsAuthor != 0 {
			c.pages++
		}
		if how&metAsMention != 0 {
			c.mentions++
		}
	}
}

// countRestriction counts a restriction that names an account.
func (p *cfPlanner) countRestriction(r cfRestriction) {
	if r.userKey == "" {
		return
	}
	if c := p.stats.of(p.account(r.userKey, "")); c != nil {
		c.restrictions++
	}
}

// countComment counts a comment written by an account.
func (p *cfPlanner) countComment(userKey string) {
	if c := p.stats.of(p.account(userKey, "")); c != nil {
		c.comments++
	}
}

// ConfluenceAccount is one account of the backup, with what it touches, for the people step.
type ConfluenceAccount struct {
	Account      string `json:"account"`
	UserKey      string `json:"user_key,omitempty"`
	Username     string `json:"username,omitempty"`
	AAID         string `json:"aaid,omitempty"`
	Pages        int    `json:"pages"`
	Comments     int    `json:"comments"`
	Restrictions int    `json:"restrictions"`
	Mentions     int    `json:"mentions"`
	Mapped       bool   `json:"mapped"`
	Named        bool   `json:"named"`
}

// ConfluencePeople counts the accounts of a report, which stays when the list itself is gone.
type ConfluencePeople struct {
	Accounts  int `json:"accounts"`
	Mapped    int `json:"mapped"`
	Named     int `json:"named"`
	Unmatched int `json:"unmatched"`
	// More is how many accounts the list does not show.
	More int `json:"more"`
}

// shown cuts what an account says of itself to a length a list may show.
func shown(s string) string {
	return string(cutRunes([]rune(strings.ToValidUTF8(s, "")), maxShownIdentity))
}

// accountReport lists the accounts the planner met, the busiest first, and counts all of them.
func (p *cfPlanner) accountReport() ([]ConfluenceAccount, ConfluencePeople) {
	all := make([]ConfluenceAccount, 0, len(p.stats.by))
	var people ConfluencePeople
	for account, c := range p.stats.by {
		_, mapped := p.people[account]
		_, named := p.names[account]
		id := p.x.directory.identityOf(account)
		all = append(all, ConfluenceAccount{Account: shown(account), UserKey: shown(id.userKey), Username: shown(id.username),
			AAID: shown(id.aaid), Pages: c.pages, Comments: c.comments, Restrictions: c.restrictions, Mentions: c.mentions,
			Mapped: mapped, Named: named && !mapped})
		people.Accounts++
		switch {
		case mapped:
			people.Mapped++
		case named:
			people.Named++
		default:
			people.Unmatched++
		}
	}
	people.More = p.stats.over
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i].Pages+all[i].Comments+all[i].Restrictions+all[i].Mentions, all[j].Pages+all[j].Comments+all[j].Restrictions+all[j].Mentions
		return a > b || a == b && all[i].Account < all[j].Account
	})
	if len(all) > maxListedAccounts {
		people.More += len(all) - maxListedAccounts
		all = all[:maxListedAccounts]
	}
	return all, people
}

// cleanDisplayName is a name as a mention may show it: words, no markup characters, no marks of
// direction, at most maxDisplayNameRunes.
func cleanDisplayName(raw string) (string, bool) {
	name := strings.TrimSpace(plaintext.WithoutDirectionMarks(raw))
	if name == "" || len([]rune(name)) > maxDisplayNameRunes || strings.ContainsAny(name, "<>") {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return name, true
}

// knownAccounts is the set of accounts the report of a run lists, or nil when the report lists
// none, so a run that failed before it was read can still be mapped.
func knownAccounts(run ImportRun) map[string]bool {
	if run.Report.Confluence == nil || len(run.Report.Confluence.Accounts) == 0 {
		return nil
	}
	out := make(map[string]bool, len(run.Report.Confluence.Accounts))
	for _, a := range run.Report.Confluence.Accounts {
		out[a.Account] = true
	}
	return out
}

// checkAccountKeys refuses a key that is empty, too long, or not one of the accounts the report
// lists. No list means no check, as for a run that failed before it was read.
func checkAccountKeys(known map[string]bool, keys []string) error {
	for _, key := range keys {
		if key == "" || len(key) > maxAccountKeyBytes {
			return apperr.Invalid("An account of the backup has a name of 1 to 200 characters.")
		}
		if known != nil && !known[shown(key)] {
			return apperr.Invalid("That account is not in this backup.")
		}
	}
	return nil
}

// cleanAccountNames checks the names given to accounts that are no person here (D19).
func cleanAccountNames(known map[string]bool, in map[string]string) (map[string]string, error) {
	if len(in) > maxMappedAccounts {
		return nil, apperr.TooLarge("Too many accounts have a name.")
	}
	keys := make([]string, 0, len(in))
	for key := range in {
		keys = append(keys, key)
	}
	if err := checkAccountKeys(known, keys); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(in))
	for key, raw := range in {
		name, ok := cleanDisplayName(raw)
		if !ok {
			return nil, apperr.Invalid("A name is 1 to 100 characters, without markup.")
		}
		out[key] = name
	}
	return out, nil
}

// requireActivePeople refuses a person who does not exist here or cannot be signed in as. Only
// someone who can be a person here may be an author, a mention or a subject of a restriction.
func (s *Service) requireActivePeople(ctx context.Context, known map[string]bool, accounts map[string]uuid.UUID) error {
	if len(accounts) > maxMappedAccounts {
		return apperr.TooLarge("Too many accounts are matched.")
	}
	keys := make([]string, 0, len(accounts))
	targets := map[uuid.UUID]bool{}
	for key, to := range accounts {
		keys = append(keys, key)
		targets[to] = true
	}
	if err := checkAccountKeys(known, keys); err != nil {
		return err
	}
	list := make([]uuid.UUID, 0, len(targets))
	for id := range targets {
		list = append(list, id)
	}
	active, err := s.activeAmong(ctx, list)
	if err != nil {
		return err
	}
	if len(active) != len(list) {
		return apperr.Invalid("A person you matched does not exist here, or cannot sign in.")
	}
	return nil
}

// activeAmong is the set of those people that exist here and can sign in.
func (s *Service) activeAmong(ctx context.Context, list []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) AND status = 'active'`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := make(map[uuid.UUID]bool, len(list))
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active[id] = true
	}
	return active, rows.Err()
}

// confluencePeople is who the mapping names, by account, for people who are active here.
func (s *Service) confluencePeople(ctx context.Context, m ImportMapping) (map[string]uuid.UUID, error) {
	out := map[string]uuid.UUID{}
	if len(m.Accounts) == 0 {
		return out, nil
	}
	list := make([]uuid.UUID, 0, len(m.Accounts))
	for _, to := range m.Accounts {
		list = append(list, to)
	}
	active, err := s.activeAmong(ctx, list)
	if err != nil {
		return nil, err
	}
	for account, to := range m.Accounts {
		if active[to] {
			out[account] = to
		}
	}
	return out, nil
}

// confluenceChoices is what is stored when an administrator sets the choices of an import from
// Confluence: what was sent, checked, over what was stored (D17).
func (s *Service) confluenceChoices(ctx context.Context, c identity.Caller, run ImportRun, in ImportMapping) (ImportMapping, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return in, err
	}
	stored, err := mappingOf(run)
	if err != nil {
		return in, err
	}
	checked, err := s.checkConfluenceMapping(ctx, run, in)
	if err != nil {
		return in, err
	}
	return mergeConfluenceMapping(stored, checked), nil
}

// checkConfluenceMapping checks what an administrator sends for an import from Confluence and
// returns it in the form that is stored. Parts that are absent stay absent (D17).
func (s *Service) checkConfluenceMapping(ctx context.Context, run ImportRun, in ImportMapping) (ImportMapping, error) {
	known := knownAccounts(run)
	if in.Accounts != nil {
		if err := s.requireActivePeople(ctx, known, in.Accounts); err != nil {
			return in, err
		}
	}
	if in.Names != nil {
		names, err := cleanAccountNames(known, in.Names)
		if err != nil {
			return in, err
		}
		in.Names = names
	}
	if in.JiraSites != nil {
		sites, err := cleanJiraSites(in.JiraSites)
		if err != nil {
			return in, err
		}
		in.JiraSites = sites
	}
	return in, nil
}

// mergeConfluenceMapping puts what a request sends over what is stored: a part that is present
// replaces the stored one, a part that is absent leaves it (D17).
func mergeConfluenceMapping(stored, in ImportMapping) ImportMapping {
	if in.Accounts != nil {
		stored.Accounts = in.Accounts
	}
	if in.Names != nil {
		stored.Names = in.Names
	}
	if in.JiraSites != nil {
		stored.JiraSites = in.JiraSites
	}
	if strings.TrimSpace(in.SpaceKey) != "" {
		stored.SpaceKey = in.SpaceKey
	}
	return stored
}

// Mapping is what an administrator has chosen so far for an import from Confluence, or what
// the owner of another import has. It belongs to the person who started the import.
func (s *Service) Mapping(ctx context.Context, c identity.Caller, id uuid.UUID) (ImportMapping, error) {
	run, err := s.Import(ctx, c, id)
	if err != nil {
		return ImportMapping{}, err
	}
	return s.mappingFor(ctx, c, run)
}

// mappingFor is the stored choices of a run the caller may see. Those of an import from
// Confluence list who the accounts of a backup are, so they are for an administrator only.
func (s *Service) mappingFor(ctx context.Context, c identity.Caller, run ImportRun) (ImportMapping, error) {
	if run.Kind == KindConfluence {
		if err := s.requireAdministrator(ctx, c); err != nil {
			return ImportMapping{}, err
		}
	}
	return mappingOf(run)
}
