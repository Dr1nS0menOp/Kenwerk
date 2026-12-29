// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/outward"
)

func tooLargeAnswer() reply { return reply{err: outward.ErrBodyTooLarge} }

type gotPage struct {
	items    int
	bodiless bool
}

func (h *harness) eachWithBodies() ([]gotPage, error) {
	var got []gotPage
	err := h.c.EachWithBodies(context.Background(), CallPages, V2+"/spaces/1/pages", url.Values{"body-format": {"storage"}}, "",
		func(items []json.RawMessage, _ string, bodiless bool) error {
			got = append(got, gotPage{len(items), bodiless})
			return nil
		})
	return got, err
}

// asked lists the limit and the body format of each request.
func (h *harness) askedSizes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, req := range h.site.requests {
		u, err := url.Parse(req.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		out = append(out, q.Get("limit")+" "+q.Get("body-format")+" "+q.Get("cursor"))
	}
	return out
}

func TestAListWithBodiesThatIsTooLargeIsAskedForInSmallerPartsAndGrowsBack(t *testing.T) {
	h := newHarness(t, tooLargeAnswer(), tooLargeAnswer(), ok(`{"results":[{},{}],"_links":{"next":"/x?cursor=c2"}}`), ok(`{"results":[{}],"_links":{}}`))
	got, err := h.eachWithBodies()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (gotPage{2, false}) || got[1] != (gotPage{1, false}) {
		t.Fatalf("%+v", got)
	}
	want := "250 storage |50 storage |10 storage |250 storage c2"
	if asked := strings.Join(h.askedSizes(t), "|"); asked != want {
		t.Fatalf("asked %q, want %q", asked, want)
	}
}

func TestAnItemTooLargeToComeWithItsBodyComesWithoutIt(t *testing.T) {
	h := newHarness(t, tooLargeAnswer(), tooLargeAnswer(), tooLargeAnswer(), tooLargeAnswer(), ok(`{"results":[{}],"_links":{"next":"/x?cursor=c2"}}`), ok(`{"results":[],"_links":{}}`))
	got, err := h.eachWithBodies()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (gotPage{1, true}) || got[1].bodiless {
		t.Fatalf("%+v", got)
	}
	want := "250 storage |50 storage |10 storage |1 storage |1  |250 storage c2"
	if asked := strings.Join(h.askedSizes(t), "|"); asked != want {
		t.Fatalf("asked %q, want %q", asked, want)
	}
}

func TestASiteThatIgnoresTheLimitDoesNotCostTheBodiesOfManyItems(t *testing.T) {
	h := newHarness(t, tooLargeAnswer(), tooLargeAnswer(), tooLargeAnswer(), tooLargeAnswer(), ok(`{"results":[{},{}],"_links":{}}`))
	got, err := h.eachWithBodies()
	wantClass(t, err, ClassHostile)
	if len(got) != 0 {
		t.Fatalf("%+v was handed on", got)
	}
}

func TestAnAnswerThatIsNoJSONIsNotAskedForAgainInSmallerParts(t *testing.T) {
	h := newHarness(t, ok(`<html>`))
	_, err := h.eachWithBodies()
	wantClass(t, err, ClassHostile)
	if h.site.asked() != 1 {
		t.Fatalf("%d calls", h.site.asked())
	}
}
