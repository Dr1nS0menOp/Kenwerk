// SPDX-License-Identifier: Apache-2.0

package exchange

// The tally of a page written from a site. A run that goes on cannot plan such a page again, as what
// the site held beyond the snapshot was fetched for that page only, so what the page added to the
// report is kept in import_items, in the transaction of the page. The report of a run that went on is
// then that of a run in one go.

import (
	"maps"
	"slices"
)

// pageTally is what one page added to the report: counts, and the ids of the accounts it touched.
type pageTally struct {
	Versions, Files, Comments, Labels, Restrictions int
	// What the planner counted on the page (cfCounts).
	Missing, Large, Dropped, BadLabels, Unmatched, Kept, Unread, Closed int
	Notes, Macros, Servers                                              map[string]int
	// Accounts counts, for each account, the pages it wrote, its comments and its mentions.
	Accounts map[string][3]int
	// Authors are the accounts that made a version or a reply of the page.
	Authors []string
	// What the write found on the site (siteCounts).
	Changed, VersionsUnread, RepliesUnread, ClosedUnread, FilesFailed, FileVersionsUnread, FilesBlocked, OverLimit int
}

// siteTotals are the counts of the site that a page can add to.
type siteTotals struct {
	changed, versionsUnread, repliesUnread, closedUnread, filesFailed, fileVersionsUnread, filesBlocked, overLimit int
}

func totalsOf(c *siteCounts) siteTotals {
	return siteTotals{c.ChangedDuring, c.VersionsUnread, c.RepliesUnread, c.ClosedUnread, c.FilesFailed, c.FileVersionsUnread, c.FilesBlocked, c.OverLimit}
}

// planSite plans one page with counts of its own, and returns them as its tally, added to those of
// the run.
func (p *cfPlanner) planSite(it *cfItem, before siteTotals) (cfPagePlan, *pageTally, error) {
	counts, stats := p.counts, p.stats
	p.counts = cfCounts{notes: map[string]int{}, macros: map[string]int{}, servers: map[string]int{}}
	p.stats = newAccountStats()
	plan, err := p.plan(it)
	page, met := p.counts, p.stats
	p.counts, p.stats = counts, stats
	if err != nil {
		return plan, nil, err
	}
	now := totalsOf(p.x.site)
	t := &pageTally{Versions: len(plan.page.Versions), Files: len(plan.files), Comments: len(plan.comments), Labels: len(plan.labels),
		Restrictions: len(plan.restrictions), Missing: page.missingFiles, Large: page.largeFiles, Dropped: page.droppedVersions,
		BadLabels: page.badLabels, Unmatched: page.unmatched, Kept: page.keptAsWords, Unread: page.unreadBodies, Closed: page.closedPages,
		Notes: page.notes, Macros: page.macros, Servers: page.servers, Accounts: map[string][3]int{}, Authors: p.authorsOfPage(it),
		Changed: now.changed - before.changed, VersionsUnread: now.versionsUnread - before.versionsUnread,
		RepliesUnread: now.repliesUnread - before.repliesUnread, ClosedUnread: now.closedUnread - before.closedUnread,
		FilesFailed: now.filesFailed - before.filesFailed, FileVersionsUnread: now.fileVersionsUnread - before.fileVersionsUnread,
		FilesBlocked: now.filesBlocked - before.filesBlocked, OverLimit: now.overLimit - before.overLimit}
	for account, c := range met.by {
		t.Accounts[account] = [3]int{c.pages, c.comments, c.mentions}
	}
	p.addTally(t)
	return plan, t, nil
}

// authorsOfPage are the accounts that made a version of a page or a reply on it, which the snapshot
// does not name.
func (p *cfPlanner) authorsOfPage(it *cfItem) []string {
	seen := map[string]bool{}
	add := func(key string) {
		if key != "" {
			seen[p.x.directory.accountOf(key)] = true
		}
	}
	// The current version may be newer than the one that was read.
	add(it.modifier)
	for _, v := range p.x.versions[it.id] {
		add(v.creator)
	}
	for _, c := range p.x.comments[it.id] {
		add(c.creator)
	}
	return slices.Sorted(maps.Keys(seen))
}

// addTally adds what the planner and the people step count of a page to those of the run.
func (p *cfPlanner) addTally(t *pageTally) {
	p.counts.missingFiles += t.Missing
	p.counts.largeFiles += t.Large
	p.counts.droppedVersions += t.Dropped
	p.counts.badLabels += t.BadLabels
	p.counts.unmatched += t.Unmatched
	p.counts.keptAsWords += t.Kept
	p.counts.unreadBodies += t.Unread
	p.counts.closedPages += t.Closed
	addCounts(p.counts.notes, t.Notes)
	addCounts(p.counts.macros, t.Macros)
	addCounts(p.counts.servers, t.Servers)
	for _, account := range slices.Sorted(maps.Keys(t.Accounts)) {
		if c := p.stats.of(account); c != nil {
			n := t.Accounts[account]
			c.pages += n[0]
			c.comments += n[1]
			c.mentions += n[2]
		}
	}
}

// replay adds the tally of a page that an earlier job wrote.
func (p *cfPlanner) replay(t *pageTally) {
	p.addTally(t)
	p.x.site.ChangedDuring += t.Changed
	p.x.site.VersionsUnread += t.VersionsUnread
	p.x.site.RepliesUnread += t.RepliesUnread
	p.x.site.ClosedUnread += t.ClosedUnread
	p.x.site.FilesFailed += t.FilesFailed
	p.x.site.FileVersionsUnread += t.FileVersionsUnread
	p.x.site.FilesBlocked += t.FilesBlocked
	p.x.site.OverLimit += t.OverLimit
}

// count adds what a page with this tally brought to the counts of the run.
func (t *pageTally) count(result *ImportResult, report *ConfluenceReport, it *cfItem) {
	result.Pages++
	if it.kind == cfPost {
		report.Posts++
	}
	result.Versions += t.Versions
	result.Files += t.Files
	result.Comments += t.Comments
	report.Labels += t.Labels
	report.Restrictions += t.Restrictions
}
