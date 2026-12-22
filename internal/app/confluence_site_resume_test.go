// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"
)

// What a read of a site does twice after a stop is counted once, and what a start that did not end left
// behind is removed (spec 125). The site is invented, as in confluence_site_import_test.go.

// A removal of the snapshot waits in a queue, and nothing else removes what a start whose commit failed
// left: the key of a connection is queued when the connection goes without a run.
func TestWipingAConnectionWithoutARunQueuesTheRemovalOfItsSnapshot(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	removals := `SELECT count(*) FROM storage_deletions WHERE object_key = $1`
	old := admin.connect(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours' WHERE id = $1`, old)
	ran, _ := admin.startRead(d)
	e.runJobs()
	e.sql(`INSERT INTO import_connections (id, created_by, site, credential) VALUES ($1, $2, 'https://invented.example', '\x00')`, ran, admin.id)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.connectionRows() != 0 {
		t.Fatalf("%d connections are left", e.connectionRows())
	}
	if n := e.count(removals, "imports/"+old); n != 1 {
		t.Fatalf("%d removals are queued for a connection that no run took up", n)
	}
	if n := e.count(removals, "imports/"+ran); n != 0 {
		t.Fatalf("the clean-up queued the removal of the snapshot of a run: %d", n)
	}
}

func TestRemovingAConnectionWithoutARunQueuesTheRemovalOfItsSnapshot(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	if n := e.count(`SELECT count(*) FROM storage_deletions WHERE object_key = $1`, "imports/"+id); n != 1 {
		t.Fatalf("%d removals are queued", n)
	}
}

// A page whose details were half read when the worker stopped is read again from its start. One of its
// calls finds nothing the token may see, so what the read could not see is counted once too.
func TestAPageReadAgainAfterAStopIsCountedOnce(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	// The stop comes at the last call of the page, so everything a page keeps was kept once already.
	stopAt := "/wiki/api/v2/pages/9101/restriction-state"
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/wiki/api/v2/pages/9101/inline-comments":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == stopAt && ctx.Err() == nil:
			stop()
			<-r.Context().Done()
		default:
			return false
		}
		return true
	})
	stopped, _ := admin.startRead(d)
	_, _ = e.app.Jobs().RunOnce(ctx)
	e.restIsOver()
	e.runJobs()
	whole, _ := admin.startRead(d)
	e.runJobs()
	report := `SELECT report::text FROM import_runs WHERE id = $1`
	if e.runState(stopped) != "ready" || e.runState(whole) != "ready" {
		t.Fatalf("the reads are %s and %s", e.runState(stopped), e.runState(whole))
	}
	if got, want := e.scalar(report, stopped), e.scalar(report, whole); got != want {
		t.Fatalf("the read that was stopped reports\n%s\nand the one that was not\n%s", got, want)
	}
}

// A parent that could not be read is not asked for again by the job that goes on.
func TestAParentThatCouldNotBeReadIsNotAskedForAgainAfterAStop(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/wiki/api/v2/spaces/9001/pages" && r.URL.Query().Get("cursor") == "second":
			_, _ = w.Write([]byte(`{"results":[` + importSitePage("9103", "Below the folder", "9301", "folder", 1, 1, "<p>a</p>") + `,` +
				importSitePage("9104", "Below another", "9302", "folder", 2, 1, "<p>b</p>") + `],"_links":{}}`))
		case r.URL.Path == "/wiki/api/v2/folders/9301":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/wiki/api/v2/folders/9302" && ctx.Err() == nil:
			stop()
			<-r.Context().Done()
		default:
			return false
		}
		return true
	})
	id, _ := admin.startRead(d)
	_, _ = e.app.Jobs().RunOnce(ctx)
	e.restIsOver()
	e.runJobs()
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the read is %s: %s", got, e.runReason(id))
	}
	if got := d.called("/wiki/api/v2/folders/9301"); got != 1 {
		t.Fatalf("the parent that could not be read was asked for %d times", got)
	}
	if got := d.called("/wiki/api/v2/folders/9302"); got != 2 {
		t.Fatalf("the parent whose call was cut off was asked for %d times", got)
	}
}
