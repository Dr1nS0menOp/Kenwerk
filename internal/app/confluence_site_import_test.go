// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The import of a space from a Confluence Cloud site (spec 125, wave CI2a), against an invented site
// that this machine serves. Nothing here names a real site, person or space.

// syntheticToken is not a token of any site. It has to be found nowhere once a read is over.
const syntheticToken = "synthetic-reader-credential-for-tests"

// importSiteDouble is an invented Confluence Cloud site. It answers what the read asks, and records what
// it was asked and with which credential.
type importSiteDouble struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	calls   []string
	headers []http.Header
	// override answers a path itself, first; it returns whether it did.
	override func(w http.ResponseWriter, r *http.Request) bool
}

func newImportSiteDouble(t *testing.T) *importSiteDouble {
	t.Helper()
	d := &importSiteDouble{t: t}
	d.srv = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *importSiteDouble) setOverride(f func(w http.ResponseWriter, r *http.Request) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.override = f
}

// called says how many calls had a path with this prefix.
func (d *importSiteDouble) called(prefix string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (d *importSiteDouble) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.calls = append(d.calls, r.URL.Path)
	d.headers = append(d.headers, r.Header.Clone())
	override := d.override
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if override != nil && override(w, r) {
		return
	}
	body, found := importSiteAnswer(r)
	if !found {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
		return
	}
	_, _ = w.Write([]byte(body)) //nolint:gosec // G705: fixed JSON of an invented site, served as application/json
}

const (
	importSiteSpaceID  = "9001"
	importSiteHomeID   = "9101"
	importSiteFolderID = "9301"
)

// importSiteAnswer is the invented space: a home page with a child, a comment, a file, a label and a note
// of the newer editor; a folder with a page in it; a post; a whiteboard and a database below the home
// page; a smart link in the folder.
func importSiteAnswer(r *http.Request) (string, bool) {
	path := r.URL.Path
	if body, ok := importSiteFixed[path]; ok {
		return body, true
	}
	switch {
	case path == "/wiki/api/v2/spaces/9001/pages":
		return importSitePages(r.URL.Query().Get("cursor")), true
	case strings.HasSuffix(path, "/restriction-state"):
		return `{"state":"OPEN"}`, true
	}
	for _, empty := range []string{"/footer-comments", "/inline-comments", "/attachments", "/labels", "/properties", "/versions", "/children"} {
		if strings.HasSuffix(path, empty) {
			return `{"results":[],"_links":{}}`, true
		}
	}
	return "", false
}

// importSitePages is one page of the pages of the invented space; the first names the next by its cursor.
func importSitePages(cursor string) string {
	if cursor == "second" {
		return `{"results":[` + importSitePage("9103", "Below the folder", "9301", "folder", 1, 1, "<p>in a folder</p>") + `],"_links":{}}`
	}
	return `{"results":[` + importSitePage("9101", "Home", "", "", 0, 3,
		`<p>Welcome</p><ac:adf-extension><ac:adf-node type="panel"><ac:adf-content><p>note</p></ac:adf-content></ac:adf-node></ac:adf-extension>`) + `,` +
		importSitePage("9102", "Guide", "9101", "page", 1, 1, "<p>guide</p>") + `],
		"_links":{"next":"/wiki/api/v2/spaces/9001/pages?cursor=second&limit=250"}}`
}

// importSiteFixed is what the invented site answers at an address, whatever the query. It is read-only
// data of the tests.
var importSiteFixed = map[string]string{
	"/wiki/rest/api/user/current": `{"accountId":"acct-reader","displayName":"Invented Reader","type":"known"}`,
	"/wiki/api/v2/spaces": `{"results":[{"id":"9001","key":"EXA","name":"Example space","type":"global","status":"current","homepageId":"9101"},
		{"id":"9002","key":"~personal","name":"Personal","type":"personal","status":"current"}],"_links":{}}`,
	"/wiki/api/v2/spaces/9001":           `{"id":"9001","key":"EXA","name":"Example space","type":"global","status":"current","homepageId":"9101"}`,
	"/wiki/api/v2/spaces/9001/blogposts": `{"results":[` + importSitePage("9201", "News", "", "", 0, 1, "<p>a post</p>") + `],"_links":{}}`,
	"/wiki/api/v2/folders/9301":          `{"id":"9301","type":"folder","status":"current","title":"A folder","parentId":"","version":{"number":1}}`,
	"/wiki/api/v2/pages/9101/descendants": `{"results":[{"id":"9102","type":"page","title":"Guide","parentId":"9101","depth":1,"childPosition":1},
		{"id":"9401","type":"whiteboard","title":"A board","parentId":"9101","depth":1,"childPosition":2},
		{"id":"9402","type":"database","title":"A table","parentId":"9101","depth":1,"childPosition":3}],"_links":{}}`,
	"/wiki/api/v2/folders/9301/descendants": `{"results":[{"id":"9103","type":"page","title":"Below the folder","parentId":"9301","depth":1,"childPosition":1},
		{"id":"9403","type":"embed","title":"A link","parentId":"9301","depth":1,"childPosition":2}],"_links":{}}`,
	"/wiki/api/v2/pages/9101/footer-comments": `{"results":[{"id":"9501","status":"current","version":{"number":1,"authorId":"acct-b","createdAt":"2024-03-01T10:00:00.000Z"},
		"body":{"storage":{"value":"<p>a question</p>"}}}],"_links":{}}`,
	"/wiki/api/v2/pages/9101/attachments": `{"results":[{"id":"att9601","status":"current","title":"notes.txt","fileSize":23,"mediaType":"text/plain",
		"createdAt":"2024-03-01T10:00:00.000Z","version":{"number":1,"authorId":"acct-a"}}],"_links":{}}`,
	"/wiki/api/v2/pages/9101/labels":            `{"results":[{"name":"kept-label","prefix":"global"},{"name":"mine","prefix":"my"}],"_links":{}}`,
	"/wiki/api/v2/pages/9101/properties":        `{"results":[{"key":"content-appearance-published","value":"full-width"}],"_links":{}}`,
	"/wiki/api/v2/pages/9102/restriction-state": `{"state":"VIEW_RESTRICTED"}`,
}

func importSitePage(id, title, parent, parentType string, position, version int, body string) string {
	b, _ := json.Marshal(body)
	return fmt.Sprintf(`{"id":%q,"type":"page","status":"current","title":%q,"parentId":%q,"parentType":%q,"position":%d,"authorId":"acct-a",
		"createdAt":"2024-01-01T10:00:00.000Z","version":{"number":%d,"authorId":"acct-a","createdAt":"2024-02-01T10:00:00.000Z"},
		"body":{"storage":{"value":%s}}}`, id, title, parent, parentType, position, version, b)
}

// siteEnv starts the application with the invented site, which it may call, and an administrator.
func importSiteEnv(t *testing.T) (*env, *user, *importSiteDouble, *lockedBuffer) {
	t.Helper()
	logs := &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := newEnvLogging(t, func(c *config.Config) {
		c.OutwardAllowPrivate = true
		c.OutwardAllowLoopbackInTests = true
	}, log)
	return e, e.user("admin@example.com", identity.AllGlobalPermissions...), newImportSiteDouble(t), logs
}

func (d *importSiteDouble) connection(allowHosts bool) map[string]any {
	return map[string]any{"address": d.srv.URL, "email": "reader@example.com", "token": syntheticToken, "allow_hosts": allowHosts}
}

// connect makes the connection and returns its id.
func (u *user) connect(d *importSiteDouble) string {
	u.e.t.Helper()
	got := u.ok("POST", "/api/v1/admin/confluence-connections", d.connection(true))
	return got["id"].(string)
}

// readSite connects, chooses the invented space and works off the queue. It returns the run.
func (u *user) readSite(d *importSiteDouble) map[string]any {
	u.e.t.Helper()
	id := u.connect(d)
	u.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	u.e.runJobs()
	return u.ok("GET", "/api/v1/imports/"+id, nil)
}

func (e *env) connectionRows() int { return e.count(`SELECT count(*) FROM import_connections`) }

// wherever lists every place of the database and of the data directory that holds a text.
func (e *env) wherever(needle string) []string {
	e.t.Helper()
	ctx := context.Background()
	rows, err := e.app.Pool().Query(ctx, `SELECT table_name, column_name, data_type FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type IN ('text', 'character varying', 'jsonb', 'json', 'bytea')`)
	if err != nil {
		e.t.Fatal(err)
	}
	type column struct{ table, name, kind string }
	columns, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (column, error) {
		var c column
		return c, r.Scan(&c.table, &c.name, &c.kind)
	})
	if err != nil {
		e.t.Fatal(err)
	}
	var found []string
	for _, c := range columns {
		ident := pgx.Identifier{c.table}.Sanitize()
		name := pgx.Identifier{c.name}.Sanitize()
		test := name + `::text LIKE '%' || $1 || '%'`
		if c.kind == "bytea" {
			test = `position($1::bytea in ` + name + `) > 0`
		}
		if e.count(`SELECT count(*) FROM `+ident+` WHERE `+test, needle) > 0 {
			found = append(found, c.table+"."+c.name)
		}
	}
	return found
}

// filesHolding lists the files below a directory that hold a text.
func filesHolding(t *testing.T, dir, needle string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // G304, G122: a file of the test's own data folder, read to look for a token
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), needle) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestATokenIsNeverKeptInTheClearAnywhereAfterASiteIsRead(t *testing.T) {
	e, admin, d, logs := importSiteEnv(t)
	run := admin.readSite(d)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	if where := e.wherever(syntheticToken); len(where) != 0 {
		t.Fatalf("the token is in %v", where)
	}
	if strings.Contains(logs.String(), syntheticToken) {
		t.Fatal("the token is in the log")
	}
	if n := e.connectionRows(); n != 0 {
		t.Fatalf("%d connections hold a token after the read", n)
	}
	// What the call carried is what the site was told, and nothing was told to another host.
	if got := d.headers[0].Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
		t.Fatalf("authorization of the first call: %q", got)
	}
}

func TestASiteReadComesToAReportWithTheCountsOfWhatCameAsNames(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	run := admin.readSite(d)
	if run["state"] != "ready" || run["source"] != "site" {
		t.Fatalf("%+v", run)
	}
	report := run["report"].(map[string]any)
	// Home, Guide, the page in the folder, the folder, the post, and the three names that stand for
	// a whiteboard, a database and a smart link.
	wantReport(t, report, map[string]float64{"pages": 8, "comments": 1, "files": 1})
	site := report["confluence"].(map[string]any)["site"].(map[string]any)
	wantReport(t, site, map[string]float64{"whiteboards": 1, "embeds": 1, "other_labels": 1, "older_versions": 2})
	if islands := site["islands"].(map[string]any); islands["panel"] != float64(1) {
		t.Fatalf("islands: %+v", islands)
	}
	confluence := report["confluence"].(map[string]any)
	wantReport(t, confluence, map[string]float64{"databases": 1, "folders": 1, "posts": 1, "labels": 1})
	// The page with a restriction stays closed to everyone but the importer until its subjects are
	// read, and so does the smart link, which has no state to ask (D59).
	if closed, _ := confluence["closed_pages"].(float64); closed != 2 {
		t.Fatalf("closed pages: %v", confluence["closed_pages"])
	}
	e.wantCounts(countCheck{"spaces made by a read", `SELECT count(*) FROM spaces WHERE key = 'EXA'`, nil, 0})
}

func TestTheSpacesOfASiteAreListedForThePicker(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	got := admin.ok("GET", "/api/v1/admin/confluence-connections/"+id+"/spaces", nil)
	spaces := got["spaces"].([]any)
	if len(spaces) != 2 || spaces[0].(map[string]any)["key"] != "EXA" {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyAnAdministratorConnectsToASite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	status, _ := member.do("POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("a person who is no administrator connected: %d", status)
	}
	if n := e.connectionRows(); n != 0 || len(d.calls) != 0 {
		t.Fatalf("%d connections, %d calls", n, len(d.calls))
	}
	// Another administrator does not see the connection of the first, nor read with it. They may remove
	// it: a token must not stay because the person who made it is away.
	other := e.user("other@example.com", identity.AllGlobalPermissions...)
	id := admin.connect(d)
	other.want(http.StatusNotFound, "GET", "/api/v1/admin/confluence-connections/"+id+"/spaces", nil)
	other.want(http.StatusNotFound, "POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	other.want(http.StatusNoContent, "DELETE", "/api/v1/admin/confluence-connections/"+id, nil)
}

func TestTheServiceRefusesAnyoneButAnAdministratorWhateverTheRoute(t *testing.T) {
	e, _, d, _ := importSiteEnv(t)
	member := e.user("service-member@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	caller := identity.Caller{UserID: uuid.MustParse(member.id)}
	_, err := e.app.Exchange().ConnectSite(context.Background(), caller,
		exchange.SiteRequest{Address: d.srv.URL, Email: "reader@example.com", Token: syntheticToken, AllowHosts: true})
	if refusal, ok := apperr.As(err); !ok || refusal.Kind != apperr.KindForbidden {
		t.Fatalf("got %v, want a refusal", err)
	}
	if e.connectionRows() != 0 || len(d.calls) != 0 {
		t.Fatalf("%d connections, %d calls", e.connectionRows(), len(d.calls))
	}
}

func TestAHostThatIsNotAllowedIsOnlyAddedAfterTheAdministratorConfirms(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	out := admin.want(http.StatusConflict, "POST", "/api/v1/admin/confluence-connections", d.connection(false))
	if !strings.Contains(out, "outward_host_missing") || len(d.calls) != 0 || e.connectionRows() != 0 {
		t.Fatalf("%s, %d calls", out, len(d.calls))
	}
	admin.ok("POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if n := e.auditActions("outward.hosts_changed"); n != 1 {
		t.Fatalf("%d entries for the change of the list", n)
	}
}

func TestATokenTheSiteRefusesIsNotKept(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	out := admin.want(http.StatusBadRequest, "POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if !strings.Contains(out, "token was refused") || strings.Contains(out, syntheticToken) {
		t.Fatalf("%s", out)
	}
	if e.connectionRows() != 0 {
		t.Fatal("a refused token was kept")
	}
}

// Confluence Cloud answers a wrong or missing credential with 404 and not with 401: the form says the
// token was not accepted, and does not say the site was not found.
func TestA404OnTheFirstCallIsATokenTheSiteDoesNotAccept(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusNotFound)
		return true
	})
	out := admin.want(http.StatusBadRequest, "POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if !strings.Contains(out, "has no access to the site") || strings.Contains(out, syntheticToken) || strings.Contains(strings.ToLower(out), "not found") {
		t.Fatalf("%s", out)
	}
	if e.connectionRows() != 0 {
		t.Fatal("a token the site does not accept was kept")
	}
}

// A token with classic scopes reads the account through v1 and is refused the spaces of v2 with a failed
// scope check.
func TestATokenWithClassicScopesIsToldToMakeOneWithGranularScopes(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces" {
			return false
		}
		w.Header().Set("X-Failure-Category", "FAILURE_CLIENT_SCOPE_CHECK")
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	out := admin.want(http.StatusBadRequest, "POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if !strings.Contains(out, "granular read scopes") || strings.Contains(out, syntheticToken) || e.connectionRows() != 0 {
		t.Fatalf("%s, %d connections", out, e.connectionRows())
	}
}

func TestATokenWithScopesOnTheAddressOfASiteIsToldToUseTheGateway(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("WWW-Authenticate", "OAuth")
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	out := admin.want(http.StatusBadRequest, "POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if !strings.Contains(out, "gateway") || !strings.Contains(out, "_edge/tenant_info") || e.connectionRows() != 0 {
		t.Fatalf("%s, %d connections", out, e.connectionRows())
	}
}

func TestAFailedScopeCheckOnTheFirstCallListsEveryScopeTheImportNeeds(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("X-Failure-Category", "FAILURE_CLIENT_SCOPE_CHECK")
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	out := admin.want(http.StatusBadRequest, "POST", "/api/v1/admin/confluence-connections", d.connection(true))
	if !strings.Contains(out, "does not say which") || !strings.Contains(out, "readonly:content.attachment:confluence") || !strings.Contains(out, "search:confluence") {
		t.Fatalf("%s", out)
	}
}

func TestAReadThatTheSiteRefusesEndsFailedAndWipesTheToken(t *testing.T) {
	e, admin, d, logs := importSiteEnv(t)
	id := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	// The token is revoked between choosing the space and the read.
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/pages") {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return false
	})
	e.runJobs()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "failed" || !strings.Contains(run["report"].(map[string]any)["reason"].(string), "token was refused") {
		t.Fatalf("%+v", run)
	}
	if e.connectionRows() != 0 || len(e.wherever(syntheticToken)) != 0 || strings.Contains(logs.String(), syntheticToken) {
		t.Fatal("the token stayed after a failed read")
	}
}

func TestAReadWhoseConnectionIsRemovedEndsAndWipesTheToken(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	admin.want(http.StatusNoContent, "DELETE", "/api/v1/admin/confluence-connections/"+id, nil)
	if e.connectionRows() != 0 {
		t.Fatal("the token stayed until the job came")
	}
	e.runJobs()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "failed" || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 0 {
		t.Fatalf("a removed connection read %d lists", got)
	}
	if n := e.auditActions("import.connection_removed"); n != 1 {
		t.Fatalf("%d entries for the removal", n)
	}
}

func TestAConnectionThatNoRunTookUpIsWipedAfterADay(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	admin.connect(d)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.connectionRows() != 1 {
		t.Fatal("a new connection was wiped")
	}
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours'`)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.connectionRows() != 0 {
		t.Fatal("an old connection stayed")
	}
}

func TestAReadThatAStoppedWorkerLeftGoesOnAndFailsAfterThreeTries(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	leave := func() {
		e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
			WHERE kind = 'import_read_site' AND status = 'queued'`)
		e.failStaleJobs()
	}
	for try := 1; try <= 3; try++ {
		leave()
		if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 1 {
			t.Fatalf("try %d: %d jobs queued for the rest", try, got)
		}
		if e.connectionRows() != 1 {
			t.Fatalf("try %d: the token was wiped while the read could go on", try)
		}
	}
	leave()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "failed" || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 0 {
		t.Fatalf("%d jobs queued after the last try", got)
	}
}

func TestAReadThatAStoppedWorkerLeftGoesOnFromWhereItWas(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	// The worker stops while the first list of pages is asked for.
	asked, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/blogposts" {
			return false
		}
		once.Do(func() { close(asked) })
		<-release
		return false
	})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := e.app.Jobs().RunOnce(ctx); done <- err }()
	select {
	case <-asked:
	case <-time.After(30 * time.Second):
		t.Fatal("the read never asked for the posts")
	}
	stop()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 1 {
		t.Fatalf("%d jobs queued for the rest", got)
	}
	d.setOverride(nil)
	pagesBefore := d.called("/wiki/api/v2/spaces/9001/pages")
	// The job that goes on waits a little after a stop of the worker; the minute passes here.
	e.sql(`UPDATE jobs SET started_at = now() - interval '1 minute' WHERE kind = 'import_read_site' AND status = 'queued'`)
	e.runJobs()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "ready" || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != pagesBefore {
		t.Fatalf("the lists of pages were read again: %d calls, %d before", got, pagesBefore)
	}
}

func TestAThrottledReadObeysTheSiteAndCountsTheWait(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	var once sync.Once
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/blogposts") {
			return false
		}
		throttled := false
		once.Do(func() { throttled = true })
		if throttled {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}
		return throttled
	})
	run := admin.readSite(d)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	site := run["report"].(map[string]any)["confluence"].(map[string]any)["site"].(map[string]any)
	wantReport(t, site, map[string]float64{"throttled": 1})
	if got := d.called("/wiki/api/v2/spaces/9001/blogposts"); got != 2 {
		t.Fatalf("the posts were asked for %d times", got)
	}
}

func TestItemsTheTokenMayNotSeeAreCountedAndLeftOut(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9102/footer-comments" {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	})
	run := admin.readSite(d)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	site := run["report"].(map[string]any)["confluence"].(map[string]any)["site"].(map[string]any)
	if hidden := site["not_visible"].(map[string]any); hidden["comments"] != float64(1) {
		t.Fatalf("%+v", site)
	}
}

func TestATokenThatLacksAScopeStopsTheReadAndSaysWhich(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/blogposts") {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	})
	e.runJobs()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	reason, _ := run["report"].(map[string]any)["reason"].(string)
	if run["state"] != "failed" || !strings.Contains(reason, "read:page:confluence") || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
}

func TestAnAnswerFromTheSiteThatIsNoJSONLeavesTheItemOutAndKeepsReading(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9101/labels" {
			_, _ = w.Write([]byte(`<html>not json ` + syntheticToken))
			return true
		}
		return false
	})
	run := admin.readSite(d)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	site := run["report"].(map[string]any)["confluence"].(map[string]any)["site"].(map[string]any)
	if odd := site["unusable"].(map[string]any); odd["labels"] != float64(1) {
		t.Fatalf("%+v", site)
	}
}

func TestOnlyOneSiteIsReadAtATime(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	first := admin.connect(d)
	second := admin.connect(d)
	admin.ok("POST", "/api/v1/admin/confluence-connections/"+first+"/imports", map[string]any{"space_id": importSiteSpaceID})
	out := admin.want(http.StatusConflict, "POST", "/api/v1/admin/confluence-connections/"+second+"/imports", map[string]any{"space_id": importSiteSpaceID})
	if !strings.Contains(out, "site_import_busy") {
		t.Fatal(out)
	}
}

func TestAnAdministratorFindsTheirUnfinishedReadsOfASiteAgain(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	run := admin.readSite(d)
	listed := func(u *user) []any {
		return u.ok("GET", "/api/v1/admin/confluence-imports", nil)["imports"].([]any)
	}
	got := listed(admin)
	if len(got) != 1 || got[0].(map[string]any)["id"] != run["id"] || got[0].(map[string]any)["state"] != "ready" {
		t.Fatalf("%+v", got)
	}
	// The run of one administrator is not listed for another, and nobody else may ask.
	other := e.user("other@example.com", identity.AllGlobalPermissions...)
	if theirs := listed(other); len(theirs) != 0 {
		t.Fatalf("%+v", theirs)
	}
	member := e.user("member@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	status, _ := member.do("GET", "/api/v1/admin/confluence-imports", nil)
	if status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("a person who is no administrator listed: %d", status)
	}
}

func TestTheScopesAScopedTokenNeedsAreListedAndAllAreReadScopes(t *testing.T) {
	_, admin, _, _ := importSiteEnv(t)
	got := admin.ok("GET", "/api/v1/admin/confluence-scopes", nil)
	scopes := got["scopes"].([]any)
	if optional := got["optional_scopes"].([]any); len(optional) != 2 {
		t.Fatalf("%v", optional)
	}
	if len(scopes) != 19 {
		t.Fatalf("%d scopes: %v", len(scopes), scopes)
	}
	for _, s := range scopes {
		name := s.(string)
		if !strings.HasPrefix(name, "read:") && !strings.HasPrefix(name, "readonly:") && name != "search:confluence" {
			t.Fatalf("a scope that does not only read: %v", s)
		}
	}
}

func TestTheDataDirectoryHoldsNoTokenAfterARead(t *testing.T) {
	dir := t.TempDir()
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(c *config.Config) {
		c.OutwardAllowPrivate = true
		c.OutwardAllowLoopbackInTests = true
		c.DataDir = dir
	}, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	d := newImportSiteDouble(t)
	if run := admin.readSite(d); run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	if found := filesHolding(t, dir, syntheticToken); len(found) != 0 {
		t.Fatalf("the token is in %v", found)
	}
}
