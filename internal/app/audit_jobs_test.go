// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/http"
	"testing"
)

// tokenWork is a request that starts work in the background, made with a token of its person.
type tokenWork struct {
	e           *env
	by          *user
	scope, path string
	body        string
}

// startedWork gives, for each kind of job a token can start, a world where it can and the request.
var startedWork = map[string]func(t *testing.T) tokenWork{
	"pages.copy": func(t *testing.T) tokenWork {
		e := newEnv(t)
		owner, _, _, space := e.team("ENG")
		top := owner.page(space, nil, "Branch", "x")
		for i := range 51 {
			owner.page(space, top, fmt.Sprintf("Part %d", i), "x")
		}
		return tokenWork{e, owner, "content:write", "/api/v1/pages/" + top + "/copy", `{"include_children":true,"prefix":"New "}`}
	},
	"export": func(t *testing.T) tokenWork {
		e, owner, space, parent, _ := exportSetup(t)
		return tokenWork{e, owner, "content:export", "/api/v1/exports",
			mustJSON(t, map[string]any{"space_id": space, "root_id": parent, "format": "text"})}
	},
	"markdown_import": func(t *testing.T) tokenWork {
		e := newEnv(t)
		owner, _, _, space := e.team("ENG")
		return tokenWork{e, owner, "content:write", "/api/v1/spaces/" + space + "/imports?filename=notes.md", "# Notes\n\nwords"}
	},
	"template_set": func(t *testing.T) tokenWork {
		e := newEnv(t)
		owner, _, _, space := e.team("ENG")
		template := owner.guided(space, "Planning round", "Overview")
		for i := range 26 {
			owner.entry(template, map[string]any{"name": fmt.Sprintf("Team %02d", i), "parent": "root"})
		}
		return tokenWork{e, owner, "content:write", "/api/v1/templates/" + template + "/sets", mustJSON(t, map[string]any{"space_id": space})}
	},
	"site_build": func(t *testing.T) tokenWork {
		s := siteSetup(t)
		s.choose(s.home)
		return tokenWork{s.env, s.owner, "content:share", "/api/v1/sites/" + s.site + "/publish", mustJSON(t, map[string]any{"confirm": siteName})}
	},
	"publishing.start": func(t *testing.T) tokenWork {
		s := newStartWorld(newEnv(t), "GUIDE")
		return tokenWork{s.e, s.admin, "spaces:manage", "/api/v1/spaces/" + s.space + "/publishing/start", mustJSON(t, s.startBody())}
	},
	"release.run": func(t *testing.T) tokenWork {
		w := newPubWorld(newEnv(t), "ONE")
		w.manyDraftPages("Section", 1, 2)
		run := w.previewRun(w.admin, runBody{"scope": "space"})["id"].(string)
		return tokenWork{w.e, w.admin, "spaces:manage", "/api/v1/spaces/" + w.draft + "/releases/" + run + "/start", `{"note":"by a script"}`}
	},
}

// A job ends after its request, and what it writes in the log must still name the token.
func TestEveryKindOfWorkInTheBackgroundKeepsItsToken(t *testing.T) {
	for kind, start := range startedWork {
		t.Run(kind, func(t *testing.T) {
			work := start(t)
			work.wantKept(kind)
		})
	}
}

// wantKept starts the work with a token, runs it, and holds the job and its events to that token.
func (w tokenWork) wantKept(kind string) {
	w.e.t.Helper()
	made := w.by.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "Nightly sums", "scopes": []string{w.scope}})
	id := made["token"].(map[string]any)["id"].(string)
	const byHand = "SELECT count(*) FROM audit_entries WHERE actor_id = $1 AND payload NOT LIKE '%\"via\":%'"
	before := w.e.count(byHand, w.by.id)

	if status, out := w.e.bearer("POST", w.path, made["secret"].(string), w.body); status != http.StatusOK && status != http.StatusAccepted {
		w.e.t.Fatalf("the request: %d %s", status, out)
	}
	w.e.wantRows(1, "SELECT count(*) FROM jobs WHERE kind = $1 AND status = 'queued' AND via->>'token_id' = $2", kind, id)
	asked := w.e.count("SELECT count(*) FROM audit_entries WHERE payload LIKE '%' || $1 || '%' AND payload LIKE '%\"via\":%'", id)
	w.e.runJobs()

	w.e.wantRows(0, "SELECT count(*) FROM jobs WHERE kind = $1 AND (status <> 'done' OR via->>'token_id' IS DISTINCT FROM $2)", kind, id)
	if now := w.e.count(byHand, w.by.id); now != before {
		w.e.t.Errorf("%d events of the work do not name the token", now-before)
	}
	written := w.e.count("SELECT count(*) FROM audit_entries WHERE payload LIKE '%' || $1 || '%' AND payload LIKE '%\"via\":%'", id)
	if kind != "export" && written == asked {
		w.e.t.Errorf("the work wrote no event that names the token")
	}
}
