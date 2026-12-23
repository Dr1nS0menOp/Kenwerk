// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outward"
)

// Smart links and the preview gateway through the API (spec 127, CR2): who may cause a fetch, who sees
// a card, and what is left when a domain or an entry goes. No test reaches another site: the stub
// answers for it, behind the checks of addresses of the real service.

const (
	previewDomainsRoute = "/api/v1/admin/link-preview-domains"
	outsidePage         = "https://news.example.org/one"
)

type outsideStub struct {
	*outward.Service
	mu    sync.Mutex
	asked int
}

func (s *outsideStub) PreviewPage(context.Context, outward.PreviewAddress) ([]byte, string, error) {
	s.count()
	return []byte(`<title>One</title><meta name="description" content="About one"><meta property="og:image" content="/p.png">`),
		"text/html; charset=utf-8", nil
}

func (s *outsideStub) PreviewPicture(context.Context, outward.PreviewAddress) ([]byte, error) {
	s.count()
	var b bytes.Buffer
	err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4)))
	return b.Bytes(), err
}

func (s *outsideStub) count() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
}

func (s *outsideStub) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// smartWorld is a space with its people and a gateway whose other sites are the stub.
type smartWorld struct {
	e                     *env
	site                  *outsideStub
	root                  *user
	owner, editor, viewer *user
	space                 string
}

func newSmartWorld(t *testing.T, domains ...string) *smartWorld {
	t.Helper()
	w := &smartWorld{e: newEnv(t)}
	public, err := url.Parse("https://wiki.example.com")
	if err != nil {
		t.Fatal(err)
	}
	w.site = &outsideStub{Service: outward.NewService(nil, outward.Options{PublicURL: public, RefuseLoopback: true})}
	w.e.app.PreviewsFromForTest(w.site)
	w.root = admin(w.e)
	w.owner, w.editor, w.viewer, w.space = w.e.team("ENG")
	if len(domains) > 0 {
		w.root.ok("PUT", previewDomainsRoute, map[string]any{"domains": domains})
	}
	return w
}

func (w *smartWorld) request(more map[string]any) map[string]any {
	body := map[string]any{"space_id": w.space, "kind": "link", "display": "card", "link": outsidePage}
	for k, v := range more {
		body[k] = v
	}
	return body
}

func (w *smartWorld) smartLink(u *user, more map[string]any) (id string, made map[string]any) {
	w.e.t.Helper()
	made = u.ok("POST", "/api/v1/pages", w.request(more))
	return made["id"].(string), made
}

func previewOf(u *user, page string) map[string]any {
	u.e.t.Helper()
	p, _ := u.ok("GET", "/api/v1/pages/"+page+"/preview", nil)["preview"].(map[string]any)
	return p
}

// The acceptance of CR2: as an installation starts, with no domain allowed, no use of smart links asks
// anything outside, and each still works with the address alone.
func TestWithNoDomainAllowedASmartLinkAsksNothingOutside(t *testing.T) {
	w := newSmartWorld(t)
	page, made := w.smartLink(w.owner, nil)
	if made["title"] != "news.example.org" || made["link_display"] != "card" || made["status"] != "published" {
		t.Fatalf("a smart link: %v", made)
	}
	for _, u := range []*user{w.owner, w.viewer} {
		if p := previewOf(u, page); p != nil {
			t.Errorf("a card shows %v", p)
		}
		u.want(404, "GET", "/api/v1/pages/"+page+"/preview/picture", nil)
	}
	w.owner.ok("POST", "/api/v1/pages/"+page+"/copy", map[string]any{})
	w.owner.ok("POST", "/api/v1/pages/"+page+"/kind", map[string]any{"kind": "link", "display": "open"})
	if n := w.site.requests(); n != 0 {
		t.Errorf("%d requests went out", n)
	}
}

func TestASmartLinkTakesItsTitleFromItsAddressAndShowsItsPreview(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	page, made := w.smartLink(w.editor, nil)
	if made["title"] != "One" || !has(treeTitles(w.viewer, w.space), "One") {
		t.Fatalf("a smart link: %v", made)
	}
	p := previewOf(w.viewer, page)
	if p["title"] != "One" || p["description"] != "About one" || p["picture"] == "" {
		t.Fatalf("the card shows %v", p)
	}
	w.viewer.ok("GET", "/api/v1/pages/"+page+"/preview", nil)
	if n := w.site.requests(); n != 2 {
		t.Errorf("%d requests went out, want the page and its picture once", n)
	}
	if _, titled := w.smartLink(w.editor, map[string]any{"title": "My words"}); titled["title"] != "My words" {
		t.Errorf("a given title became %v", titled["title"])
	}
}

// The fetches of a minute are for everyone, so one writer gets a part of them. A smart link with a title
// asks nothing outside and is not counted.
func TestAWriterLeavesTheTitleOfTenSmartLinksAMinuteToTheirAddress(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	for i := range 10 {
		w.smartLink(w.editor, map[string]any{"link": fmt.Sprintf("%s/%d", outsidePage, i)})
	}
	asked := w.site.requests()
	more := map[string]any{"link": outsidePage + "/more"}
	w.editor.want(http.StatusTooManyRequests, "POST", "/api/v1/pages", w.request(more))
	w.smartLink(w.editor, map[string]any{"link": outsidePage + "/more", "title": "My words"})
	if n := w.site.requests(); n != asked {
		t.Errorf("%d requests went out above the limit", n-asked)
	}
	if _, made := w.smartLink(w.owner, more); made["title"] != "One" {
		t.Errorf("the smart link of someone else is named %v", made["title"])
	}
}

// The picture is a file this server drew, and it is served with the same care as an attachment.
func TestThePictureOfASmartLinkIsServedFromHere(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	page, _ := w.smartLink(w.editor, nil)
	picture := "/api/v1/pages/" + page + "/preview/picture"
	etag := `"` + previewOf(w.viewer, page)["picture"].(string) + `"`
	resp, body := w.e.do(w.viewer.c, "GET", picture, "")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "\x89PNG") {
		t.Fatalf("the picture answers %d", resp.StatusCode)
	}
	for name, want := range map[string]string{"Content-Type": "image/png", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox", "Cache-Control": "private, no-cache", "ETag": etag} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if again, _ := w.e.do(w.viewer.c, "GET", picture, "", "If-None-Match", etag); again.StatusCode != http.StatusNotModified {
		t.Errorf("the same picture again answers %d", again.StatusCode)
	}
}

// Nobody causes a fetch who may not make the entry or see it, and the answer they get is the one of
// any page they may not reach.
func TestOnlyThoseWhoMayMakeOrSeeASmartLinkCauseAFetch(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	stranger := w.e.user("stranger@example.com", identity.PermUseProduct)
	above := w.owner.page(w.space, nil, "Above", "x")
	draft := w.owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Not published"})["id"].(string)
	w.viewer.want(403, "POST", "/api/v1/pages", w.request(nil))
	stranger.want(404, "POST", "/api/v1/pages", w.request(nil))
	w.owner.want(409, "POST", "/api/v1/pages", w.request(map[string]any{"parent_id": draft}))
	w.owner.want(400, "POST", "/api/v1/pages", w.request(map[string]any{"link": "javascript:alert(1)"}))
	page, _ := w.smartLink(w.owner, map[string]any{"parent_id": above, "title": "Below"})
	w.owner.restrict(above, "view", w.owner.id)
	for _, u := range []*user{w.viewer, stranger} {
		u.want(404, "GET", "/api/v1/pages/"+page+"/preview", nil)
		u.want(404, "GET", "/api/v1/pages/"+page+"/preview/picture", nil)
	}
	if n := w.site.requests(); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
	if previewOf(w.owner, page) == nil {
		t.Fatal("the owner sees no preview")
	}
	// The copy is there now, and still only for those who see the entry.
	w.viewer.want(404, "GET", "/api/v1/pages/"+page+"/preview", nil)
	w.viewer.want(404, "GET", "/api/v1/pages/"+page+"/preview/picture", nil)
}

// Only a smart link has a preview: a link entry, a page and an address nobody made an entry for do not.
func TestAnEntryThatIsNoSmartLinkHasNoPreview(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	entry := w.owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Plain", "kind": "link", "link": outsidePage})
	if entry["link_display"] != "open" {
		t.Errorf("a link entry: %v", entry)
	}
	for _, id := range []string{entry["id"].(string), w.owner.page(w.space, nil, "Page", "x")} {
		if p := previewOf(w.owner, id); p != nil {
			t.Errorf("a preview: %v", p)
		}
		w.owner.want(404, "GET", "/api/v1/pages/"+id+"/preview/picture", nil)
	}
	if n := w.site.requests(); n != 0 {
		t.Errorf("%d requests went out", n)
	}
	w.owner.want(400, "POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Page", "display": "card"})
	w.owner.want(400, "POST", "/api/v1/pages", w.request(map[string]any{"title": "x", "display": "frame"}))
	w.owner.want(400, "POST", "/api/v1/pages", map[string]any{"space_id": w.space, "kind": "link", "link": outsidePage})
}

// A smart link to a page here would tell its title to people who may not see it, so it needs its own.
func TestASmartLinkToAPageHereNeedsATitle(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	hidden := w.owner.page(w.space, nil, "Secret title", "x")
	link := map[string]any{"link": "/pages/" + hidden}
	if out := w.owner.want(400, "POST", "/api/v1/pages", w.request(link)); strings.Contains(out, "Secret") {
		t.Errorf("the refusal says %s", out)
	}
	link["title"] = "Elsewhere here"
	page, _ := w.smartLink(w.owner, link)
	if previewOf(w.viewer, page) != nil || w.site.requests() != 0 {
		t.Error("an address in this installation has a preview")
	}
}

func TestALinkEntryAndASmartLinkTurnIntoEachOther(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	page, _ := w.smartLink(w.owner, map[string]any{"title": "Both ways"})
	kind := "/api/v1/pages/" + page + "/kind"
	open, card := map[string]any{"kind": "link", "display": "open"}, map[string]any{"kind": "link", "display": "card"}
	w.viewer.want(403, "POST", kind, open)
	w.editor.want(400, "POST", kind, map[string]any{"kind": "link", "display": "frame"})
	w.editor.want(400, "POST", kind, map[string]any{"kind": "link"})
	w.editor.want(409, "POST", kind, map[string]any{"kind": "page"})
	text := w.owner.page(w.space, nil, "Page", "x")
	w.editor.want(409, "POST", "/api/v1/pages/"+text+"/kind", card)
	if got := w.editor.ok("POST", kind, open); got["link_display"] != "open" || got["link_target"] != outsidePage {
		t.Errorf("turned into %v", got)
	}
	if previewOf(w.viewer, page) != nil {
		t.Error("a link entry shows a card")
	}
	w.editor.ok("POST", kind, open) // changes nothing, so it records nothing
	if got := w.editor.ok("POST", kind, card); got["link_display"] != "card" {
		t.Errorf("turned back into %v", got)
	}
	if w.e.auditActions("page.kind_changed") != 2 || w.e.outboxCount("page.kind_changed") != 2 {
		t.Error("the two changes are not recorded")
	}
	for _, n := range w.viewer.ok("GET", "/api/v1/spaces/"+w.space+"/tree", nil)["pages"].([]any) {
		if node := n.(map[string]any); node["id"] == page && node["link_display"] != "card" {
			t.Errorf("the tree says %v", node["link_display"])
		}
	}
}

// Deleting the entry closes the way to its preview at once; taking the domain off the list also
// removes what was kept.
func TestADeletedEntryAndADomainOffTheListShowNothingMore(t *testing.T) {
	w := newSmartWorld(t, "example.org")
	gone, _ := w.smartLink(w.owner, nil)
	stays, _ := w.smartLink(w.owner, map[string]any{"title": "Stays"})
	w.owner.ok("DELETE", "/api/v1/pages/"+gone, nil)
	w.viewer.want(404, "GET", "/api/v1/pages/"+gone+"/preview", nil)
	w.viewer.want(404, "GET", "/api/v1/pages/"+gone+"/preview/picture", nil)
	if previewOf(w.viewer, stays) == nil {
		t.Fatal("the other entry lost its preview")
	}
	asked := w.site.requests()
	w.root.ok("PUT", previewDomainsRoute, map[string]any{"domains": []string{}})
	if previewOf(w.viewer, stays) != nil || w.e.count("SELECT count(*) FROM link_previews") != 0 || w.site.requests() != asked {
		t.Error("a preview of a domain off the list is still there")
	}
	w.viewer.want(404, "GET", "/api/v1/pages/"+stays+"/preview/picture", nil)
	if w.viewer.ok("GET", "/api/v1/pages/"+stays, nil)["link_target"] != outsidePage {
		t.Error("the entry lost its address")
	}
}

func TestOnlyASystemAdministratorInASessionChangesThePreviewDomains(t *testing.T) {
	w := newSmartWorld(t)
	list := map[string]any{"domains": []string{"Example.ORG"}}
	administrator := w.e.user("administrator@example.com", identity.PermUseProduct, identity.PermAdministrator)
	for _, u := range []*user{w.owner, administrator} {
		u.want(403, "GET", previewDomainsRoute, nil)
		u.want(403, "PUT", previewDomainsRoute, list)
	}
	token := tokenHolding(w.root, "admin")
	if status, _ := w.e.bearer("PUT", previewDomainsRoute, token, `{"domains":["example.org"]}`); status != http.StatusForbidden {
		t.Errorf("a token changed the list: %d", status)
	}
	for _, bad := range []any{map[string]any{}, map[string]any{"domains": []string{"com"}}, map[string]any{"domains": []string{"https://example.org"}}} {
		w.root.want(400, "PUT", previewDomainsRoute, bad)
	}
	got := w.root.ok("PUT", previewDomainsRoute, list)["domains"].([]any)
	if len(got) != 1 || got[0] != "example.org" || w.e.auditActions("link_previews.domains_changed") != 1 {
		t.Errorf("the list became %v", got)
	}
}

// How an entry opens goes along with every copy of it, also to the published side of a pair.
func TestACopyOfASmartLinkIsASmartLink(t *testing.T) {
	w := newSmartWorld(t)
	page, _ := w.smartLink(w.owner, map[string]any{"title": "Copied"})
	if copied := w.owner.ok("POST", "/api/v1/pages/"+page+"/copy", map[string]any{}); copied["link_display"] != "card" {
		t.Errorf("the copy: %v", copied["link_display"])
	}
	p := newPubWorld(w.e, "SMART")
	one := p.writer.ok("POST", "/api/v1/pages", map[string]any{"space_id": p.draft, "parent_id": p.draftHome, "title": "One twin",
		"kind": "link", "display": "card", "link": outsidePage})["id"].(string)
	p.release(p.admin, one, "")
	p.writer.ok("POST", "/api/v1/pages", map[string]any{"space_id": p.draft, "parent_id": p.draftHome, "title": "Of many",
		"kind": "link", "display": "card", "link": outsidePage})
	p.wholeSpace("")
	if n := w.e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND kind = 'link' AND link_display = 'card'", p.published); n != 2 {
		t.Errorf("%d smart links reached the published space, want 2", n)
	}
}
