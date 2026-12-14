// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// recentIndex is the index the first step of "recent" walks, newest version first.
const recentIndex = "page_versions_recent_idx"

// The load budget of the first step in buffers, a count that does not depend on how fast the
// machine is (spec 122, M3). A window of versions costs the walk of the index and, for each
// version, the checks of its page: whether a newer version exists, whether the page is
// visible, whether a release run wrote it. On generated data of 6,000 versions a window of
// 2,000 read 18,257 buffers, 9 a version; the study measured 30,363 on the dump, 15 a version,
// and the generated data of 60,000 pages with a tenth under document control 39,056, 20 a
// version. The unbounded plan that stress test 3 met read 1,042,009 on 92,937 versions, for all of them.
//
// While a transaction holds its snapshot and the same pages are published again, the old rows
// of each page cannot be pruned and every check reads them (spec 122, M3, cause 2): 70 a
// version on generated data, 152,381 for 2,000 in the study. The window still holds, only the
// cost of each of its versions rises, so the budget has a ceiling for each case.
const (
	buffersPerWindowedVersion     = 30
	buffersPerWindowedVersionHeld = 100
)

// The budget of the last step of the feed of one space, which asks each page of the space for
// its newest version and whether it may be seen, in buffers: the visible set of the space,
// built once, and for each page a few. The plan of the test, of 20 pages among 3,000 others,
// read 432 or 1,912, as PostgreSQL planned the visible set before or after it had statistics
// of the small tables of permissions; 1,480 of the larger number are that set. The budget leaves
// room for both and not for a walk of the versions of other spaces, which read 23,047.
const (
	buffersOfTheVisibleSetOfASpace = 2500
	buffersPerPageOfASpace         = 40
)

// planNode is the part of a plan of EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) that the checks read.
type planNode struct {
	NodeType     string     `json:"Node Type"`
	RelationName string     `json:"Relation Name"`
	IndexName    string     `json:"Index Name"`
	SubplanName  string     `json:"Subplan Name"`
	ActualRows   float64    `json:"Actual Rows"`
	ActualLoops  float64    `json:"Actual Loops"`
	SharedHit    int64      `json:"Shared Hit Blocks"`
	SharedRead   int64      `json:"Shared Read Blocks"`
	Plans        []planNode `json:"Plans"`
}

// anywhere says whether the node, or one below it, matches.
func (n planNode) anywhere(match func(planNode) bool) bool {
	if match(n) {
		return true
	}
	return slices.ContainsFunc(n.Plans, func(child planNode) bool { return child.anywhere(match) })
}

// buildsHash says whether a node builds a hash, as a Hash node does, or as a hashed SubPlan:
// the set of visible pages, built once (spec 061).
func buildsHash(n planNode) bool {
	return n.NodeType == "Hash" || strings.HasPrefix(n.SubplanName, "hashed SubPlan")
}

// buffers is what the node and everything below it touched in the shared cache.
func (n planNode) buffers() int64 { return n.SharedHit + n.SharedRead }

// rows is how many rows the node gave over all its runs.
func (n planNode) rows() int64 { return int64(n.ActualRows * n.ActualLoops) }

// explain runs a feed query under EXPLAIN ANALYZE and reads its plan.
func explain(ctx context.Context, pool *pgxpool.Pool, query string, args ...any) (planNode, error) {
	var out []byte
	if err := pool.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, FORMAT JSON) "+query, args...).Scan(&out); err != nil {
		return planNode{}, err
	}
	var plan []struct{ Plan planNode }
	if err := json.Unmarshal(out, &plan); err != nil || len(plan) != 1 {
		return planNode{}, fmt.Errorf("a plan that cannot be read: %v", err)
	}
	return plan[0].Plan, nil
}

// windowViolations lists how a plan breaks the budget of a first step with a window of
// window versions. None means: the versions are read through the index of the newest, under
// a Limit, no more than the window; no other read of page_versions is more than the window or
// a scan of the whole table; and the buffers stay under perVersion for each version of the window.
func windowViolations(root planNode, window int, perVersion int64) []string {
	out := nodeViolations(root, planNode{}, window)
	if !root.anywhere(func(n planNode) bool { return n.IndexName == recentIndex }) {
		out = append(out, "no walk of "+recentIndex)
	}
	if ceiling := int64(window) * perVersion; root.buffers() > ceiling {
		out = append(out, fmt.Sprintf("%d buffers, over %d for a window of %d versions", root.buffers(), ceiling, window))
	}
	return out
}

// versionsByPageViolations lists how a plan of the feed of one space of pages pages reads
// more than the pages of the space: by walking the newest versions of the table, by reading
// the table whole, or by touching more than the visible set and perPage buffers for each page.
func versionsByPageViolations(root planNode, pages int, perPage int64) []string {
	var out []string
	if root.anywhere(func(n planNode) bool { return n.IndexName == recentIndex }) {
		out = append(out, "the versions are walked newest first through "+recentIndex)
	}
	if root.anywhere(func(n planNode) bool { return n.RelationName == "page_versions" && n.NodeType == "Seq Scan" }) {
		out = append(out, "page_versions is read whole by a Seq Scan")
	}
	if ceiling := buffersOfTheVisibleSetOfASpace + int64(pages)*perPage; root.buffers() > ceiling {
		out = append(out, fmt.Sprintf("%d buffers, over %d for %d pages", root.buffers(), ceiling, pages))
	}
	return out
}

// nodeViolations lists what is wrong with a node of the plan and everything below it.
func nodeViolations(n, parent planNode, window int) []string {
	var out []string
	switch {
	case n.IndexName == recentIndex:
		out = walkViolations(n, parent, window)
	case n.RelationName == "page_versions" && n.NodeType == "Seq Scan":
		out = []string{"page_versions is read whole by a Seq Scan"}
	case n.RelationName == "page_versions" && n.ActualLoops <= 1 && n.rows() > int64(window):
		out = []string{fmt.Sprintf("%s on page_versions read %d versions in one run, over the window of %d", n.NodeType, n.rows(), window)}
	}
	for _, child := range n.Plans {
		out = append(out, nodeViolations(child, n, window)...)
	}
	return out
}

// walkViolations lists what is wrong with the walk of the index of the newest versions: it
// must sit directly under a Limit, and give no more rows than the window.
func walkViolations(walk, parent planNode, window int) []string {
	var out []string
	if parent.NodeType != "Limit" {
		out = append(out, fmt.Sprintf("the walk of %s has a %q above it, not a Limit", recentIndex, parent.NodeType))
	}
	if walk.rows() > int64(window) {
		out = append(out, fmt.Sprintf("the walk of %s read %d versions, over the window of %d", recentIndex, walk.rows(), window))
	}
	return out
}

// checkWindowedPlan fails the test for every way the plan of the first step breaks its budget,
// at perVersion buffers for each version of the window.
func checkWindowedPlan(t *testing.T, pool *pgxpool.Pool, a changesArgs, window int, perVersion int64) planNode {
	t.Helper()
	plan, err := explain(context.Background(), pool, boundedChangesSQL, append(a.list(), window)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range windowViolations(plan, window, perVersion) {
		t.Error(v)
	}
	t.Logf("the first step read %d buffers for a window of %d", plan.buffers(), window)
	return plan
}

// collectAll reads every item of a feed through the cursor, a page at a time, with the way
// of reading the test names.
func collectAll(ctx context.Context, a changesArgs, read func(context.Context, changesArgs) ([]Item, error)) ([]Item, error) {
	var all []Item
	for range 1000 {
		items, err := read(ctx, a)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return all, nil
		}
		all = append(all, items...)
		last := items[len(items)-1]
		before, beforeID := last.At, last.PageID
		a.Before, a.BeforeID = &before, &beforeID
	}
	return nil, errors.New("the feed did not end")
}
