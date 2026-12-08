// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Limits of the groups of the people step (spec 119, D35).
const (
	maxListedGroups  = 500
	maxTrackedGroups = 5000
	maxMappedGroups  = 2000
)

// HereGroup is a group of this instance, as the people step offers it.
type HereGroup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// groupUse counts what a group of the backup restricts.
type groupUse struct {
	name         string
	restrictions int
}

// ConfluenceGroup is one group of the backup that restricts a page or holds access to the space,
// for the people step. Suggested is the group here with the same name: it is only an offer, and
// a group that nobody confirmed is closed (D35). Confirmed says whether the choices held the group
// when the report was made, as Mapped does for an account (D17).
type ConfluenceGroup struct {
	// Key is the name of the group in small letters, which is what a confirmation names.
	Key          string     `json:"key"`
	Name         string     `json:"name"`
	Restrictions int        `json:"restrictions"`
	Grants       int        `json:"grants"`
	Suggested    *HereGroup `json:"suggested,omitempty"`
	Confirmed    bool       `json:"confirmed"`
}

// groupsByName lists the groups here by their name in small letters, to suggest them for the
// groups of a backup. Nothing is matched by this list.
func (s *Service) groupsByName(ctx context.Context) (map[string]HereGroup, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, id FROM groups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HereGroup{}
	for rows.Next() {
		var g HereGroup
		if err := rows.Scan(&g.Name, &g.ID); err != nil {
			return nil, err
		}
		out[strings.ToLower(g.Name)] = g
	}
	return out, rows.Err()
}

// existingGroups is the set of those groups that exist here.
func (s *Service) existingGroups(ctx context.Context, list []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM groups WHERE id = ANY($1)`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[uuid.UUID]bool, len(list))
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[id] = true
	}
	return found, rows.Err()
}

// confirmedGroups is what the mapping confirms, by the name of the group of the backup in small
// letters, for groups that still exist. A group that is not in it is closed, whatever its name.
func (s *Service) confirmedGroups(ctx context.Context, m ImportMapping) (map[string]uuid.UUID, error) {
	out := map[string]uuid.UUID{}
	if len(m.Groups) == 0 {
		return out, nil
	}
	list := make([]uuid.UUID, 0, len(m.Groups))
	for _, id := range m.Groups {
		list = append(list, id)
	}
	exist, err := s.existingGroups(ctx, list)
	if err != nil {
		return nil, err
	}
	for key, id := range m.Groups {
		if exist[id] {
			out[strings.ToLower(key)] = id
		}
	}
	return out, nil
}

// knownGroups is the set of groups the report of a run lists, or nil when it lists none.
func knownGroups(run ImportRun) map[string]bool {
	if run.Report.Confluence == nil || len(run.Report.Confluence.Groups) == 0 {
		return nil
	}
	out := make(map[string]bool, len(run.Report.Confluence.Groups))
	for _, g := range run.Report.Confluence.Groups {
		out[g.Key] = true
	}
	return out
}

// checkGroups checks the groups an administrator confirms: each is a group of the backup that the
// report lists, and a group that exists here. It returns them under the names in small letters.
func (s *Service) checkGroups(ctx context.Context, known map[string]bool, in map[string]uuid.UUID) (map[string]uuid.UUID, error) {
	if len(in) > maxMappedGroups {
		return nil, apperr.TooLarge("Too many groups are matched.")
	}
	out := make(map[string]uuid.UUID, len(in))
	list := make([]uuid.UUID, 0, len(in))
	for name, id := range in {
		key, err := groupKey(known, name)
		if err != nil {
			return nil, err
		}
		out[key] = id
		list = append(list, id)
	}
	exist, err := s.existingGroups(ctx, list)
	if err != nil {
		return nil, err
	}
	for _, id := range list {
		if !exist[id] {
			return nil, apperr.Invalid("A group you matched does not exist here.")
		}
	}
	return out, nil
}

// groupKey is the name of a group of the backup in small letters, when it is a name the report
// can hold and, with a report that lists groups, one of them.
func groupKey(known map[string]bool, name string) (string, error) {
	key := strings.ToLower(name)
	if key == "" || len(key) > maxCellBytes || !utf8.ValidString(key) {
		return "", apperr.Invalid("A group of the backup has a name of 1 to 1,000 characters.")
	}
	if known != nil && !known[key] {
		return "", apperr.Invalid("That group is not in this backup.")
	}
	return key, nil
}

// countGroupRestriction counts a restriction that names a group of the backup.
func (p *cfPlanner) countGroupRestriction(name string) {
	key := strings.ToLower(name)
	use := p.groupUse[key]
	if use == nil {
		if len(p.groupUse) >= maxTrackedGroups {
			return
		}
		use = &groupUse{name: name}
		p.groupUse[key] = use
	}
	use.restrictions++
}

// groupRows holds one row for each group the restrictions and the grants of the space name, with
// how many of each, and no more than maxTrackedGroups of them.
func (p *cfPlanner) groupRows() map[string]*ConfluenceGroup {
	byKey := map[string]*ConfluenceGroup{}
	for key, use := range p.groupUse {
		byKey[key] = &ConfluenceGroup{Key: key, Name: use.name, Restrictions: use.restrictions}
	}
	for _, g := range p.x.grants {
		if _, grants := spaceTemplates[g.permission]; g.group == "" || g.everyone || !grants {
			continue
		}
		key := strings.ToLower(g.group)
		row := byKey[key]
		if row == nil {
			if len(byKey) >= maxTrackedGroups {
				continue
			}
			row = &ConfluenceGroup{Key: key, Name: g.group}
			byKey[key] = row
		}
		row.Grants++
	}
	return byKey
}

// groupReport lists the groups of the backup that restrict a page or hold access, the busiest
// first, with the group here of the same name as a suggestion. It counts them in people.
func (p *cfPlanner) groupReport(people *ConfluencePeople) []ConfluenceGroup {
	byKey := p.groupRows()
	list := make([]ConfluenceGroup, 0, len(byKey))
	for key, row := range byKey {
		_, row.Confirmed = p.groups[key]
		if here, ok := p.suggest[key]; ok {
			row.Suggested = &here
		}
		people.Groups++
		if row.Confirmed {
			people.GroupsConfirmed++
		}
		list = append(list, *row)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].Restrictions+list[i].Grants, list[j].Restrictions+list[j].Grants
		return a > b || a == b && list[i].Key < list[j].Key
	})
	if len(list) > maxListedGroups {
		people.GroupsMore = len(list) - maxListedGroups
		list = list[:maxListedGroups]
	}
	return list
}
